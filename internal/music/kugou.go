// kugou.go 把酷狗音乐的「歌曲搜索」接进聚合搜索（v3.1.0）。
//
// 两条链路：
//   - 搜索：mobilecdn 的 /api/v3/search/song，接口简单、中文命中率高，
//     返回 hash/歌名/歌手/专辑/时长/封面模板；
//   - 播放：trackercdn 的 /i/?cmd=4 现解析（key = md5(hash + "kgcloud")）。
//     免费曲目返回 CDN 地址，付费曲目返回 status=0，这里如实报错。
//
// 和酷我一样，结果里给前端的是本机相对地址 /api/kugou/stream/<hash>，
// 真正的直链只在进程内缓存一小段时间，不进搜索结果缓存。
package music

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	kugouSearchBase = "http://mobilecdn.kugou.com/api/v3/search/song"
	kugouTracker    = "http://trackercdn.kugou.com/i/"
	kugouPageBase   = "https://www.kugou.com/song/#hash="

	kugouStreamPath = "/api/kugou/stream/"

	kugouURLCacheTTL = 20 * time.Minute
)

type kugouURL struct {
	url string
	at  time.Time
}

type kugouSearchResp struct {
	Status int `json:"status"`
	Data   struct {
		Total int `json:"total"`
		Info  []struct {
			Hash       string `json:"hash"`
			Hash320    string `json:"320hash"`
			HashSQ     string `json:"sqhash"`
			SongName   string `json:"songname"`
			SingerName string `json:"singername"`
			AlbumName  string `json:"album_name"`
			AlbumID    string `json:"album_id"`
			Duration   int    `json:"duration"`
			PayType    int    `json:"pay_type"`
			ExtName    string `json:"extname"`
			TransParam struct {
				UnionCover string `json:"union_cover"`
			} `json:"trans_param"`
		} `json:"info"`
	} `json:"data"`
}

// KugouStreamURL 是给前端播放用的相对地址。
func KugouStreamURL(hash string) string { return kugouStreamPath + hash }

// KugouPageURL 是官方页面地址。
func KugouPageURL(hash string) string { return kugouPageBase + hash }

// KugouHash 校验 hash：酷狗 hash 是 32 位十六进制。
func KugouHash(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) != 32 {
		return "", false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return "", false
		}
	}
	return s, true
}

func (s *Searcher) kugouCachePut(hash, u string) {
	s.kugouMu.Lock()
	if s.kugouURLs == nil {
		s.kugouURLs = map[string]kugouURL{}
	}
	s.kugouURLs[hash] = kugouURL{url: u, at: time.Now()}
	if len(s.kugouURLs) > 1500 {
		now := time.Now()
		for k, v := range s.kugouURLs {
			if now.Sub(v.at) > kugouURLCacheTTL {
				delete(s.kugouURLs, k)
			}
		}
		if len(s.kugouURLs) > 1500 {
			s.kugouURLs = map[string]kugouURL{}
		}
	}
	s.kugouMu.Unlock()
}

func (s *Searcher) kugouCacheGet(hash string) (string, bool) {
	s.kugouMu.Lock()
	defer s.kugouMu.Unlock()
	v, ok := s.kugouURLs[hash]
	if !ok || time.Since(v.at) > kugouURLCacheTTL {
		return "", false
	}
	return v.url, true
}

// ResolveKugou 把歌曲 hash 解析成可播放的 CDN 地址。
func (s *Searcher) ResolveKugou(ctx context.Context, hash string) (string, error) {
	hash, ok := KugouHash(hash)
	if !ok {
		return "", fmt.Errorf("无效的酷狗歌曲 hash")
	}
	if u, ok := s.kugouCacheGet(hash); ok {
		return u, nil
	}
	sum := md5.Sum([]byte(hash + "kgcloud"))
	key := hex.EncodeToString(sum[:])
	u := kugouTracker + "?cmd=4&hash=" + hash + "&key=" + key +
		"&pid=1&behavior=play&app_id=1000&forceDown=0&vip=1"
	var body struct {
		Status int    `json:"status"`
		URL    string `json:"url"`
		Error  string `json:"error"`
	}
	raw, err := s.getRaw(ctx, u, map[string]string{
		"User-Agent": "Mozilla/5.0 (Windows NT 6.1; rv:45.0) Gecko/20100101 Firefox/45.0",
	}, 64<<10)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		return "", fmt.Errorf("酷狗解析返回无法识别")
	}
	if body.Status != 1 || !strings.HasPrefix(body.URL, "http") {
		msg := strings.TrimSpace(body.Error)
		if msg == "" {
			msg = "版权受限或需要付费"
		}
		return "", fmt.Errorf("酷狗未返回可播放地址（%s）", msg)
	}
	link := body.URL
	if strings.HasPrefix(link, "http://") {
		link = "https://" + strings.TrimPrefix(link, "http://")
	}
	s.kugouCachePut(hash, link)
	return link, nil
}

// searchKugou 调酷狗搜索接口。
func (s *Searcher) searchKugou(ctx context.Context, q string, limit int) ([]Result, error) {
	n := limit
	if n < 10 {
		n = 10
	}
	if n > SearchFetchLimit {
		n = SearchFetchLimit
	}
	v := url.Values{}
	v.Set("format", "json")
	v.Set("keyword", q)
	v.Set("page", "1")
	v.Set("pagesize", strconv.Itoa(n))

	var resp kugouSearchResp
	if err := s.getJSON(ctx, kugouSearchBase+"?"+v.Encode(), map[string]string{
		"Referer": "https://www.kugou.com/",
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Status != 1 {
		return nil, fmt.Errorf("酷狗搜索返回 status=%d", resp.Status)
	}
	out := make([]Result, 0, len(resp.Data.Info))
	for _, it := range resp.Data.Info {
		hash, ok := KugouHash(it.Hash)
		if !ok || strings.TrimSpace(it.SongName) == "" {
			continue
		}
		cover := strings.ReplaceAll(strings.TrimSpace(it.TransParam.UnionCover), "{size}", "400")
		note := "酷狗音乐 · 免费曲目可直接播放"
		if it.PayType > 0 {
			note = "酷狗音乐 · 版权付费，可能无法直接播放"
		}
		format := strings.TrimSpace(it.ExtName)
		if format == "" {
			format = "mp3"
		}
		out = append(out, Result{
			Key:        "kugou:" + hash,
			Source:     "kugou",
			SourceName: "酷狗音乐",
			Title:      strings.TrimSpace(it.SongName),
			Artist:     strings.TrimSpace(it.SingerName),
			Album:      strings.TrimSpace(it.AlbumName),
			Duration:   float64(it.Duration),
			Cover:      cover,
			Stream:     KugouStreamURL(hash),
			Page:       KugouPageURL(hash),
			Preview:    false,
			Format:     format,
			Note:       note,
		})
	}
	return out, nil
}
