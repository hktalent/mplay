// charts.go 是「热门榜单」聚合层（v3.5.0）。
//
// 榜单对使用者只呈现三个榜：热歌 / 新歌 / 飙升。每个榜背后同时抓网易云、
// 酷狗、酷我三家官方榜，按「歌名+首位歌手」去重后轮流插入，让三家都能露脸，
// 又不出现同一首歌占好几行。前端拿到的就是一份干净、统一排序的列表，
// 不需要知道、也不展示它来自哪个平台。
//
// 设计取舍：
//   - 三个榜一次返回，抓取并发、单源 7 秒超时；
//   - 结果进程内缓存 10 分钟：榜单本身按天/小时更新，没必要每次进页面都打网络；
//   - 某个平台挂了只少一部分候选，不影响整个榜；三个都挂才在该榜带 error；
//   - 只保留播放必需字段：标题、歌手、时长、封面、可播地址。
package music

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ChartTrack 是榜单里的一首歌。source 只用于服务端下载时选对解析器，
// 前端不展示、也不需要理解。
type ChartTrack struct {
	Rank     int     `json:"rank"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album,omitempty"`
	Duration float64 `json:"duration"`
	Cover    string  `json:"cover,omitempty"`
	Key      string  `json:"key"`
	Source   string  `json:"source"`
	Stream   string  `json:"stream"`
}

// Chart 是一个融合后的榜单。
type Chart struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Updated string       `json:"updated,omitempty"`
	Items   []ChartTrack `json:"items"`
	Error   string       `json:"error,omitempty"`
}

type chartSource struct {
	provider string
	fn       func(context.Context, int) ([]ChartTrack, string, string, error)
}

type chartGroup struct {
	id, name string
	sources  []chartSource
}

// chartClient 只给榜单用：榜单是页面级数据，不需要 netguard 的逐跳校验。
var chartClient = &http.Client{Timeout: 10 * time.Second}

const chartCacheTTL = 10 * time.Minute
const chartTimeout = 7 * time.Second

// chartGroups 是融合后的榜单目录，顺序即前端 tab 顺序。
var chartGroups = []chartGroup{
	{"hot", "热歌榜", []chartSource{
		{"netease", fetchNeteaseChart("3778678")},
		{"kugou", fetchKugouChart("8888")},
		{"kuwo", fetchKuwoChart("16")},
	}},
	{"new", "新歌榜", []chartSource{
		{"netease", fetchNeteaseChart("3779629")},
		{"kugou", fetchKugouChart("74534")},
		{"kuwo", fetchKuwoChart("17")},
	}},
	{"rise", "飙升榜", []chartSource{
		{"netease", fetchNeteaseChart("19723756")},
		{"kugou", fetchKugouChart("6666")},
		{"kuwo", fetchKuwoChart("93")},
	}},
}

// Charts 并发抓三家的榜，按类别融合去重，带 10 分钟进程内缓存。
func (s *Searcher) Charts(ctx context.Context, limit int) []Chart {
	if limit <= 0 || limit > 60 {
		limit = 30
	}
	now := time.Now()
	s.chartMu.Lock()
	if s.chartCache != nil && now.Sub(s.chartAt) < chartCacheTTL && s.chartLimit >= limit {
		out := s.chartCache
		s.chartMu.Unlock()
		return trimCharts(out, limit)
	}
	s.chartMu.Unlock()

	type task struct{ group, src int }
	var tasks []task
	for gi, g := range chartGroups {
		for si := range g.sources {
			tasks = append(tasks, task{gi, si})
		}
	}
	raw := make([][][]ChartTrack, len(chartGroups))
	updated := make([][]string, len(chartGroups))
	errs := make([][]string, len(chartGroups))
	var wg sync.WaitGroup
	var mu [3]sync.Mutex
	for _, tk := range tasks {
		tk := tk
		wg.Add(1)
		go func() {
			defer wg.Done()
			src := chartGroups[tk.group].sources[tk.src]
			cctx, cancel := context.WithTimeout(ctx, chartTimeout)
			defer cancel()
			items, upd, errMsg, err := src.fn(cctx, limit)
			if err != nil && errMsg == "" {
				errMsg = err.Error()
			}
			if errMsg == "" && err != nil {
				errMsg = err.Error()
			}
			mu[tk.group].Lock()
			raw[tk.group] = append(raw[tk.group], items)
			updated[tk.group] = append(updated[tk.group], upd)
			errs[tk.group] = append(errs[tk.group], errMsg)
			mu[tk.group].Unlock()
		}()
	}
	wg.Wait()

	out := make([]Chart, len(chartGroups))
	for gi, g := range chartGroups {
		c := Chart{ID: g.id, Name: g.name, Items: mergeChartTracks(raw[gi], limit)}
		for _, u := range updated[gi] {
			if u != "" {
				c.Updated = u
				break
			}
		}
		if len(c.Items) == 0 {
			for _, e := range errs[gi] {
				if e != "" {
					c.Error = e
					break
				}
			}
		}
		out[gi] = c
	}

	s.chartMu.Lock()
	s.chartCache, s.chartAt, s.chartLimit = out, time.Now(), limit
	s.chartMu.Unlock()
	return trimCharts(out, limit)
}

