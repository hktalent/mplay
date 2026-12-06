// harvest.go 是夜间热词采集与预热（v4.1.0）。
//
// 目标：每天凌晨从各音源官网拿「热门 / 搜索关键词」，再在系统内部对每个词
// 走一次完整搜索，把结果写进搜索缓存；白天用户输入同样的词就能直接命中。
//
// 采集优先级：
//  1. 歌曲宝四个榜单：热门音乐、周下载榜、周搜索榜、热词页（含分页，用户重点要求）；
//  2. QQ音乐 toplist / singer_list / category 三个页面（含分页）的歌曲名、歌手名；
//  3. 酷我 rankList / singers / playlists 三个页面（含分页）里的歌曲名；
//  4. 酷我官网搜索框的「热门搜索」与联想词；
//  4. 歌曲宝首页的搜索排行链接（作为四榜之外的补充）；
//  5. 三平台官方热歌/新歌/飙升榜的曲名（网易云、酷狗、酷我），
//     这一路复用现有 Charts，等于让没有独立搜索词接口的音源也能贡献热词。
//
// 全部采集失败不报错到前台：夜间任务只写日志，白天搜索照常工作。
package music

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// HarvestCandidate 是一条待预热的搜索词。
type HarvestCandidate struct {
	Text   string `json:"text"`
	Source string `json:"source"`
}

// HarvestSource 是一路采集器的执行结果，任务日志和状态接口会用。
type HarvestSource struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
	Error string `json:"error,omitempty"`
}

const (
	// 歌曲宝四个榜单全量会超过一千条，这里只做极端情况下的采集上限保护；
	// 采集结果全部进服务端持久化队列，跑不完下一轮继续。
	harvestMaxKeywords  = 200000
	harvestKeywordRunes = 24

	// 歌曲宝榜单分页上限：hot-music 一共 5 页；周榜每页 10 条、共 50 页，
	// 全部翻完，漏页由服务端下一轮继续补齐。
	gequbaoHotMusicPages = 5
	gequbaoWeekPages     = 50
	gequbaoHotWordsPages = 1
)

// harvestStep 是一个采集来源。按顺序执行，用 start 支持跨天从某个来源继续。
type harvestStep struct {
	id  string
	run func(context.Context, *keywordCollector) []HarvestSource
}

func (s *Searcher) harvestSteps() []harvestStep {
	return []harvestStep{
		{"gequbao-hot-music", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.harvestGequbaoSource(ctx, c, "gequbao-hot-music", "/hot-music", gequbaoHotMusicPages, parseGequbaoMusicHTML)}
		}},
		{"gequbao-week-download", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.harvestGequbaoSource(ctx, c, "gequbao-week-download", "/top/week-download", gequbaoWeekPages, parseGequbaoMusicHTML)}
		}},
		{"gequbao-week-search", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.harvestGequbaoSource(ctx, c, "gequbao-week-search", "/top/week-search", gequbaoWeekPages, parseGequbaoSearchHTML)}
		}},
		{"gequbao-hot-words", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.harvestGequbaoSource(ctx, c, "gequbao-hot-words", "/hot-words", gequbaoHotWordsPages, parseGequbaoSearchHTML)}
		}},
		{"qq-toplist", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.HarvestQQToplist(ctx, c)}
		}},
		{"qq-singers", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.HarvestQQSingers(ctx, c)}
		}},
		{"qq-category", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.HarvestQQCategory(ctx, c)}
		}},
		{"kuwo-rank", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.HarvestKuwoRanks(ctx, c)}
		}},
		{"kuwo-singers", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.HarvestKuwoSingers(ctx, c)}
		}},
		{"kuwo-playlists", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			return []HarvestSource{s.HarvestKuwoPlaylists(ctx, c)}
		}},
		{"kuwo-hot", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			var out []HarvestSource
			words, err := s.kuwoHotWords(ctx, "")
			if err != nil {
				out = append(out, HarvestSource{ID: "kuwo-hot", Error: err.Error()})
			} else {
				before := c.len()
				for _, w := range words {
					c.add(w, "kuwo-hot")
				}
				out = append(out, HarvestSource{ID: "kuwo-hot", Count: c.len() - before})
			}
			if len(words) > 0 {
				before := c.len()
				for i, seed := range words {
					if i >= 5 || c.len() >= c.max || ctx.Err() != nil {
						break
					}
					sugs, err := s.kuwoHotWords(ctx, seed)
					if err != nil {
						continue
					}
					for j, w := range sugs {
						if j >= 4 {
							break
						}
						c.add(w, "kuwo-suggest")
					}
				}
				out = append(out, HarvestSource{ID: "kuwo-suggest", Count: c.len() - before})
			}
			return out
		}},
		{"gequbao-hot", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			before := c.len()
			words, err := s.gequbaoHotWords(ctx)
			if err != nil {
				return []HarvestSource{{ID: "gequbao-hot", Error: err.Error()}}
			}
			for _, w := range words {
				c.add(w, "gequbao-hot")
			}
			return []HarvestSource{{ID: "gequbao-hot", Count: c.len() - before}}
		}},
		{"charts", func(ctx context.Context, c *keywordCollector) []HarvestSource {
			before := c.len()
			charts := s.Charts(ctx, 12)
			for _, ch := range charts {
				for _, it := range ch.Items {
					c.add(it.Title, "chart-"+ch.ID)
				}
			}
			errStr := ""
			for _, ch := range charts {
				if ch.Error != "" {
					errStr = ch.Error
					break
				}
			}
			return []HarvestSource{{ID: "charts", Count: c.len() - before, Error: errStr}}
		}},
	}
}

