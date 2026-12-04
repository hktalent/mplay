// fallback.go 做「同曲换源」（v3.2.0）。
//
// 酷我的收费/版权曲目只回 11 秒客户端提示音（见 probe.go）。与其让用户听一句
// 「请使用酷我客户端」，不如用歌名+歌手去网易云/酷狗找同一首可播的版本：
//   - 只挑歌名归一化后完全一致的候选，避免放到翻唱/伴奏；
//   - 同歌手优先；
//   - 解析出直链后再探一次长度，太短（试听片段）就跳过。
//
// 拿不到就直接返回错误，前端照常提示换源。
package music

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode"
)

// Fallback 是一次成功换源的结果。
type Fallback struct {
	Link     string // 可播直链
	Source   string // 音源展示名，如「网易云音乐」
	CacheKey string // 落盘缓存用的稳定 key，如 netease-123
}

// FallbackStream 用搜索结果缓存里的 key 找回歌名/歌手，再去别的音源找可播版本。
func (s *Searcher) FallbackStream(ctx context.Context, key string) (Fallback, error) {
	if s.cache == nil {
		return Fallback{}, fmt.Errorf("没有可用的搜索结果缓存，无法换源")
	}
	orig, ok := s.cache.FindResult(key)
	if !ok || strings.TrimSpace(orig.Title) == "" {
		return Fallback{}, fmt.Errorf("缓存里找不到这首歌，无法换源")
	}

	type cand struct {
		r Result
	}
	var cands []cand
	var mu sync.Mutex
	var wg sync.WaitGroup

	query := strings.TrimSpace(orig.Title + " " + orig.Artist)
	if s.cfg.EnableNeteaseSong {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := s.searchNetease(ctx, query, 12); err == nil {
				mu.Lock()
				for _, r := range rs {
					cands = append(cands, cand{r})
				}
				mu.Unlock()
			}
		}()
	}
	if s.cfg.EnableKugouSearch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := s.searchKugou(ctx, query, 12); err == nil {
				mu.Lock()
				for _, r := range rs {
					cands = append(cands, cand{r})
				}
				mu.Unlock()
			}
		}()
	}
	// 歌曲宝是「同一个世界」的中文曲库兜底：酷我限权的歌它经常有完整 128k，
	// 而且下载只需一次详情页解析，比在网易云/酷狗里碰会员墙稳。
	if s.cfg.EnableGequbao {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := s.searchGequbao(ctx, query, 12); err == nil {
				mu.Lock()
				for _, r := range rs {
					cands = append(cands, cand{r})
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	wantTitle := normTitle(orig.Title)
	wantArtist := normTitle(orig.Artist)
	rank := func(r Result) int {
		if normTitle(r.Title) != wantTitle {
			return -1
		}
		switch {
		case wantArtist != "" && strings.Contains(normTitle(r.Artist), wantArtist):
			return 0
		case wantArtist != "" && strings.Contains(wantArtist, normTitle(r.Artist)):
			return 1
		default:
			return 2
		}
	}
	// 排序：先按「同歌名/同歌手」分档，同档内优先歌曲宝——
	// 它给完整 128k，且不需要会员；网易云/酷狗常在这类歌上返回试听片段。
	// 只按档位排会让「前 4 个候选全是网易云试听」把歌曲宝挤掉。
	srcBias := func(src string) int {
		switch src {
		case "gequbao":
			return 0
		case "netease":
			return 1
		case "kugou":
			return 2
		}
		return 3
	}
	score := func(r Result) int {
		rk := rank(r)
		if rk < 0 {
			return 1 << 20
		}
		return rk*10 + srcBias(r.Source)
	}
	for i := 1; i < len(cands); i++ {
		for j := i; j > 0 && score(cands[j].r) < score(cands[j-1].r); j-- {
			cands[j], cands[j-1] = cands[j-1], cands[j]
		}
	}

	tried := 0
	for _, c := range cands {
		if rank(c.r) < 0 {
			continue
		}
		if tried >= 8 {
			break
		}
		tried++
		link, cacheKey, err := s.resolveForFallback(ctx, c.r)
		if err != nil {
			continue
		}
		return Fallback{Link: link, Source: c.r.SourceName, CacheKey: cacheKey}, nil
	}
	return Fallback{}, fmt.Errorf("酷我这首只提供客户端提示音，其它音源也没找到可播版本")
}

func (s *Searcher) resolveForFallback(ctx context.Context, r Result) (link, cacheKey string, err error) {
	switch r.Source {
	case "netease":
		id := strings.TrimPrefix(r.Key, "netease:")
		u, err := s.ResolveNetease(ctx, id)
		if err != nil {
			return "", "", err
		}
		meta, perr := probeAudio(ctx, s.http, u, "https://music.163.com/")
		if perr == nil && looksTruncated(meta) {
			return "", "", fmt.Errorf("网易云只返回试听片段")
		}
		return u, "netease-" + id, nil
	case "kugou":
		hash := strings.TrimPrefix(r.Key, "kugou:")
		u, err := s.ResolveKugou(ctx, hash)
		if err != nil {
			return "", "", err
		}
		meta, perr := probeAudio(ctx, s.http, u, "https://www.kugou.com/")
		if perr == nil && looksTruncated(meta) {
			return "", "", fmt.Errorf("酷狗只返回试听片段")
		}
		return u, "kugou-" + hash, nil
	case "gequbao":
		id := strings.TrimPrefix(r.Key, "gequbao:")
		u, err := s.ResolveGequbao(ctx, id)
		if err != nil {
			return "", "", err
		}
		// 歌曲宝给的是酷我 CDN，Referer 必须是酷我域名（实测 gequbao 的会 403）。
		meta, perr := probeAudio(ctx, s.http, u, "https://www.kuwo.cn/")
		if perr == nil && looksTruncated(meta) {
			return "", "", fmt.Errorf("歌曲宝只返回试听片段")
		}
		return u, "gequbao-" + id, nil
	default:
		return "", "", fmt.Errorf("不支持的音源 %s", r.Source)
	}
}

// normTitle 把歌名/歌手归一化：小写、去掉空白和常见标点、全角括号统一。
func normTitle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '（':
			r = '('
		case '）':
			r = ')'
		case '《':
			r = '<'
		case '》':
			r = '>'
		}
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
