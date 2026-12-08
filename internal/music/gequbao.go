// gequbao.go 是「歌曲宝」(gequbao.com) 音源适配（v3.4.6）。
//
// 站点结构（2026-12 实测）：
//   - 搜索页 GET /s/<关键词> 是服务端渲染的 HTML，一页 20 首，行内是
//     <a href="/music/<id>" title="歌名 - 歌手">；
//   - 详情页 GET /music/<id> 里内嵌 window.appData（play_id / 歌名 / 歌手 /
//     封面 / 时长 "03:43"），歌词也直接写在 #content-lrc 里；
//   - 取播放地址 POST /member/common-play-url（form: id=play_id&purpose=play），
//     返回 signed CDN 直链，约几十分钟过期。
//
// 三个必须守住的点：
//  1. 站点有 Cloudflare + 每窗口 20 次限流：每次请求随机 User-Agent，并做
//     最小间隔节流；失败只影响本音源，不能拖垮整次聚合搜索。
//  2. 直链是临时的：只放进程内缓存（20 分钟），不进搜索结果落盘缓存。
//  3. 不碰付费/验证码分支：解析不到就如实报错，交给换源与 P2P 兜底。
package music

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const gequbaoBase = "https://www.gequbao.com"

// gequbaoStreamPath 是「按站内 id 现取直链」的代理路径。
const gequbaoStreamPath = "/api/gequbao/stream/"

// GequbaoStreamURL 是给前端播放用的相对地址。
func GequbaoStreamURL(id string) string { return gequbaoStreamPath + id }

// gequbaoUAs 是轮换用的桌面浏览器 UA：站点按 UA + 频率做风控，
// 固定 UA 连续请求更容易被 429。每次请求随机取一条。
var gequbaoUAs = []string{
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/121.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.3 Safari/605.1.15",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:123.0) Gecko/20100101 Firefox/123.0",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.2210.91",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/121.0.0.0 Safari/537.36 Edg/121.0.0.0",
}

func gequbaoUA() string { return gequbaoUAs[rand.Intn(len(gequbaoUAs))] }

// gequbaoClient 单独一个客户端：站点慢/被墙时不占用搜索主客户端的连接。
var gequbaoClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	},
}

// gequbaoGate 是全局最小间隔：同一进程里并发搜索时也别把站点打爆。
var gequbaoGate struct {
	mu   sync.Mutex
	last time.Time
}

func gequbaoWait(ctx context.Context) error {
	gequbaoGate.mu.Lock()
	defer gequbaoGate.mu.Unlock()
	if d := 350*time.Millisecond - time.Since(gequbaoGate.last); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	gequbaoGate.last = time.Now()
	return nil
}

func (s *Searcher) gequbaoFetch(ctx context.Context, method, rawURL, referer string, form url.Values) ([]byte, int, error) {
	if err := gequbaoWait(ctx); err != nil {
		return nil, 0, err
	}
	var body *strings.Reader
	ct := ""
	if form != nil {
		body = strings.NewReader(form.Encode())
		ct = "application/x-www-form-urlencoded"
	} else {
		body = strings.NewReader("")
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", gequbaoUA())
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.6")
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if referer == "" {
		referer = gequbaoBase + "/"
	}
	req.Header.Set("Referer", referer)
	resp, err := gequbaoClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	buf := make([]byte, 0, 64<<10)
	tmp := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if len(buf) > 4<<20 {
				return nil, resp.StatusCode, errors.New("页面过大，已放弃解析")
			}
		}
		if rerr != nil {
			break
		}
	}
	if resp.StatusCode != http.StatusOK {
		return buf, resp.StatusCode, fmt.Errorf("歌曲宝返回 HTTP %d", resp.StatusCode)
	}
	return buf, resp.StatusCode, nil
}

var gequbaoRowRe = regexp.MustCompile(`<a href="/music/(\d+)"[^>]*title="([^"]+)"`)

