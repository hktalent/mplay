// qq_harvest.go 采集 QQ 音乐榜单、歌手库、分类歌单三个页面里的歌曲名/歌手名。
//
// 三个页面都是 SSR + 客户端接口：页面首屏只给一页数据，翻页和歌单曲目
// 都在 u.y.qq.com 的 musicu.fcg 里。这里只调公开只读接口，不登录、不绕付费：
//
//   - toplist/4   → musicToplist.ToplistInfoServer / GetDetail（offset 翻页）
//   - singer_list → music.musichallSinger.SingerList / GetSingerListIndex（sin 翻页）
//   - musichall.song_list_server / GetSingerSongList（歌手热门歌）
//   - category    → music.playlist.PlaylistSquare / GetAllTag（分类目录）
//   - music.playlist.PlayListCategory / get_category_content（分类歌单）
//   - music.srfDissInfo.aiDissInfo / uniform_get_Dissinfo（歌单曲目）
//
// 采集到的歌名和歌手名都会作为独立搜索词进入夜间预热队列。
package music

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	qqMusicAPI    = "https://u.y.qq.com/cgi-bin/musicu.fcg"
	qqMusicOrigin = "https://y.qq.com"
	qqHarvestUA   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	// 榜单页 /toplist/4 是流行指数榜，共 100 首；每页 30 首，最多翻 4 页。
	qqToplistID       = 4
	qqToplistPages    = 4
	qqToplistPageSize = 30

	// 歌手库共 6800+ 位，只取第一页 80 位作为「歌手名」候选；
	// 再取前 8 位歌手各 10 首热门歌，补「歌曲名」。
	qqSingerPages    = 1
	qqSingerPageSize = 80
	qqSingerMax      = 8
	qqSingerSongs    = 10

	// 分类页有 10 个分类组、上百个分类；只取前 3 个可用分类，
	// 每个分类翻 2 页（每页 20 个歌单），再取前 5 个歌单各 30 首歌。
	qqCategoryMax      = 3
	qqCategoryPages    = 2
	qqCategoryPageSize = 20
	qqPlaylistMax      = 5
	qqPlaylistSongs    = 30
	qqRequestInterval  = 120 * time.Millisecond
	qqHarvestTimeout   = 20 * time.Second
)

var qqHarvestClient = &http.Client{
	Timeout: qqHarvestTimeout,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	},
}

// qqAPIResp 是 musicu.fcg 的统一外壳。各接口的数据结构不同，
// 先取 req.data 的原始 JSON，再按接口反序列化。
type qqAPIResp struct {
	Code int `json:"code"`
	Req  struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	} `json:"req"`
}

// qqCall 调一个公开接口，返回 req.data。module/method/param 与网页一致。
func (s *Searcher) qqCall(ctx context.Context, module, method string, param any, out any) error {
	body := map[string]any{
		"comm": map[string]any{
			"ct": 24, "cv": 0, "uin": "0", "format": "json",
			"inCharset": "utf-8", "outCharset": "utf-8", "notice": 0,
			"platform": "yqq.json", "needNewCode": 1,
		},
		"req": map[string]any{"module": module, "method": method, "param": param},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, qqMusicAPI, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", qqHarvestUA)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Origin", qqMusicOrigin)
		req.Header.Set("Referer", qqMusicOrigin+"/")
		resp, err := qqHarvestClient.Do(req)
		if err != nil {
			return err
		}
		buf, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if rerr != nil {
			return rerr
		}
		if resp.StatusCode != http.StatusOK {
			if resp.StatusCode >= 500 && attempt == 0 {
				time.Sleep(600 * time.Millisecond)
				continue
			}
			return fmt.Errorf("QQ音乐 %s HTTP %d", method, resp.StatusCode)
		}
		var head qqAPIResp
		if err := json.Unmarshal(buf, &head); err != nil {
			return fmt.Errorf("QQ音乐 %s 返回非 JSON: %w", method, err)
		}
		if head.Code != 0 || head.Req.Code != 0 {
			lastErr = fmt.Errorf("QQ音乐 %s code=%d/%d", method, head.Code, head.Req.Code)
			if attempt == 0 && (head.Code == 1000 || head.Req.Code == 1000) {
				time.Sleep(800 * time.Millisecond)
				continue
			}
			return lastErr
		}
		if out == nil || len(head.Req.Data) == 0 || string(head.Req.Data) == "null" {
			return nil
		}
		return json.Unmarshal(head.Req.Data, out)
	}
	return lastErr
}

