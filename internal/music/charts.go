// charts.go 是「热门榜单」聚合层（v3.5.0）。
//
// 三个站内音源各取自己的官方榜：网易云（热歌/新歌/飙升）、酷狗（TOP500/
// 飙升/新歌）、酷我（热歌/新歌/飙升）。每个榜都走平台公开的榜单接口，
// 不登录、不绕付费；拿不到的曲目照样列出，点播放时由对应 stream 处理器
// 如实报「需要会员/版权受限」。
//
// 设计取舍：
//   - 一次请求返回全部 9 个榜（并发抓、单榜 6 秒超时），前端只发一次请求；
//   - 榜单结果在进程内缓存 15 分钟：榜单本来就是按天/小时更新，没必要每次刷新；
//   - 每个榜单独带 error 字段，某个平台挂了不影响其它榜；
//   - 只保留「能直接播」的元数据：标题、歌手、时长、封面、平台 id。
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
)

// ChartTrack 是榜单里的一首歌。
type ChartTrack struct {
	Rank       int     `json:"rank"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	Album      string  `json:"album,omitempty"`
	Duration   float64 `json:"duration"`
	Cover      string  `json:"cover,omitempty"`
	Key        string  `json:"key"`
	Source     string  `json:"source"`
	SourceName string  `json:"sourceName"`
	Stream     string  `json:"stream"`
}

// Chart 是一个榜单。
type Chart struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Provider     string       `json:"provider"`
	ProviderName string       `json:"providerName"`
	Updated      string       `json:"updated,omitempty"`
	Items        []ChartTrack `json:"items"`
	Error        string       `json:"error,omitempty"`
}

type chartDef struct {
	id, name, provider string
	fn                 func(context.Context, int) ([]ChartTrack, string, string, error)
}

// chartClient 只给榜单用：榜单是页面级数据，不需要 netguard 的逐跳校验。
var chartClient = &http.Client{Timeout: 10 * time.Second}

const chartCacheTTL = 15 * time.Minute
const chartTimeout = 7 * time.Second

// charts 是榜单目录。顺序即前端 tab 顺序：先综合热度，再按平台。
var chartDefs = []chartDef{
	{"netease:hot", "网易云热歌榜", "netease", fetchNeteaseChart("3778678")},
	{"netease:new", "网易云新歌榜", "netease", fetchNeteaseChart("3779629")},
	{"netease:rise", "网易云飙升榜", "netease", fetchNeteaseChart("19723756")},
	{"kugou:top500", "酷狗 TOP500", "kugou", fetchKugouChart("8888")},
	{"kugou:rise", "酷狗飙升榜", "kugou", fetchKugouChart("6666")},
	{"kugou:new", "酷狗新歌榜", "kugou", fetchKugouChart("74534")},
	{"kuwo:hot", "酷我热歌榜", "kuwo", fetchKuwoChart("16")},
	{"kuwo:new", "酷我新歌榜", "kuwo", fetchKuwoChart("17")},
	{"kuwo:rise", "酷我飙升榜", "kuwo", fetchKuwoChart("93")},
}

// Charts 并发抓全部榜单，带 15 分钟进程内缓存。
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

	out := make([]Chart, len(chartDefs))
	var wg sync.WaitGroup
	for i, def := range chartDefs {
		i, def := i, def
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := Chart{ID: def.id, Name: def.name, Provider: def.provider, ProviderName: providerName(def.provider)}
			cctx, cancel := context.WithTimeout(ctx, chartTimeout)
			defer cancel()
			items, updated, errMsg, err := def.fn(cctx, limit)
			if err != nil && errMsg == "" {
				errMsg = err.Error()
			}
			c.Items = items
			c.Updated = updated
			c.Error = errMsg
			out[i] = c
		}()
	}
	wg.Wait()

	s.chartMu.Lock()
	s.chartCache, s.chartAt, s.chartLimit = out, time.Now(), limit
	s.chartMu.Unlock()
	return trimCharts(out, limit)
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

func providerName(p string) string {
	switch p {
	case "netease":
		return "网易云音乐"
	case "kugou":
		return "酷狗音乐"
	case "kuwo":
		return "酷我音乐"
	}
	return p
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
				Rank:       i + 1,
				Title:      html.UnescapeString(t.Name),
				Artist:     html.UnescapeString(strings.Join(names, " / ")),
				Album:      html.UnescapeString(t.Album.Name),
				Duration:   t.Duration / 1000,
				Cover:      strings.Replace(t.Album.PicURL, "http://", "https://", 1),
				Key:        "netease:" + strconv.FormatInt(t.ID, 10),
				Source:     "netease",
				SourceName: "网易云音乐",
				Stream:     "/api/netease/stream/" + strconv.FormatInt(t.ID, 10),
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
				Rank:       i + 1,
				Title:      html.UnescapeString(title),
				Artist:     html.UnescapeString(artist),
				Album:      html.UnescapeString(t.AlbumName),
				Duration:   float64(t.Duration),
				Cover:      strings.Replace(t.AlbumCover, "{size}", "240", 1),
				Key:        "kugou:" + strings.ToLower(t.Hash),
				Source:     "kugou",
				SourceName: "酷狗音乐",
				Stream:     "/api/kugou/stream/" + strings.ToLower(t.Hash),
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
				Rank:       i + 1,
				Title:      CleanKuwoText(html.UnescapeString(t.Name)),
				Artist:     CleanKuwoText(html.UnescapeString(t.Artist)),
				Album:      CleanKuwoText(html.UnescapeString(t.Album)),
				Duration:   d,
				Cover:      strings.Replace(t.Pic, "http://", "https://", 1),
				Key:        "kuwo:" + t.ID,
				Source:     "kuwo",
				SourceName: "酷我音乐",
				Stream:     "/api/kuwo/stream/" + t.ID,
			})
		}
		return items, out.Pub, "", nil
	}
}