// searchGequbao 走搜索页 HTML。命中 429/403 时退化为 POST /api/s 拿跳转地址再取一次。
func (s *Searcher) searchGequbao(ctx context.Context, q string, limit int) ([]Result, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, errors.New("搜索词为空")
	}
	if limit <= 0 || limit > SearchFetchLimit {
		limit = SearchFetchLimit
	}
	pageURL := gequbaoBase + "/s/" + url.PathEscape(q)
	buf, code, err := s.gequbaoFetch(ctx, http.MethodGet, pageURL, "", nil)
	if err != nil && (code == http.StatusForbidden || code == http.StatusTooManyRequests) {
		// 少数情况下直连搜索页会被挑战：先换一次搜索入口，再跟着它给的地址取。
		if formBuf, _, ferr := s.gequbaoFetch(ctx, http.MethodPost, gequbaoBase+"/api/s", gequbaoBase+"/", url.Values{"keyword": {q}}); ferr == nil {
			var r struct {
				Code int `json:"code"`
				Data struct {
					U string `json:"u"`
				} `json:"data"`
			}
			if json.Unmarshal(formBuf, &r) == nil && r.Data.U != "" {
				u := r.Data.U
				if !strings.HasPrefix(u, "http") {
					u = gequbaoBase + u
				}
				buf, code, err = s.gequbaoFetch(ctx, http.MethodGet, u, pageURL, nil)
			}
		}
	}
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var out []Result
	for _, m := range gequbaoRowRe.FindAllStringSubmatch(string(buf), -1) {
		id := m[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		title, artist := splitGequbaoTitle(m[2])
		if title == "" {
			continue
		}
		out = append(out, Result{
			Key:        "gequbao:" + id,
			Source:     "gequbao",
			SourceName: "歌曲宝",
			Title:      title,
			Artist:     artist,
			Stream:     GequbaoStreamURL(id),
			Page:       gequbaoBase + "/music/" + id,
			Preview:    false,
			Format:     "mp3",
			Note:       "站内直链（约 128k，可整首下载）",
		})
		if len(out) >= limit {
			break
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("歌曲宝没有搜到「%s」", q)
	}
	return out, nil
}

// splitGequbaoTitle 拆「歌名 - 歌手」。歌名里也可能有「-」，按最后一个分隔。
func splitGequbaoTitle(s string) (title, artist string) {
	s = htmlUnescape(strings.TrimSpace(s))
	if i := strings.LastIndex(s, " - "); i > 0 {
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+3:])
	}
	return s, ""
}

var gequbaoAppDataRe = regexp.MustCompile(`window\.appData = JSON\.parse\('(.*?)'\);`)

// gequbaoPage 是详情页里我们要的字段（从 appData 解析）。
type gequbaoPage struct {
	ID       string
	PlayID   string
	Title    string
	Artist   string
	Cover    string
	Duration float64
	Lyrics   string // LRC 文本（可能为空）
}

func (s *Searcher) gequbaoDetail(ctx context.Context, id string) (*gequbaoPage, error) {
	rawURL := gequbaoBase + "/music/" + url.PathEscape(id)
	buf, _, err := s.gequbaoFetch(ctx, http.MethodGet, rawURL, gequbaoBase+"/", nil)
	if err != nil {
		return nil, err
	}
	return parseGequbaoPage(string(buf))
}

// parseGequbaoPage 解析详情页：appData + #content-lrc。搜索结果和歌词源共用。
func parseGequbaoPage(html string) (*gequbaoPage, error) {
	m := gequbaoAppDataRe.FindStringSubmatch(html)
	if m == nil {
		return nil, errors.New("详情页结构变了：没有找到 appData")
	}
	appData, err := decodeGequbaoJSString(m[1])
	if err != nil {
		return nil, fmt.Errorf("解析 appData 失败: %w", err)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(appData), &d); err != nil {
		return nil, fmt.Errorf("解析 appData JSON 失败: %w", err)
	}
	p := &gequbaoPage{}
	if v, ok := d["mp3_id"]; ok {
		p.ID = strings.TrimSpace(fmt.Sprint(v))
	}
	p.PlayID, _ = d["play_id"].(string)
	p.Title, _ = d["mp3_title"].(string)
	p.Artist, _ = d["mp3_author"].(string)
	p.Cover, _ = d["mp3_cover"].(string)
	if s, ok := d["mp3_duration"].(string); ok {
		p.Duration = parseClock(s)
	}
	if p.PlayID == "" {
		return nil, errors.New("详情页没有 play_id（可能需要验证码/登录）")
	}
	p.Lyrics = extractGequbaoLRC(html)
	return p, nil
}