// mergeChartTracks 把同类的多个来源按位次轮流合并：第 1 名取三家各自的第一，
// 第 2 名取三家各自的第二……同名同歌手只保留最先出现的一条。这样三个平台的
// 口味都能进榜，也不会出现一个平台把前 30 名包圆。
func mergeChartTracks(lists [][]ChartTrack, limit int) []ChartTrack {
	seen := make(map[string]bool)
	out := make([]ChartTrack, 0, limit)
	maxLen := 0
	for _, l := range lists {
		if len(l) > maxLen {
			maxLen = len(l)
		}
	}
	for i := 0; i < maxLen && len(out) < limit; i++ {
		for _, l := range lists {
			if i >= len(l) {
				continue
			}
			t := l[i]
			k := songKey(t.Title, t.Artist)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			t.Rank = len(out) + 1
			out = append(out, t)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

// songKey 是跨平台去重用的「歌名 + 首位歌手」归一化键。
// 去掉括号里的版本说明（Live/伴奏/Remix）、标点、空格，大小写与全半角差异，
// 避免同一首歌因为「(Live版)」「feat. xxx」被当成两首。
func songKey(title, artist string) string {
	t := normSongText(title)
	a := normSongText(firstArtist(artist))
	if t == "" {
		return ""
	}
	return t + "|" + a
}

func firstArtist(s string) string {
	for _, sep := range []string{"/", "&", "、", ",", "，", " feat.", " FEAT.", " Feat."} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	return s
}

func normSongText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '(', '（', '[', '【', '「':
			depth++
			continue
		case ')', '）', ']', '】', '」':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func trimCharts(in []Chart, limit int) []Chart {
	out := make([]Chart, len(in))
	copy(out, in)
	for i := range out {
		if len(out[i].Items) > limit {
			out[i].Items = out[i].Items[:limit]
		}
	}
	return out
}

// ---------- 网易云 ----------

func fetchNeteaseChart(playlistID string) func(context.Context, int) ([]ChartTrack, string, string, error) {
	return func(ctx context.Context, limit int) ([]ChartTrack, string, string, error) {
		var out struct {
			Result struct {
				UpdateTime int64 `json:"updateTime"`
				Tracks     []struct {
					ID       int64   `json:"id"`
					Name     string  `json:"name"`
					Duration float64 `json:"duration"`
					Artists  []struct {
						Name string `json:"name"`
					} `json:"artists"`
					Album struct {
						Name   string `json:"name"`
						PicURL string `json:"picUrl"`
					} `json:"album"`
				} `json:"tracks"`
			} `json:"result"`
		}
		u := "https://music.163.com/api/playlist/detail?id=" + url.QueryEscape(playlistID)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, "", "", err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
		req.Header.Set("Referer", "https://music.163.com/")
		resp, err := chartClient.Do(req)
		if err != nil {
			return nil, "", "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, "", "", fmt.Errorf("网易云榜单 HTTP %d", resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return nil, "", "", err
		}
		items := make([]ChartTrack, 0, limit)
		for i, t := range out.Result.Tracks {
			names := make([]string, 0, len(t.Artists))
			for _, a := range t.Artists {
				if a.Name != "" {
					names = append(names, a.Name)
				}
			}
			items = append(items, ChartTrack{
				Rank:     i + 1,
				Title:    html.UnescapeString(t.Name),
				Artist:   html.UnescapeString(strings.Join(names, " / ")),
				Album:    html.UnescapeString(t.Album.Name),
				Duration: t.Duration / 1000,
				Cover:    strings.Replace(t.Album.PicURL, "http://", "https://", 1),
				Key:      "netease:" + strconv.FormatInt(t.ID, 10),
				Source:   "netease",
				Stream:   "/api/netease/stream/" + strconv.FormatInt(t.ID, 10),
			})
			if len(items) >= limit {
				break
			}
		}
		updated := ""
		if out.Result.UpdateTime > 0 {
			updated = time.UnixMilli(out.Result.UpdateTime).Format("2006-01-02 15:04")
		}
		return items, updated, "", nil
	}
}

// ---------- 酷狗 ----------

func fetchKugouChart(rankID string) func(context.Context, int) ([]ChartTrack, string, string, error) {
	return func(ctx context.Context, limit int) ([]ChartTrack, string, string, error) {
		var out struct {
			Data struct {
				Info []struct {
					Hash       string `json:"hash"`
					SongName   string `json:"songname"`
					Filename   string `json:"filename"`
					Duration   int    `json:"duration"`
					AlbumName  string `json:"album_name"`
					AlbumCover string `json:"album_sizable_cover"`
					Authors    []struct {
						Name string `json:"author_name"`
					} `json:"authors"`
					PublishDate string `json:"rank_id_publish_date"`
				} `json:"info"`
			} `json:"data"`
		}
		u := "http://mobilecdn.kugou.com/api/v3/rank/song?rankid=" + url.QueryEscape(rankID) +
			"&page=1&pagesize=" + strconv.Itoa(limit)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, "", "", err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 16_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148")
		resp, err := chartClient.Do(req)
		if err != nil {
			return nil, "", "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, "", "", fmt.Errorf("酷狗榜单 HTTP %d", resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return nil, "", "", err
		}
		items := make([]ChartTrack, 0, len(out.Data.Info))
		updated := ""
		for i, t := range out.Data.Info {
			artist := ""
			if len(t.Authors) > 0 {
				names := make([]string, 0, len(t.Authors))
				for _, a := range t.Authors {
					if a.Name != "" {
						names = append(names, a.Name)
					}
				}
				artist = strings.Join(names, " / ")
			}
			title := t.SongName
			if title == "" {
				title = t.Filename
				if i := strings.Index(title, " - "); i >= 0 {
					title = title[i+3:]
				}
			}
			if updated == "" {
				updated = t.PublishDate
			}
			items = append(items, ChartTrack{
				Rank:     i + 1,
				Title:    html.UnescapeString(title),
				Artist:   html.UnescapeString(artist),
				Album:    html.UnescapeString(t.AlbumName),
				Duration: float64(t.Duration),
				Cover:    strings.Replace(t.AlbumCover, "{size}", "240", 1),
				Key:      "kugou:" + strings.ToLower(t.Hash),
				Source:   "kugou",
				Stream:   "/api/kugou/stream/" + strings.ToLower(t.Hash),
			})
		}
		return items, updated, "", nil
	}
}

// ---------- 酷我 ----------

func fetchKuwoChart(bangID string) func(context.Context, int) ([]ChartTrack, string, string, error) {
	return func(ctx context.Context, limit int) ([]ChartTrack, string, string, error) {
		var out struct {
			Name      string `json:"name"`
			Pub       string `json:"pub"`
			MusicList []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Artist   string `json:"artist"`
				Album    string `json:"album"`
				Duration string `json:"duration"`
				Pic      string `json:"pic"`
			} `json:"musiclist"`
		}
		u := "http://kbangserver.kuwo.cn/ksong.s?from=pc&fmt=json&pn=0&rn=" + strconv.Itoa(limit) +
			"&type=bang&data=content&id=" + url.QueryEscape(bangID) +
			"&show_copyright_off=0&pcmp4=1&isbang=1"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, "", "", err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0 Safari/537.36")
		resp, err := chartClient.Do(req)
		if err != nil {
			return nil, "", "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, "", "", fmt.Errorf("酷我榜单 HTTP %d", resp.StatusCode)
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return nil, "", "", err
		}
		items := make([]ChartTrack, 0, len(out.MusicList))
		for i, t := range out.MusicList {
			d, _ := strconv.ParseFloat(t.Duration, 64)
			items = append(items, ChartTrack{
				Rank:     i + 1,
				Title:    CleanKuwoText(html.UnescapeString(t.Name)),
				Artist:   CleanKuwoText(html.UnescapeString(t.Artist)),
				Album:    CleanKuwoText(html.UnescapeString(t.Album)),
				Duration: d,
				Cover:    strings.Replace(t.Pic, "http://", "https://", 1),
				Key:      "kuwo:" + t.ID,
				Source:   "kuwo",
				Stream:   "/api/kuwo/stream/" + t.ID,
			})
		}
		return items, out.Pub, "", nil
	}
}
