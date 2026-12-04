// harvest.go 是夜间热词采集与预热（v4.1.0）。
//
// 目标：每天凌晨从各音源官网拿「热门 / 搜索关键词」，再在系统内部对每个词
// 走一次完整搜索，把结果写进搜索缓存；白天用户输入同样的词就能直接命中。
//
// 采集优先级：
//  1. 酷我官网搜索框的「热门搜索」与联想词（用户明确点名）；
//  2. 歌曲宝首页的搜索排行链接（用户明确点名，站点风控时允许失败）；
//  3. 三平台官方热歌/新歌/飙升榜的曲名（网易云、酷狗、酷我），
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
	harvestMaxKeywords  = 48
	harvestKeywordRunes = 24
)

// HarvestKeywords 采集各音源官网的热门/搜索词，按优先级合并去重。
func (s *Searcher) HarvestKeywords(ctx context.Context, max int) ([]HarvestCandidate, []HarvestSource) {
	if max <= 0 || max > 100 {
		max = harvestMaxKeywords
	}
	c := &keywordCollector{seen: map[string]bool{}, max: max}
	var sources []HarvestSource

	// 酷我：官网搜索框热词 + 前几个热词的联想词。
	var kuwoSeeds []string
	if words, err := s.kuwoHotWords(ctx, ""); err != nil {
		sources = append(sources, HarvestSource{ID: "kuwo-hot", Error: err.Error()})
	} else {
		before := c.len()
		for _, w := range words {
			c.add(w, "kuwo-hot")
		}
		kuwoSeeds = append(kuwoSeeds, words...)
		sources = append(sources, HarvestSource{ID: "kuwo-hot", Count: c.len() - before})
	}
	if len(kuwoSeeds) > 0 {
		before := c.len()
		// 只展开前 5 个热词，每个取前 4 条联想：足够补充「搜索关键词」，
		// 又不会把 20 个热词全部展开成上百个长尾词。
		for i, seed := range kuwoSeeds {
			if i >= 5 || c.len() >= c.max {
				break
			}
			words, err := s.kuwoHotWords(ctx, seed)
			if err != nil {
				continue
			}
			for j, w := range words {
				if j >= 4 {
					break
				}
				c.add(w, "kuwo-suggest")
			}
		}
		sources = append(sources, HarvestSource{ID: "kuwo-suggest", Count: c.len() - before})
	}

	// 歌曲宝：首页「昨日搜索排行」等链接。站点有 Cloudflare/限流，
	// 失败只记状态，不影响其它来源。
	before := c.len()
	if words, err := s.gequbaoHotWords(ctx); err != nil {
		sources = append(sources, HarvestSource{ID: "gequbao-hot", Error: err.Error()})
	} else {
		for _, w := range words {
			c.add(w, "gequbao-hot")
		}
		sources = append(sources, HarvestSource{ID: "gequbao-hot", Count: c.len() - before})
	}

	// 三平台榜单曲名：网易云/酷狗/酷我没有独立热词接口时也能贡献「热门」。
	before = c.len()
	charts := s.Charts(ctx, 12)
	if len(charts) > 0 {
		for _, ch := range charts {
			for _, it := range ch.Items {
				c.add(it.Title, "chart-"+ch.ID)
			}
		}
	}
	chartErr := ""
	for _, ch := range charts {
		if ch.Error != "" {
			chartErr = ch.Error
			break
		}
	}
	sources = append(sources, HarvestSource{ID: "charts", Count: c.len() - before, Error: chartErr})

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
	seen map[string]bool
	list []HarvestCandidate
	max  int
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

var gequbaoHotRe = regexp.MustCompile(`<a[^>]+href="/(?:s|search)/([^"#?]+)"[^>]*>(.*?)</a>`)

// gequbaoHotWords 从歌曲宝首页解析搜索排行链接。站点是服务端渲染 HTML，
// 热词通常就是 /s/<关键词> 的链接；解析不到就返回错误让任务记录状态。
func (s *Searcher) gequbaoHotWords(ctx context.Context) ([]string, error) {
	buf, _, err := s.gequbaoFetch(ctx, "GET", gequbaoBase+"/", "", nil)
	if err != nil {
		return nil, err
	}
	out := parseGequbaoHotHTML(string(buf))
	if len(out) == 0 {
		return nil, fmt.Errorf("歌曲宝首页没有解析到热词链接")
	}
	return out, nil
}

func parseGequbaoHotHTML(body string) []string {
	var out []string
	for _, m := range gequbaoHotRe.FindAllStringSubmatch(body, 200) {
		raw := m[1]
		if u, uerr := url.PathUnescape(raw); uerr == nil {
			raw = u
		}
		if w := cleanHarvestKeyword(raw); w != "" {
			out = append(out, w)
			continue
		}
		// 链接本身不可读时（例如被编码成拼音或带路径），退回链接文字。
		text := stripHTMLTags(m[2])
		if w := cleanHarvestKeyword(text); w != "" {
			out = append(out, w)
		}
	}
	return out
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

func stripHTMLTags(s string) string {
	return html.UnescapeString(htmlTagRe.ReplaceAllString(s, " "))
}