// HarvestKeywordsFrom 从第 start 个来源开始采集，每收到一个词就回调 onAdd
// （用于边采边入队，避免长时间采集完才落盘）。返回本轮采集到的词数、各来源
// 统计，以及下一轮应当从哪个来源开始（预算用完就顺移，保证各来源轮流跑到）。
func (s *Searcher) HarvestKeywordsFrom(ctx context.Context, max, start int, onAdd func(string, string)) (int, []HarvestSource, int) {
	if max <= 0 || max > harvestMaxKeywords {
		max = harvestMaxKeywords
	}
	c := &keywordCollector{seen: map[string]bool{}, max: max, onAdd: onAdd}
	steps := s.harvestSteps()
	if start < 0 || start >= len(steps) {
		start = 0
	}
	var sources []HarvestSource
	next := 0
	i := start
	for ; i < len(steps); i++ {
		if ctx.Err() != nil {
			break
		}
		sources = append(sources, steps[i].run(ctx, c)...)
		if ctx.Err() != nil {
			i++
			break
		}
	}
	if i < len(steps) {
		// 预算用完：剩下的来源本轮不跑，标记出来便于排查。
		for j := i; j < len(steps); j++ {
			sources = append(sources, HarvestSource{ID: steps[j].id, Error: "本轮采集预算用完，下次继续"})
		}
		next = i
	}
	if next >= len(steps) {
		next = 0
	}
	return len(c.list), sources, next
}

// HarvestKeywords 采集全部来源（兼容旧调用）。
func (s *Searcher) HarvestKeywords(ctx context.Context, max int) ([]HarvestCandidate, []HarvestSource) {
	if max <= 0 || max > harvestMaxKeywords {
		max = harvestMaxKeywords
	}
	c := &keywordCollector{seen: map[string]bool{}, max: max}
	steps := s.harvestSteps()
	var sources []HarvestSource
	for _, st := range steps {
		if ctx.Err() != nil {
			break
		}
		sources = append(sources, st.run(ctx, c)...)
	}
	return c.list, sources
}

// PrewarmSearch 对一个词做一次完整搜索并写回可播放结果缓存。
// 与前台搜索的区别：等满后台预算、走全部已启用音源，并顺手做可播放过滤，
// 这样白天命中缓存时不会先看到一堆试听/受限条目。
func (s *Searcher) PrewarmSearch(ctx context.Context, q string, limit int) (int, []string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return 0, []string{"搜索词为空"}
	}
	if limit <= 0 || limit > SearchFetchLimit {
		limit = SearchFetchLimit
	}
	results, errs, _ := s.liveSearch(ctx, q, limit)
	kept := s.FilterKuwoBlocked(PlayableResults(results))
	if len(kept) == 0 {
		// 全部被过滤时保留 liveSearch 写进去的原始结果：
		// 不要用空数组覆盖一次本来有数据的缓存，也不要把这个词
		// 当成「预热成功」合并进大家在搜。
		return 0, errs
	}
	if s.cache != nil {
		s.cache.Put(q, SearchFetchLimit, kept, errs)
	}
	return len(kept), errs
}