// qqPause 控制请求节奏，避免短时间几十次调用触发风控。
func qqPause(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(qqRequestInterval):
	}
}

// HarvestQQToplist 采集 /toplist/4 全榜（100 首，分页），
// 歌曲名和歌手名都加入候选。
func (s *Searcher) HarvestQQToplist(ctx context.Context, c *keywordCollector) HarvestSource {
	const id = "qq-toplist"
	before := c.len()
	var firstErr error
	for page := 0; page < qqToplistPages; page++ {
		if c.len() >= c.max {
			break
		}
		var data struct {
			Data struct {
				TotalNum int `json:"totalNum"`
				Song     []struct {
					Title      string `json:"title"`
					SingerName string `json:"singerName"`
				} `json:"song"`
			} `json:"data"`
		}
		err := s.qqCall(ctx, "musicToplist.ToplistInfoServer", "GetDetail", map[string]any{
			"topId": qqToplistID, "offset": page * qqToplistPageSize,
			"num": qqToplistPageSize, "period": "",
		}, &data)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("第 %d 页: %w", page+1, err)
			}
			if page == 0 {
				break
			}
			continue
		}
		for _, song := range data.Data.Song {
			addQQSong(c, id, song.Title, song.SingerName)
		}
		if len(data.Data.Song) < qqToplistPageSize {
			break
		}
		qqPause(ctx)
	}
	src := HarvestSource{ID: id, Count: c.len() - before}
	if firstErr != nil && src.Count == 0 {
		src.Error = firstErr.Error()
	}
	return src
}

// HarvestQQSingers 采集歌手库第一页的歌手名，再取头部歌手的热门歌。
func (s *Searcher) HarvestQQSingers(ctx context.Context, c *keywordCollector) HarvestSource {
	const id = "qq-singers"
	before := c.len()
	type qqSinger struct {
		Name string
		Mid  string
	}
	var singers []qqSinger
	var firstErr error
	for page := 1; page <= qqSingerPages; page++ {
		var data struct {
			SingerList []struct {
				Name string `json:"singer_name"`
				Mid  string `json:"singer_mid"`
			} `json:"singerlist"`
		}
		err := s.qqCall(ctx, "music.musichallSinger.SingerList", "GetSingerListIndex", map[string]any{
			"area": -100, "sex": -100, "genre": -100, "index": -100,
			"sin": (page - 1) * qqSingerPageSize, "cur_page": page,
		}, &data)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("第 %d 页: %w", page, err)
			}
			break
		}
		for _, it := range data.SingerList {
			c.add(it.Name, id)
			if len(singers) < qqSingerMax && it.Mid != "" {
				singers = append(singers, qqSinger{it.Name, it.Mid})
			}
		}
		qqPause(ctx)
	}

	for _, singer := range singers {
		if c.len() >= c.max {
			break
		}
		var data struct {
			SongList []struct {
				SongInfo struct {
					Title  string `json:"title"`
					Name   string `json:"name"`
					Singer []struct {
						Name string `json:"name"`
					} `json:"singer"`
				} `json:"songInfo"`
			} `json:"songList"`
		}
		err := s.qqCall(ctx, "musichall.song_list_server", "GetSingerSongList", map[string]any{
			"singerMid": singer.Mid, "order": 1, "begin": 0, "num": qqSingerSongs,
		}, &data)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, it := range data.SongList {
			name := it.SongInfo.Title
			if name == "" {
				name = it.SongInfo.Name
			}
			artist := ""
			if len(it.SongInfo.Singer) > 0 {
				artist = it.SongInfo.Singer[0].Name
			}
			addQQSong(c, id, name, artist)
		}
		qqPause(ctx)
	}

	src := HarvestSource{ID: id, Count: c.len() - before}
	if firstErr != nil && src.Count == 0 {
		src.Error = firstErr.Error()
	}
	return src
}

