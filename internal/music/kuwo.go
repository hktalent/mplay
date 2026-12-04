// kuwo.go 接入 kuwo.cn（酷我音乐）作为在线音源。
//
// 为什么单独一个文件：
//   - 酷我的搜索接口返回的是「单引号伪 JSON」，标准 encoding/json 解不动，
//     需要一个宽松解析器（parseKuwo）；
//   - 直链是带签名的临时地址（/抗盗链/ 段 + 小时级过期），必须现取现用，
//     所以解析结果只在内存里缓存一小段时间，绝不写进搜索结果里；
//   - 搜索结果里给前端的是本机相对地址 /api/kuwo/stream/<rid>，由 server 同源代理，
//     由 server 层现解析再 302，跨设备（对端共享）也不会拿到过期链接。
package music

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrKuwoClientOnly 表示酷我只回了「请使用客户端播放」的提示音。
// 这类曲目是版权/会员受限，换请求头也拿不到整首，只能换源或提示用户。
var ErrKuwoClientOnly = errors.New("酷我只提供客户端提示音")

// ErrAudioTooSmall 表示解析出来的音频小于 200KB，按残片/提示音处理，不播、不下载。
var ErrAudioTooSmall = errors.New("音频小于 200 KB")

const (
	kuwoSearchBase = "https://search.kuwo.cn/r.s"
	// kuwoWebSearchBase 是 www.kuwo.cn 站内搜索用的 JSON 接口（和页面 XHR 同一套），
	// 结果比旧版 r.s 更全；失败时回退旧接口。
	kuwoWebSearchBase = "https://www.kuwo.cn/search/searchMusicBykeyWord"
	kuwoAntiBase      = "https://antiserver.kuwo.cn/anti.s"
	kuwoUA            = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

	// kuwoStreamPath 是搜索结果里 track 的播放地址前缀，server 注册同名路由。
	kuwoStreamPath = "/api/kuwo/stream/"
	// kuwoPagePath 是官方歌曲页，用于「查看来源」和失败兜底。
	kuwoPageBase = "https://www.kuwo.cn/play_detail/"

	// kuwoURLCacheTTL 是直链缓存寿命：酷我签名大约 1 小时过期，取 30 分钟留余量。
	kuwoURLCacheTTL = 30 * time.Minute
)