type keywordCollector struct {
	seen  map[string]bool
	list  []HarvestCandidate
	max   int
	onAdd func(text, source string)
}

func (c *keywordCollector) len() int { return len(c.list) }

func (c *keywordCollector) add(text, source string) {
	if len(c.list) >= c.max {
		return
	}
	text = cleanHarvestKeyword(text)
	if text == "" {
		return
	}
	k := strings.ToLower(text)
	if c.seen[k] {
		return
	}
	c.seen[k] = true
	c.list = append(c.list, HarvestCandidate{Text: text, Source: source})
	if c.onAdd != nil {
		c.onAdd(text, source)
	}
}

var harvestNoise = map[string]bool{
	"歌单": true, "排行榜": true, "歌手": true, "首页": true, "登录": true,
	"注册": true, "下载": true, "搜索": true, "热门": true, "更多": true,
}

// cleanHarvestKeyword 清洗采集到的原始词：去 HTML 实体、去「全部歌曲」这类
// 无信息后缀、限制长度，并过滤导航词和接口字段残留。
func cleanHarvestKeyword(s string) string {
	s = html.UnescapeString(strings.TrimSpace(s))
	s = strings.Trim(s, `"'“”‘’`)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || harvestNoise[s] {
		return ""
	}
	for _, bad := range []string{"RELWORD=", "SNUM=", "RNUM=", "TYPE=", "\n", "\r", "<", ">"} {
		if strings.Contains(s, bad) {
			return ""
		}
	}
	for _, suffix := range []string{"全部歌曲", "歌曲大全", "歌曲下载", "在线听"} {
		if strings.HasSuffix(s, suffix) && len([]rune(s)) > len([]rune(suffix)) {
			s = strings.TrimSpace(strings.TrimSuffix(s, suffix))
		}
	}
	if n := len([]rune(s)); n < 1 || n > harvestKeywordRunes {
		return ""
	}
	if harvestNoise[strings.ToLower(s)] {
		return ""
	}
	return s
}

type kuwoKeyResp struct {
	Code int      `json:"code"`
	Data []string `json:"data"`
}

// kuwoHotWords 调酷我官网搜索框接口：key 为空返回热门搜索，key 非空返回联想词。
func (s *Searcher) kuwoHotWords(ctx context.Context, key string) ([]string, error) {
	v := url.Values{}
	v.Set("key", key)
	v.Set("httpsStatus", "1")
	var r kuwoKeyResp
	err := s.getJSON(ctx, "https://www.kuwo.cn/openapi/v1/www/search/searchKey?"+v.Encode(), map[string]string{
		"Referer": "https://www.kuwo.cn/",
	}, &r)
	if err != nil {
		return nil, err
	}
	if r.Code != 200 {
		return nil, fmt.Errorf("酷我返回 code=%d", r.Code)
	}
	var out []string
	for _, item := range r.Data {
		if w := kuwoRelword(item); w != "" {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("酷我热词为空")
	}
	return out, nil
}

// kuwoRelword 兼容两种返回：热词直接是字符串，联想词是
// "RELWORD=周杰伦\r\nSNUM=...\r\nRNUM=...\r\nTYPE=0"。
func kuwoRelword(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "RELWORD=") {
		return s
	}
	line := strings.SplitN(s, "\n", 2)[0]
	return strings.TrimPrefix(strings.TrimSpace(line), "RELWORD=")
}

var gequbaoSearchLinkRe = regexp.MustCompile(`(?s)<a\s+[^>]*href="(?:https?://(?:www\.)?gequbao\.com)?/(?:s|search)/([^"#?]+)"[^>]*>(.*?)</a>`)
var gequbaoMusicLinkRe = regexp.MustCompile(`(?s)<a\s+[^>]*href="/music/(\d+)"[^>]*\btitle="([^"]+)"`)
var gequbaoPageMaxRe = regexp.MustCompile(`(?s)(?:max="(\d+)"|<b>\d+</b>\s*/\s*(\d+))`)

// gequbaoHotWords 从歌曲宝首页解析搜索排行链接。站点是服务端渲染 HTML，
// 热词通常就是 /s/<关键词> 的链接；解析不到就返回错误让任务记录状态。
func (s *Searcher) gequbaoHotWords(ctx context.Context) ([]string, error) {
	buf, _, err := s.gequbaoFetch(ctx, "GET", gequbaoBase+"/", "", nil)
	if err != nil {
		return nil, err
	}
	out := parseGequbaoSearchHTML(string(buf))
	if len(out) == 0 {
		return nil, fmt.Errorf("歌曲宝首页没有解析到热词链接")
	}
	return out, nil
}