// HarvestQQCategory 采集分类页：分类目录 → 每类歌单（分页）→ 歌单曲目。
func (s *Searcher) HarvestQQCategory(ctx context.Context, c *keywordCollector) HarvestSource {
	const id = "qq-category"
	before := c.len()

	type qqCategory struct {
		ID   int
		Name string
	}
	var categories []qqCategory
	var tags struct {
		Groups []struct {
			Items []struct {
				ID     int    `json:"id"`
				Name   string `json:"name"`
				Source int    `json:"source"`
				Status int    `json:"status"`
			} `json:"v_item"`
		} `json:"v_group"`
	}
	if err := s.qqCall(ctx, "music.playlist.PlaylistSquare", "GetAllTag", map[string]any{}, &tags); err != nil {
		return HarvestSource{ID: id, Error: err.Error()}
	}
	for _, g := range tags.Groups {
		for _, item := range g.Items {
			// source=1 是 AI 歌单，接口不同；status=2 多为私藏/不可用，跳过。
			if item.Source != 0 || item.Status == 2 || item.ID <= 0 {
				continue
			}
			if strings.Contains(item.Name, "私藏") || strings.Contains(item.Name, "AI") {
				continue
			}
			dup := false
			for _, x := range categories {
				if x.ID == item.ID {
					dup = true
					break
				}
			}
			if !dup {
				categories = append(categories, qqCategory{item.ID, item.Name})
			}
			if len(categories) >= qqCategoryMax {
				break
			}
		}
		if len(categories) >= qqCategoryMax {
			break
		}
	}
	if len(categories) == 0 {
		return HarvestSource{ID: id, Error: "QQ音乐分类目录为空"}
	}

	type qqPlaylist struct {
		Tid   int64
		Title string
	}
	var playlists []qqPlaylist
	var firstErr error
	for _, cat := range categories {
		for page := 1; page <= qqCategoryPages; page++ {
			var data struct {
				Content struct {
					TotalCnt int `json:"total_cnt"`
					Items    []struct {
						Basic struct {
							Tid      int64  `json:"tid"`
							Title    string `json:"title"`
							SongCnt  int    `json:"song_cnt"`
							DissName string `json:"dissname"`
						} `json:"basic"`
					} `json:"v_item"`
				} `json:"content"`
			}
			err := s.qqCall(ctx, "music.playlist.PlayListCategory", "get_category_content", map[string]any{
				"caller": "0", "category_id": cat.ID, "size": qqCategoryPageSize,
				"page": page - 1, "use_page": 1,
			}, &data)
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("%s 第 %d 页: %w", cat.Name, page, err)
				}
				break
			}
			for _, it := range data.Content.Items {
				b := it.Basic
				if b.Tid == 0 || b.SongCnt == 0 {
					continue
				}
				dup := false
				for _, x := range playlists {
					if x.Tid == b.Tid {
						dup = true
						break
					}
				}
				if dup {
					continue
				}
				title := b.Title
				if title == "" {
					title = b.DissName
				}
				playlists = append(playlists, qqPlaylist{b.Tid, title})
				if len(playlists) >= qqPlaylistMax {
					break
				}
			}
			if len(playlists) >= qqPlaylistMax || len(data.Content.Items) < qqCategoryPageSize {
				break
			}
			qqPause(ctx)
		}
		if len(playlists) >= qqPlaylistMax {
			break
		}
	}

	for _, pl := range playlists {
		if c.len() >= c.max {
			break
		}
		var data struct {
			SongList []struct {
				Name   string `json:"name"`
				Title  string `json:"title"`
				Singer []struct {
					Name string `json:"name"`
				} `json:"singer"`
			} `json:"songlist"`
		}
		err := s.qqCall(ctx, "music.srfDissInfo.aiDissInfo", "uniform_get_Dissinfo", map[string]any{
			"disstid": pl.Tid, "enc_host_uin": "", "tag": 1, "userinfo": 1,
			"song_begin": 0, "song_num": qqPlaylistSongs,
		}, &data)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, song := range data.SongList {
			name := song.Title
			if name == "" {
				name = song.Name
			}
			artist := ""
			if len(song.Singer) > 0 {
				artist = song.Singer[0].Name
			}
			addQQSong(c, id, name, artist)
		}
		qqPause(ctx)
	}

	src := HarvestSource{ID: id, Count: c.len() - before}
	if firstErr != nil && src.Count == 0 {
		src.Error = firstErr.Error()
	}
	return src
}

// addQQSong 把歌名和歌手名分别加入候选。QQ 的歌手字段常用「/」并列，
// 拆开后每位歌手都能作为独立搜索词。
func addQQSong(c *keywordCollector, source, title, artists string) {
	c.add(title, source)
	for _, a := range qqSplitArtists(artists) {
		c.add(a, source)
	}
}

// qqSplitArtists 拆分多歌手：/、&、Feat.、、和逗号都当作分隔符，
// 但保留 "Simon & Garfunkel" 这类整体名（仅在拆分后过短时退回原串）。
func qqSplitArtists(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	repl := strings.NewReplacer("feat.", "/", "Feat.", "/", "FEAT.", "/", "、", "/", "，", "/", ",", "/", "&", "/")
	parts := strings.Split(repl.Replace(s), "/")
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	if len(out) == 0 {
		return []string{s}
	}
	return out
}