// decodeGequbaoJSString 把 JS 单引号字符串还原成 JSON 文本。
// 页面里引号写成 \u0022、中文常常写成 \\uXXXX（JS eval 后才变成 \uXXXX）。
func decodeGequbaoJSString(raw string) (string, error) {
	s := strings.ReplaceAll(raw, `\u0022`, `"`)
	s = strings.ReplaceAll(s, `\\u`, `\u`)
	s = strings.ReplaceAll(s, `\\/`, `\/`)
	s = strings.ReplaceAll(s, `\'`, `'`)
	return s, nil
}

var gequbaoLRCRe = regexp.MustCompile(`(?s)<div class="content-lrc[^"]*" id="content-lrc">(.*?)</div>`)
var gequbaoTagRe = regexp.MustCompile(`<[^>]+>`)

func extractGequbaoLRC(htmlText string) string {
	m := gequbaoLRCRe.FindStringSubmatch(htmlText)
	if m == nil {
		return ""
	}
	body := strings.ReplaceAll(m[1], "<br />", "\n")
	body = strings.ReplaceAll(body, "<br/>", "\n")
	body = strings.ReplaceAll(body, "<br>", "\n")
	body = gequbaoTagRe.ReplaceAllString(body, "")
	body = strings.TrimSpace(htmlUnescape(body))
	if !strings.Contains(body, "[") {
		return "" // 没有时间轴就不当作同步歌词
	}
	return body
}

func htmlUnescape(s string) string {
	r := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'", "&nbsp;", " ")
	return r.Replace(s)
}

func parseClock(s string) float64 {
	parts := strings.Split(strings.TrimSpace(s), ":")
	switch len(parts) {
	case 2:
		m, _ := strconv.Atoi(parts[0])
		sec, _ := strconv.ParseFloat(parts[1], 64)
		return float64(m)*60 + sec
	case 3:
		h, _ := strconv.Atoi(parts[0])
		m, _ := strconv.Atoi(parts[1])
		sec, _ := strconv.ParseFloat(parts[2], 64)
		return float64(h*3600+m*60) + sec
	}
	return 0
}

// gequbaoURL 是进程内直链缓存：签名地址只活几十分钟，不进落盘缓存。
type gequbaoURL struct {
	url string
	at  time.Time
}

const gequbaoURLTTL = 20 * time.Minute

// ResolveGequbao 把歌曲 ID 换成可播放的 signed 直链。
func (s *Searcher) ResolveGequbao(ctx context.Context, id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("无效的歌曲宝歌曲 ID")
	}
	s.gequbaoMu.Lock()
	if u, ok := s.gequbaoURLs[id]; ok && time.Since(u.at) < gequbaoURLTTL {
		s.gequbaoMu.Unlock()
		return u.url, nil
	}
	s.gequbaoMu.Unlock()

	p, err := s.gequbaoDetail(ctx, id)
	if err != nil {
		return "", err
	}
	form := url.Values{"id": {p.PlayID}, "purpose": {"play"}}
	buf, _, err := s.gequbaoFetch(ctx, http.MethodPost, gequbaoBase+"/member/common-play-url",
		gequbaoBase+"/music/"+id, form)
	if err != nil {
		return "", err
	}
	var r struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(buf, &r); err != nil {
		return "", fmt.Errorf("解析播放地址失败: %w", err)
	}
	if r.Code != 1 || strings.TrimSpace(r.Data.URL) == "" {
		if r.Msg == "" {
			r.Msg = "站点没有返回播放地址（可能触发风控或需要验证码）"
		}
		return "", errors.New(r.Msg)
	}
	link := strings.ReplaceAll(strings.TrimSpace(r.Data.URL), `\/`, `/`)

	s.gequbaoMu.Lock()
	if s.gequbaoURLs == nil {
		s.gequbaoURLs = map[string]gequbaoURL{}
	}
	s.gequbaoURLs[id] = gequbaoURL{url: link, at: time.Now()}
	if len(s.gequbaoURLs) > 512 {
		for k, v := range s.gequbaoURLs {
			if time.Since(v.at) > gequbaoURLTTL {
				delete(s.gequbaoURLs, k)
			}
		}
	}
	s.gequbaoMu.Unlock()
	return link, nil
}
