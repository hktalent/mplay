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
	orig, cands, err := s.fallbackCandidates(ctx, key)
	if err != nil {
		return Fallback{}, err
	}
	wantTitle := normTitle(orig.Title)
	wantArtist := normTitle(orig.Artist)
	tried := 0
	for _, c := range cands {
		if fallbackRank(c, wantTitle, wantArtist) < 0 {
			continue
		}
		if tried >= 8 {
			break
		}
		tried++
		link, cacheKey, err := s.resolveForFallback(ctx, c, shortTrack(orig, c))
		if err != nil {
			continue
		}
		return Fallback{Link: link, Source: c.SourceName, CacheKey: cacheKey}, nil
	}
	return Fallback{}, fmt.Errorf("其它音源也没找到可播版本")
}

// FallbackStreams 返回最多 limit 个可播候选。下载不能只拿第一个：
// CDN 可能 403/断流/只给片段，拿到多个候选后可以逐个真下，直到落盘成功。
func (s *Searcher) FallbackStreams(ctx context.Context, key string, limit int) ([]Fallback, error) {
	orig, cands, err := s.fallbackCandidates(ctx, key)
	if err != nil {
		return nil, err
	}
	return s.collectFallbacks(ctx, orig, cands, limit)
}

// FallbackStreamsFor 不依赖搜索结果缓存，直接按歌名+歌手找多个可下载候选。
// 榜单、收藏、历史记录里的歌不在搜索缓存里，只有这个入口才能给它们换源。
func (s *Searcher) FallbackStreamsFor(ctx context.Context, title, artist string, limit int) ([]Fallback, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, fmt.Errorf("缺少歌名，无法换源")
	}
	orig := Result{Title: title, Artist: strings.TrimSpace(artist)}
	cands, err := s.fallbackCandidatesFor(ctx, orig)
	if err != nil {
		return nil, err
	}
	return s.collectFallbacks(ctx, orig, cands, limit)
}

// collectFallbacks 把排好序的候选逐个解析成直链，最多返回 limit 个。
func (s *Searcher) collectFallbacks(ctx context.Context, orig Result, cands []Result, limit int) ([]Fallback, error) {
	if limit <= 0 {
		limit = 6
	}
	if limit > 12 {
		limit = 12
	}
	wantTitle := normTitle(orig.Title)
	wantArtist := normTitle(orig.Artist)
	out := make([]Fallback, 0, limit)
	seen := map[string]bool{}
	tried := 0
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		if fallbackRank(c, wantTitle, wantArtist) < 0 {
			continue
		}
		if tried >= 12 {
			break
		}
		tried++
		link, cacheKey, err := s.resolveForFallback(ctx, c, shortTrack(orig, c))
		if err != nil || link == "" || seen[link] {
			continue
		}
		seen[link] = true
		out = append(out, Fallback{Link: link, Source: c.SourceName, CacheKey: cacheKey})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("其它音源也没找到可播版本")
	}
	return out, nil
}

// fallbackCandidates 并发搜其它音源，返回原曲与按「同歌名/同歌手 + 音源偏好」排好序的候选。
func (s *Searcher) fallbackCandidates(ctx context.Context, key string) (Result, []Result, error) {
	if s.cache == nil {
		return Result{}, nil, fmt.Errorf("没有可用的搜索结果缓存，无法换源")
	}
	orig, ok := s.cache.FindResult(key)
	if !ok || strings.TrimSpace(orig.Title) == "" {
		return Result{}, nil, fmt.Errorf("缓存里找不到这首歌，无法换源")
	}
	cands, err := s.fallbackCandidatesFor(ctx, orig)
	return orig, cands, err
}

// fallbackCandidatesFor 按给定原曲并发搜其它音源并排序。
func (s *Searcher) fallbackCandidatesFor(ctx context.Context, orig Result) ([]Result, error) {
	var cands []Result
	var mu sync.Mutex
	var wg sync.WaitGroup
	add := func(rs []Result) {
		mu.Lock()
		cands = append(cands, rs...)
		mu.Unlock()
	}
	query := strings.TrimSpace(orig.Title + " " + orig.Artist)
	if s.cfg.EnableNeteaseSong {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := s.searchNetease(ctx, query, 12); err == nil {
				add(rs)
			}
		}()
	}
	if s.cfg.EnableKuwo {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := s.searchKuwo(ctx, query, 12); err == nil {
				add(rs)
			}
		}()
	}
	if s.cfg.EnableKugouSearch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := s.searchKugou(ctx, query, 12); err == nil {
				add(rs)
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
				add(rs)
			}
		}()
	}
	wg.Wait()

	wantTitle := normTitle(orig.Title)
	wantArtist := normTitle(orig.Artist)
	// 排序：先按「同歌名/同歌手」分档，同档内优先歌曲宝——
	// 它给完整 128k，且不需要会员；网易云/酷狗常在这类歌上返回试听片段。
	// 只按档位排会让「前 4 个候选全是网易云试听」把歌曲宝挤掉。
	for i := 1; i < len(cands); i++ {
		for j := i; j > 0 && fallbackScore(cands[j], wantTitle, wantArtist) < fallbackScore(cands[j-1], wantTitle, wantArtist); j-- {
			cands[j], cands[j-1] = cands[j-1], cands[j]
		}
	}
	return cands, nil
}

func fallbackRank(r Result, wantTitle, wantArtist string) int {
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

func fallbackScore(r Result, wantTitle, wantArtist string) int {
	rk := fallbackRank(r, wantTitle, wantArtist)
	if rk < 0 {
		return 1 << 20
	}
	bias := 3
	switch r.Source {
	case "gequbao":
		bias = 0
	case "kuwo":
		bias = 4
	case "netease":
		bias = 1
	case "kugou":
		bias = 2
	}
	return rk*10 + bias
}

// shortTrack 判断候选本身是不是「本来就短」的曲目（如 47 秒的间奏/小品）。
// 这类曲目文件天然小于 400KB，不能按试听残片丢弃；只有时长未知或
// 原曲明显超过两分钟时，才用体积做残片判定。
func shortTrack(orig, cand Result) bool {
	if cand.Duration > 0 && cand.Duration <= 120 {
		return true
	}
	return orig.Duration > 0 && orig.Duration <= 120
}

func (s *Searcher) resolveForFallback(ctx context.Context, r Result, allowShort bool) (link, cacheKey string, err error) {
	switch r.Source {
	case "kuwo":
		id := strings.TrimPrefix(r.Key, "kuwo:")
		u, err := s.ResolveKuwo(ctx, id)
		if err != nil {
			return "", "", err
		}
		meta, perr := probeAudio(ctx, s.http, u, "https://www.kuwo.cn/")
		if perr == nil && !allowShort && looksTruncated(meta) {
			return "", "", fmt.Errorf("酷我只返回试听片段")
		}
		return u, "kuwo-" + id, nil
	case "netease":
		id := strings.TrimPrefix(r.Key, "netease:")
		u, err := s.ResolveNetease(ctx, id)
		if err != nil {
			return "", "", err
		}
		meta, perr := probeAudio(ctx, s.http, u, "https://music.163.com/")
		if perr == nil && !allowShort && looksTruncated(meta) {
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
		if perr == nil && !allowShort && looksTruncated(meta) {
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
		if perr == nil && !allowShort && looksTruncated(meta) {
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