// harvestGequbaoSource 抓一个榜单（含分页），把解析出的关键词加入收集器。
// 某页失败时保留已抓到的词，并把错误写进来源状态，方便夜间任务日志排查。
func (s *Searcher) harvestGequbaoSource(ctx context.Context, c *keywordCollector, id, path string, maxPages int, parse func(string) []string) HarvestSource {
	words, err := s.gequbaoPagedWords(ctx, path, maxPages, parse)
	before := c.len()
	for _, w := range words {
		c.add(w, id)
	}
	src := HarvestSource{ID: id, Count: c.len() - before}
	if err != nil {
		src.Error = err.Error()
	}
	return src
}

func (s *Searcher) gequbaoPagedWords(ctx context.Context, path string, maxPages int, parse func(string) []string) ([]string, error) {
	if maxPages <= 0 {
		maxPages = 1
	}
	var out []string
	var firstErr error
	pages := 0
	for page := 1; page <= maxPages; page++ {
		if pages > 0 && page > pages {
			break
		}
		pageURL := gequbaoBase + path
		if page > 1 {
			pageURL += "?page=" + strconv.Itoa(page)
		}
		buf, _, err := s.gequbaoFetch(ctx, "GET", pageURL, gequbaoBase+path, nil)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("第 %d 页: %w", page, err)
			}
			if page == 1 {
				break
			}
			continue
		}
		body := string(buf)
		if page == 1 {
			pages = parseGequbaoMaxPage(body)
			if pages > maxPages {
				pages = maxPages
			}
		}
		out = append(out, parse(body)...)
	}
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("歌曲宝 %s 没有解析到关键词", path)
	}
	return out, firstErr
}

// parseGequbaoMaxPage 从分页器读取总页数。歌曲宝同时输出 max="N" 和
// 「1 / N」，优先取较大的值；没有分页器时按 1 页处理。
func parseGequbaoMaxPage(body string) int {
	maxPage := 1
	for _, m := range gequbaoPageMaxRe.FindAllStringSubmatch(body, -1) {
		for i := 1; i < len(m); i++ {
			if m[i] == "" {
				continue
			}
			n, err := strconv.Atoi(m[i])
			if err == nil && n > maxPage {
				maxPage = n
			}
		}
	}
	return maxPage
}

// parseGequbaoMusicHTML 解析榜单里的歌曲行。每首歌有两个 /music/<id> 链接：
// 第一个 title 是「歌名 - 歌手」，第二个是「下载/播放」，按 id 去重即可。
func parseGequbaoMusicHTML(body string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range gequbaoMusicLinkRe.FindAllStringSubmatch(body, 400) {
		id, raw := m[1], html.UnescapeString(strings.TrimSpace(m[2]))
		if raw == "" || raw == "下载/播放" || seen[id] {
			continue
		}
		seen[id] = true
		// 搜索用歌名，不带歌手；歌手放在「 - 」后面，歌名本身也可能带括号。
		name := strings.TrimSpace(strings.SplitN(raw, " - ", 2)[0])
		if w := cleanHarvestKeyword(name); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// parseGequbaoSearchHTML 解析 /s/<关键词> 或 /search/<关键词> 链接。
// 热词页面有时用绝对 URL、有时用相对 URL，链接文字还可能带「搜索」按钮，
// 所以优先用 URL 里的关键词，失败再退回链接文字。
func parseGequbaoSearchHTML(body string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range gequbaoSearchLinkRe.FindAllStringSubmatch(body, 400) {
		raw := m[1]
		if u, err := url.PathUnescape(raw); err == nil {
			raw = u
		}
		candidates := []string{raw, stripHTMLTags(m[2])}
		for _, cand := range candidates {
			w := cleanHarvestKeyword(cand)
			if w == "" {
				continue
			}
			k := strings.ToLower(w)
			if !seen[k] {
				seen[k] = true
				out = append(out, w)
			}
			break
		}
	}
	return out
}

// parseGequbaoHotHTML 保留给首页热词测试与旧调用。
func parseGequbaoHotHTML(body string) []string {
	return parseGequbaoSearchHTML(body)
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

func stripHTMLTags(s string) string {
	return html.UnescapeString(htmlTagRe.ReplaceAllString(s, " "))
}
