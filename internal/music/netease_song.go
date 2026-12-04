// netease_song.go 把网易云的「歌曲搜索」接进聚合搜索（v3.1.0）。
//
// 之前 netease.go 只做「按歌词找歌」，不返回可播放地址；这里补上两条链路：
//   - 搜索：music.163.com 站内搜索用的 /api/search/get/web，能按歌名/歌手搜，
//     中文命中率远高于 iTunes，返回歌名/歌手/专辑/时长/歌曲 ID；
//   - 播放：官方公开的「外链播放」地址 /song/media/outer/url?id=<id>.mp3。
//     免费曲目会 302 到 CDN，会员/无版权曲目会 302 到 /404，这里据此判断是否可播。
//
// 搜索结果里给前端的是本机相对地址 /api/netease/stream/<id>，由 server 层现解析
// 并把字节同源代理回浏览器（跨域媒体接 WebAudio 会被静音）。CDN 地址带时效参数，
// 所以临时直链只放进程内缓存，不写进搜索结果。
package music

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	neteaseSearchURL = "https://music.163.com/api/search/get/web"
	neteaseOuterURL  = "https://music.163.com/song/media/outer/url"
	neteasePageBase  = "https://music.163.com/#/song?id="

	neteaseStreamPath = "/api/netease/stream/"

	// neteaseURLCacheTTL 是外链地址的缓存寿命；官方外链本身没签名，但 CDN 地址
	// 会带时效参数，取 20 分钟留余量。
	neteaseURLCacheTTL = 20 * time.Minute
)

type neteaseURL struct {
	url string
	at  time.Time
}

// neteaseSongResp 是站内搜索接口的返回结构（只取用得到的字段）。
type neteaseSongResp struct {
	Code   int `json:"code"`
	Result struct {
		SongCount int `json:"songCount"`
		Songs     []struct {
			ID       int64  `json:"id"`
			Name     string `json:"name"`
			Duration int64  `json:"duration"` // 毫秒
			Fee      int    `json:"fee"`      // 1=VIP，8=免费，0=免费
			Artists  []struct {
				Name string `json:"name"`
			} `json:"artists"`
			Album struct {
				Name   string `json:"name"`
				PicURL string `json:"picUrl"`
			} `json:"album"`
		} `json:"songs"`
	} `json:"result"`
}

// NeteaseStreamURL 是给前端播放用的相对地址。
func NeteaseStreamURL(id string) string { return neteaseStreamPath + id }

// NeteasePageURL 是官方歌曲页。
func NeteasePageURL(id string) string { return neteasePageBase + id }

// NeteaseID 校验歌曲 ID：只接受纯数字，避免把任意字符串拼进请求 URL。
func NeteaseID(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 20 {
		return "", false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return s, true
}

func (s *Searcher) neteaseCachePut(id, u string) {
	s.neteaseMu.Lock()
	if s.neteaseURLs == nil {
		s.neteaseURLs = map[string]neteaseURL{}
	}
	s.neteaseURLs[id] = neteaseURL{url: u, at: time.Now()}
	if len(s.neteaseURLs) > 1500 {
		now := time.Now()
		for k, v := range s.neteaseURLs {
			if now.Sub(v.at) > neteaseURLCacheTTL {
				delete(s.neteaseURLs, k)
			}
		}
		if len(s.neteaseURLs) > 1500 {
			s.neteaseURLs = map[string]neteaseURL{}
		}
	}
	s.neteaseMu.Unlock()
}

func (s *Searcher) neteaseCacheGet(id string) (string, bool) {
	s.neteaseMu.Lock()
	defer s.neteaseMu.Unlock()
	v, ok := s.neteaseURLs[id]
	if !ok || time.Since(v.at) > neteaseURLCacheTTL {
		return "", false
	}
	return v.url, true
}

// ResolveNetease 把歌曲 ID 解析成可播放的 CDN 地址。
// 免费曲目返回 302 + CDN 地址；会员/下架曲目返回 302 到 /404，这里直接报错。
func (s *Searcher) ResolveNetease(ctx context.Context, id string) (string, error) {
	id, ok := NeteaseID(id)
	if !ok {
		return "", fmt.Errorf("无效的网易云歌曲 ID")
	}
	if u, ok := s.neteaseCacheGet(id); ok {
		return u, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, neteaseOuterURL+"?id="+id+".mp3", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120 Safari/537.36")
	req.Header.Set("Referer", "https://music.163.com/")
	resp, err := s.noRedirect.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	loc := strings.TrimSpace(resp.Header.Get("Location"))
	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusMovedPermanently {
		if loc == "" || strings.Contains(loc, "/404") {
			return "", fmt.Errorf("网易云未提供可播放地址（会员曲目或无版权）")
		}
		u := loc
		if strings.HasPrefix(u, "http://") {
			u = "https://" + strings.TrimPrefix(u, "http://")
		}
		if !strings.HasPrefix(u, "https://") {
			return "", fmt.Errorf("网易云返回的地址不合法")
		}
		s.neteaseCachePut(id, u)
		return u, nil
	}
	return "", fmt.Errorf("网易云未提供可播放地址（HTTP %d）", resp.StatusCode)
}

// searchNetease 调网易云站内搜索，返回歌曲级结果。
func (s *Searcher) searchNetease(ctx context.Context, q string, limit int) ([]Result, error) {
	n := limit
	if n < 10 {
		n = 10
	}
	if n > SearchFetchLimit {
		n = SearchFetchLimit
	}
	v := url.Values{}
	v.Set("s", q)
	v.Set("type", "1") // 1=单曲
	v.Set("limit", strconv.Itoa(n))
	v.Set("offset", "0")

	var resp neteaseSongResp
	if err := s.getJSON(ctx, neteaseSearchURL+"?"+v.Encode(), map[string]string{
		"Referer": "https://music.163.com/",
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, fmt.Errorf("网易云搜索返回 code=%d", resp.Code)
	}
	out := make([]Result, 0, len(resp.Result.Songs))
	for _, song := range resp.Result.Songs {
		if song.ID <= 0 || strings.TrimSpace(song.Name) == "" {
			continue
		}
		names := make([]string, 0, len(song.Artists))
		for _, a := range song.Artists {
			if n := strings.TrimSpace(a.Name); n != "" {
				names = append(names, n)
			}
		}
		id := strconv.FormatInt(song.ID, 10)
		note := "网易云 · 免费曲目可直接播放"
		if song.Fee == 1 {
			note = "网易云 · 会员曲目，可能无法直接播放"
		}
		out = append(out, Result{
			Key:        "netease:" + id,
			Source:     "netease",
			SourceName: "网易云音乐",
			Title:      strings.TrimSpace(song.Name),
			Artist:     strings.Join(names, " / "),
			Album:      strings.TrimSpace(song.Album.Name),
			Duration:   float64(song.Duration) / 1000,
			Cover:      song.Album.PicURL,
			Stream:     NeteaseStreamURL(id),
			Page:       NeteasePageURL(id),
			Preview:    false,
			Format:     "mp3",
			Note:       note,
		})
	}
	return out, nil
}