// KuwoTrack 是搜索接口里的一条曲目（已经过了宽松解析与清洗）。
type KuwoTrack struct {
	RID      string  `json:"rid"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Duration float64 `json:"duration"`
	Cover    string  `json:"cover,omitempty"`
}

// KuwoRID 校验并规范化一个酷我 rid：只接受纯数字（或 MUSIC_数字）。
// 这个校验同时是 SSRF 的第一道门：rid 会被拼进请求 URL。
func KuwoRID(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "MUSIC_")
	s = strings.TrimPrefix(s, "MUSIC")
	s = strings.TrimPrefix(s, "_")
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

// KuwoStreamURL 是给前端播放用的相对地址（server 侧再解析成真实直链）。
func KuwoStreamURL(rid string) string { return kuwoStreamPath + rid }

// KuwoPageURL 是官方页面地址。
func KuwoPageURL(rid string) string { return kuwoPageBase + rid }

type kuwoURL struct {
	url string
	at  time.Time
}

func (s *Searcher) kuwoCachePut(rid, u string) {
	s.kuwoMu.Lock()
	if s.kuwoURLs == nil {
		s.kuwoURLs = map[string]kuwoURL{}
	}
	s.kuwoURLs[rid] = kuwoURL{url: u, at: time.Now()}
	// 简单上限：超过 2000 条先清掉过期的，仍超就整体清空（代价只是重新解析）。
	if len(s.kuwoURLs) > 2000 {
		now := time.Now()
		for k, v := range s.kuwoURLs {
			if now.Sub(v.at) > kuwoURLCacheTTL {
				delete(s.kuwoURLs, k)
			}
		}
		if len(s.kuwoURLs) > 2000 {
			s.kuwoURLs = map[string]kuwoURL{}
		}
	}
	s.kuwoMu.Unlock()
}

func (s *Searcher) kuwoCacheGet(rid string) (string, bool) {
	s.kuwoMu.Lock()
	defer s.kuwoMu.Unlock()
	v, ok := s.kuwoURLs[rid]
	if !ok || time.Since(v.at) > kuwoURLCacheTTL {
		return "", false
	}
	return v.url, true
}

// ResolveKuwo 把 rid 解析成可播放的临时直链。结果在进程内缓存 30 分钟。
func (s *Searcher) ResolveKuwo(ctx context.Context, rid string) (string, error) {
	rid, ok := KuwoRID(rid)
	if !ok {
		return "", fmt.Errorf("无效的酷我歌曲 ID")
	}
	if u, ok := s.kuwoCacheGet(rid); ok {
		return u, nil
	}
	if s.kuwoRecentlyBlocked(rid) {
		return "", ErrKuwoClientOnly
	}
	v := url.Values{}
	v.Set("type", "convert_url")
	v.Set("format", "mp3")
	v.Set("response", "url")
	v.Set("rid", "MUSIC_"+rid)

	body, err := s.getRaw(ctx, kuwoAntiBase+"?"+v.Encode(), map[string]string{
		"User-Agent": "Mozilla/5.0 (Windows NT 6.1; rv:45.0) Gecko/20100101 Firefox/45.0",
		"Referer":    "https://www.kuwo.cn/",
	}, 64<<10)
	if err != nil {
		return "", err
	}
	u := strings.TrimSpace(body)
	if !strings.HasPrefix(u, "http") || !strings.Contains(u, ".kuwo.cn/") || !strings.Contains(u, ".mp3") {
		// 接口失败时会返回 XML/错误文案，这里不要把原文回显给前端（可能很长）。
		return "", fmt.Errorf("酷我未返回可用的音频地址（可能已下架或版权受限）")
	}
	// 直链必须是 https，避免浏览器把 http 媒体当成不安全内容拦掉。
	u = strings.Replace(u, "http://", "https://", 1)

	// 关键校验：酷我对受限曲目也会给一个「能播」的地址，内容是 11 秒的
	// 「请使用酷我客户端播放」提示音。只取 1 字节看指纹，命中就判定不可播，
	// 让上层换源，而不是让用户听一句提示音还以为是播放失败。
	if meta, perr := probeAudio(ctx, s.http, u, "https://www.kuwo.cn/"); perr == nil {
		if isKuwoClientPrompt(meta) {
			s.kuwoMarkBlocked(rid)
			return "", ErrKuwoClientOnly
		}
		// 小于 200KB 的一律按残片处理：客户端提示音、十几秒试听、损坏文件
		// 都落在这一档，宁可换源也不要把垃圾送进播放器/曲库。
		if meta.Total > 0 && meta.Total < MinAudioBytes {
			s.kuwoMarkBlocked(rid)
			return "", ErrAudioTooSmall
		}
	}
	s.kuwoCachePut(rid, u)
	return u, nil
}

// kuwoBlockTTL 是「客户端提示音」判定的记忆时间：期间不再重复探测。
const kuwoBlockTTL = 10 * time.Minute

func (s *Searcher) kuwoRecentlyBlocked(rid string) bool {
	s.kuwoMu.Lock()
	defer s.kuwoMu.Unlock()
	at, ok := s.kuwoBlocked[rid]
	return ok && time.Since(at) < kuwoBlockTTL
}

func (s *Searcher) kuwoMarkBlocked(rid string) {
	s.kuwoMu.Lock()
	if s.kuwoBlocked == nil {
		s.kuwoBlocked = map[string]time.Time{}
	}
	s.kuwoBlocked[rid] = time.Now()
	// 顺手清掉过期的，避免长期运行后无限增长。
	if len(s.kuwoBlocked) > 4000 {
		for k, v := range s.kuwoBlocked {
			if time.Since(v) > kuwoBlockTTL {
				delete(s.kuwoBlocked, k)
			}
		}
	}
	s.kuwoMu.Unlock()
}

// FilterKuwoBlocked 只丢掉「已经确认过是客户端提示音」的酷我结果，不联网。
// 给共享搜索、广播这类高频出口用，避免把已知不可播的条目继续推给对端。
func (s *Searcher) FilterKuwoBlocked(in []Result) []Result {
	out := make([]Result, 0, len(in))
	for _, r := range in {
		if r.Source == "kuwo" {
			rid, ok := KuwoRID(strings.TrimPrefix(r.Key, "kuwo:"))
			if ok && s.kuwoRecentlyBlocked(rid) {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// FilterKuwoClientOnly 在搜索结果出站前做一次「真实可播」确认：
// 酷我对会员/版权曲目会返回 200 和一个 11 秒的「请使用客户端播放」提示音，
// 搜索接口本身看不出区别（付费标志和正常曲目完全一样），所以只能解析一次
// 直链并读 1 字节指纹；命中提示音或总大小不足 200KB 的条目直接从结果里删掉，
// 不送到前端。
//
// 只对当前页的酷我结果做，最多 24 条、并发 6，单条 2.5 秒；失败/超时一律
// 保留（fail-open），避免网络抖动把正常歌误删。解析成功的直链会进缓存，
// 用户点播放时不用再解析。
func (s *Searcher) FilterKuwoClientOnly(ctx context.Context, in []Result) []Result {
	kept := s.FilterKuwoBlocked(in)
	if len(kept) == 0 {
		return kept
	}
	const maxProbe = 24
	const workers = 6
	drop := make([]bool, len(kept))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	probed := 0
	for i := range kept {
		if kept[i].Source != "kuwo" || probed >= maxProbe {
			continue
		}
		rid, ok := KuwoRID(strings.TrimPrefix(kept[i].Key, "kuwo:"))
		if !ok {
			continue
		}
		probed++
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, rid string) {
			defer wg.Done()
			defer func() { <-sem }()
			pctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			defer cancel()
			if _, err := s.ResolveKuwo(pctx, rid); err != nil &&
				(errors.Is(err, ErrKuwoClientOnly) || errors.Is(err, ErrAudioTooSmall)) {
				drop[idx] = true
			}
		}(i, rid)
	}
	wg.Wait()
	out := make([]Result, 0, len(kept))
	for i, r := range kept {
		if !drop[i] {
			out = append(out, r)
		}
	}
	return out
}

// searchKuwo 调酷我搜索接口。失败只影响这一个源，不影响其它音源。
func (s *Searcher) searchKuwo(ctx context.Context, q string, limit int) ([]Result, error) {
	rn := limit
	if rn < 10 {
		rn = 10
	}
	if rn > SearchFetchLimit*2 {
		rn = SearchFetchLimit * 2
	}
	out, _, err := s.searchKuwoPage(ctx, q, 0, rn, limit)
	return out, err
}

// SearchKuwoPage 是给后台爬虫用的分页入口：page 从 0 开始，rn 是每页条数
// （酷我上限 60）。返回的 total 是接口自报的总条数，用来判断是否已经翻到底。
func (s *Searcher) SearchKuwoPage(ctx context.Context, q string, page, rn int) ([]Result, int, error) {
	if page < 0 {
		page = 0
	}
	if rn < 10 {
		rn = 10
	}
	if rn > SearchFetchLimit {
		rn = SearchFetchLimit
	}
	return s.searchKuwoPage(ctx, q, page, rn, rn)
}

func (s *Searcher) searchKuwoPage(ctx context.Context, q string, page, rn, limit int) ([]Result, int, error) {
	out, total, err := s.searchKuwoAt(ctx, kuwoWebSearchBase, q, page, rn, limit, false)
	if err == nil {
		return out, total, nil
	}
	// 新版接口被地区/风控挡住时，退回旧 r.s；旧接口只是排序和覆盖面差一些。
	out, total, err2 := s.searchKuwoAt(ctx, kuwoSearchBase, q, page, rn, limit, true)
	if err2 == nil {
		return out, total, nil
	}
	return nil, 0, fmt.Errorf("酷我搜索失败（新接口: %v；旧接口: %v）", err, err2)
}

func (s *Searcher) searchKuwoAt(ctx context.Context, base, q string, page, rn, limit int, legacy bool) ([]Result, int, error) {
	v := url.Values{}
	v.Set("all", q)
	v.Set("ft", "music")
	v.Set("client", "kt")
	v.Set("pn", strconv.Itoa(page))
	v.Set("rn", strconv.Itoa(rn))
	v.Set("rformat", "json")
	v.Set("encoding", "utf8")
	if legacy {
		v.Set("itemset", "web_2013")
	} else {
		v.Set("vipver", "1")
		v.Set("cluster", "0")
		v.Set("strategy", "2012")
		v.Set("mobi", "1")
		v.Set("issubtitle", "1")
		v.Set("show_copyright_off", "1")
	}

	body, err := s.getRaw(ctx, base+"?"+v.Encode(), map[string]string{
		"User-Agent": kuwoUA,
		"Accept":     "*/*",
		"Referer":    "https://www.kuwo.cn/",
	}, 8<<20)
	if err != nil {
		return nil, 0, err
	}
	root, err := parseKuwo(body)
	if err != nil {
		return nil, 0, err
	}
	m, ok := root.(map[string]any)
	if !ok {
		return nil, 0, fmt.Errorf("酷我返回结构异常")
	}
	total := 0
	if v := kstr(m, "TOTAL"); v != "" {
		total, _ = strconv.Atoi(v)
	}
	if msg := kstr(m, "SHOW"); msg == "0" && kstr(m, "TOTAL") == "" {
		// 有些地区会返回空壳；不算错误，交给上层显示「没有结果」。
		return nil, 0, nil
	}
	list, _ := m["abslist"].([]any)
	out := make([]Result, 0, len(list))
	for _, item := range list {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rid, ok := KuwoRID(kstr(entry, "MUSICRID"))
		if !ok {
			rid, ok = KuwoRID(kstr(entry, "DC_TARGETID"))
		}
		title := kuwoClean(kstr(entry, "NAME"))
		if !ok || title == "" {
			continue
		}
		// 只要真的能出 mp3 的条目，避免前端点进去才发现放不了。
		if fmts := strings.ToUpper(kstr(entry, "FORMATS")); fmts != "" && !strings.Contains(fmts, "MP3") {
			continue
		}
		// 新版接口把可下载格式塞在 MINFO 里；没有 mp3 的条目下载出来多半是
		// 试听片段或加密格式，直接跳过，避免后台队列反复失败。
		if mi := strings.ToLower(kstr(entry, "MINFO")); mi != "" && !strings.Contains(mi, "format:mp3") {
			continue
		}
		cover := strings.TrimSpace(kstr(entry, "web_albumpic_short"))
		if cover != "" && !strings.HasPrefix(cover, "http") {
			cover = "https://img1.kuwo.cn/star/albumcover/" + strings.TrimLeft(cover, "/")
		}
		artist := kuwoClean(kstr(entry, "ARTIST"))
		out = append(out, Result{
			Key:        "kuwo:" + rid,
			Source:     "kuwo",
			SourceName: "酷我音乐",
			Title:      title,
			Artist:     artist,
			Album:      kuwoClean(kstr(entry, "ALBUM")),
			Duration:   knum(entry, "DURATION"),
			Cover:      cover,
			Stream:     KuwoStreamURL(rid),
			Page:       KuwoPageURL(rid),
			Preview:    false,
			Format:     "mp3",
			Note:       "酷我直链，可在曲库里永久保存",
		})
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

// getRaw 取一段文本响应（限制体积），统一 UA 与超时由调用方 ctx 控制。
func (s *Searcher) getRaw(ctx context.Context, rawURL string, headers map[string]string, max int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	for k, val := range headers {
		req.Header.Set(k, val)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ---------- 酷我伪 JSON 解析 ----------
//
// 返回的正文形如 {'TOTAL':'3600','abslist':[{'NAME':'花海','ARTIST':'周杰伦'}]}：
// key 用单引号、字符串里可能夹着未转义的单引号（Guns N' Roses），数字不带引号，
// 还嵌套对象。这里实现一个小而宽松的解析器：遇到字符串里的单引号时，
// 看后面第一个非空白字符是不是分隔符，是才收尾，否则当成普通字符。

type kuwoParser struct {
	s string
	i int
}

func parseKuwo(s string) (any, error) {
	p := &kuwoParser{s: s}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (p *kuwoParser) errf(format string, args ...any) error {
	lo := p.i - 16
	if lo < 0 {
		lo = 0
	}
	hi := p.i + 16
	if hi > len(p.s) {
		hi = len(p.s)
	}
	args = append(args, p.i, p.s[lo:hi])
	return fmt.Errorf(format+"（位置 %d 附近：%q）", args...)
}

func (p *kuwoParser) skipSpace() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *kuwoParser) value() (any, error) {
	p.skipSpace()
	if p.i >= len(p.s) {
		return nil, p.errf("内容意外结束")
	}
	switch p.s[p.i] {
	case '{':
		return p.object()
	case '[':
		return p.array()
	case '\'', '"':
		return p.str()
	default:
		return p.bare()
	}
}

func (p *kuwoParser) object() (any, error) {
	p.i++ // {
	out := map[string]any{}
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, p.errf("对象没有闭合")
		}
		if p.s[p.i] == '}' {
			p.i++
			return out, nil
		}
		var key string
		if p.s[p.i] == '\'' || p.s[p.i] == '"' {
			k, err := p.str()
			if err != nil {
				return nil, err
			}
			key = k
		} else {
			k, err := p.bare()
			if err != nil {
				return nil, err
			}
			key, _ = k.(string)
		}
		p.skipSpace()
		if p.i < len(p.s) && p.s[p.i] == ':' {
			p.i++
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out[key] = v
		p.skipSpace()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
		}
	}
}

func (p *kuwoParser) array() (any, error) {
	p.i++ // [
	out := []any{}
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, p.errf("数组没有闭合")
		}
		if p.s[p.i] == ']' {
			p.i++
			return out, nil
		}
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.skipSpace()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
		}
	}
}

func (p *kuwoParser) str() (string, error) {
	quote := p.s[p.i]
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '\\' && p.i+1 < len(p.s) {
			// 只处理 \" \\ \' 这类简单转义；\uXXXX 原样保留（酷我不用）。
			b.WriteByte(p.s[p.i+1])
			p.i += 2
			continue
		}
		if c == quote {
			// 判断这是字符串结尾还是内容里的撇号：后面第一个非空白字符
			// 必须是结构分隔符，才认为收尾。
			next := p.terminatorAfter(p.i + 1)
			if next {
				p.i++
				return b.String(), nil
			}
			b.WriteByte(c)
			p.i++
			continue
		}
		b.WriteByte(c)
		p.i++
	}
	return "", p.errf("字符串没有闭合")
}

func (p *kuwoParser) terminatorAfter(from int) bool {
	for i := from; i < len(p.s); i++ {
		switch p.s[i] {
		case ' ', '\t', '\n', '\r':
			continue
		case ',', '}', ']', ':', ';':
			return true
		default:
			return false
		}
	}
	return true
}

func (p *kuwoParser) bare() (any, error) {
	start := p.i
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ',', '}', ']', ':', ' ', '\t', '\n', '\r':
			goto done
		default:
			p.i++
		}
	}
done:
	tok := p.s[start:p.i]
	if tok == "" {
		return nil, p.errf("空值")
	}
	switch tok {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null":
		return nil, nil
	}
	if n, err := strconv.ParseFloat(tok, 64); err == nil {
		return n, nil
	}
	return tok, nil
}

// kuwoClean 去掉接口里常见的 HTML 实体与多余空白（&nbsp; 在标题里很常见）。
func CleanKuwoText(s string) string { return kuwoClean(s) }

func kuwoClean(s string) string {
	s = html.UnescapeString(s)
	// 酷我新版搜索接口会把 JSON 里的 & 写成字面量 "u0026"（不是合法的
	// \u0026 转义），导致歌手变成「烟嗓船长u0026DJ佳丽」，进而污染下载
	// 文件名。这里把常见的 u00XX 还原成字符；只在匹配到完整 4 位十六进制
	// 时替换，正常歌名里的 "u0026" 文本几乎不会出现。
	s = kuwoUnescape(s)
	return strings.Join(strings.Fields(s), " ")
}

// kuwoUnescape 还原酷我伪 JSON 里漏掉反斜杠的 \u00XX 序列。
func kuwoUnescape(s string) string {
	const hex = "0123456789abcdefABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == 'u' && i+4 < len(s) && s[i+1] == '0' && s[i+2] == '0' &&
			strings.ContainsRune(hex, rune(s[i+3])) && strings.ContainsRune(hex, rune(s[i+4])) {
			b.WriteByte(byte(hexVal(s[i+3])<<4 | hexVal(s[i+4])))
			i += 4
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	default:
		return int(c-'A') + 10
	}
}

func kstr(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func knum(m map[string]any, k string) float64 {
	switch v := m[k].(type) {
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f
	}
	return 0
}
