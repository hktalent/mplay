// anticrawl.go 是公网侧的轻量防护层：限速、并发闸门、已知爬虫/扫描器拦截，
// 以及「必须先从首页拿到门禁 Cookie」的弱挑战。
//
// 它不是 WAF，也不替代反向代理；目标是把「随手写个脚本把整站/整库拖走」
// 的成本抬高，同时保证正常浏览器、桌面外壳、对端实例和 Subsonic 客户端不受影响。
package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/netguard"
)

const (
	gateCookie = "mplay_gate"
	gateTTL    = 12 * time.Hour
)

type rateSpec struct {
	name   string
	rate   float64 // 每秒补充的令牌
	burst  float64 // 桶容量
	perIP  int     // 单 IP 并发上限；0 表示不计
	global int     // 该类全局并发上限；0 表示不计
}

var (
	staticSpec = rateSpec{name: "static", rate: 20, burst: 120}
	apiSpec    = rateSpec{name: "api", rate: 4, burst: 80, perIP: 32, global: 192}
	// 曲库是「整库拖走」的主要目标：单独压到 2 次/秒、桶 40，
	// 仍够无限滚动连续翻页，但脚本想枚举上千首会明显变慢。
	librarySpec = rateSpec{name: "library", rate: 2, burst: 40, perIP: 24, global: 128}
	searchSpec  = rateSpec{name: "search", rate: 0.5, burst: 10, perIP: 4, global: 24}
	authSpec    = rateSpec{name: "auth", rate: 0.2, burst: 6, perIP: 3, global: 12}
	mediaSpec   = rateSpec{name: "media", rate: 10, burst: 120, perIP: 40, global: 256}
)

type tokenBucket struct {
	tokens float64
	last   time.Time
	seen   time.Time
}

type strikeState struct {
	bad   int
	until time.Time
	last  time.Time
}

type antiCrawler struct {
	mu       sync.Mutex
	buckets  map[string]*tokenBucket
	strikes  map[string]*strikeState
	inflight map[string]int
	global   int
	lastGC   time.Time
	secret   []byte
}

// newAntiCrawlerFor 让门禁 Cookie 的签名密钥在重启后保持稳定：
// 用令牌/节点 ID 派生，服务自动更新重启时已打开的页面不会突然全部 403。
func newAntiCrawlerFor(cfg *config.Config) *antiCrawler {
	c := newAntiCrawler()
	if cfg == nil {
		return c
	}
	seed := strings.TrimSpace(cfg.AuthToken) + "|" + strings.TrimSpace(cfg.NodeID)
	if strings.Trim(seed, "|") == "" {
		return c
	}
	sum := sha256.Sum256([]byte("mplay-gate-v1|" + seed))
	c.secret = sum[:]
	return c
}

func newAntiCrawler() *antiCrawler {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("mplay-%d", time.Now().UnixNano())))
		secret = sum[:]
	}
	return &antiCrawler{
		buckets:  make(map[string]*tokenBucket),
		strikes:  make(map[string]*strikeState),
		inflight: make(map[string]int),
		lastGC:   time.Now(),
		secret:   secret,
	}
}

// scannerPath 是自动化扫描器最常撞的路径：命中只记一笔并返回 404，不进入业务。
func scannerPath(p string) bool {
	lp := strings.ToLower(p)
	for _, s := range []string{
		"/.env", "/.git", "/.svn", "/wp-admin", "/wp-login", "/xmlrpc.php",
		"/phpmyadmin", "/pma/", "/actuator", "/server-status", "/cgi-bin/",
		"/vendor/", "/config.json", "/backup", "/db.sql", "/.aws/",
	} {
		if strings.HasPrefix(lp, s) || strings.Contains(lp, s+"/") {
			return true
		}
	}
	return false
}

// badQuery 拦截最典型的注入探测，避免把明显恶意的请求送进业务解析。
func badQuery(q string) bool {
	lq := strings.ToLower(q)
	for _, s := range []string{"union select", "information_schema", "<script", "../", "..%2f", "${jndi", "sleep(", "benchmark("} {
		if strings.Contains(lq, s) {
			return true
		}
	}
	return false
}

// botUA 只列「默认就是脚本/扫描器」的 UA；不按 "bot" 泛匹配，避免误伤正常客户端。
func botUA(ua string) bool {
	lu := strings.ToLower(strings.TrimSpace(ua))
	if lu == "" {
		return false
	}
	for _, s := range []string{
		"curl/", "wget/", "python-requests", "python-urllib", "aiohttp/", "httpx/",
		"scrapy/", "go-http-client", "java/", "libwww-perl", "httpclient/",
		"node-fetch", "axios/", "postmanruntime", "insomnia/", "guzzlehttp",
		"restsharp", "mechanize", "phantomjs", "headlesschrome", "puppeteer",
		"playwright", "selenium", "sqlmap", "nikto", "nmap", "masscan", "zgrab",
		"nuclei", "censys", "shodan",
	} {
		if strings.Contains(lu, s) {
			return true
		}
	}
	return false
}

func exemptFromBotUA(p string) bool {
	return p == "/api/health" || p == "/robots.txt" || p == "/sitemap.xml" || p == "/api/search/shared" ||
		strings.HasPrefix(p, "/rest/") || strings.HasPrefix(p, "/dlna/") ||
		strings.HasPrefix(p, "/api/peer/")
}

func authEntryPath(p string) bool {
	return p == "/api/auth/login" || p == "/api/auth/register"
}

func protectedByGate(p string) bool {
	if p == "/api/health" || p == "/api/version" || p == "/robots.txt" || p == "/sitemap.xml" || authEntryPath(p) {
		return false
	}
	if strings.HasPrefix(p, "/api/peer/") || strings.HasPrefix(p, "/rest/") || strings.HasPrefix(p, "/dlna/") ||
		p == "/api/search/shared" {
		return false
	}
	return strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/media/") || strings.HasPrefix(p, "/cover/")
}

func specFor(p string) rateSpec {
	switch {
	case p == "/api/library", strings.HasPrefix(p, "/api/library/"):
		return librarySpec
	case strings.HasPrefix(p, "/api/search"), strings.HasPrefix(p, "/api/lyrics/search"),
		strings.HasPrefix(p, "/api/lyrics/candidates"), p == "/api/stats/play":
		return searchSpec
	case p == "/api/auth/status":
		// 首屏只读状态，和登录/注册的暴力破解限流分开，避免正常刷新被 429。
		return apiSpec
	case strings.HasPrefix(p, "/api/auth/"):
		return authSpec
	case strings.HasPrefix(p, "/media/"), strings.HasPrefix(p, "/cover/"):
		return mediaSpec
	case strings.HasPrefix(p, "/api/"), strings.HasPrefix(p, "/rest/"), strings.HasPrefix(p, "/dlna/"):
		return apiSpec
	default:
		return staticSpec
	}
}

func (c *antiCrawler) take(ip string, spec rateSpec) (bool, int) {
	now := time.Now()
	key := ip + "\x00" + spec.name
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gcLocked(now)
	b := c.buckets[key]
	if b == nil {
		if len(c.buckets) >= 20000 {
			c.buckets = make(map[string]*tokenBucket)
		}
		b = &tokenBucket{tokens: spec.burst, last: now}
		c.buckets[key] = b
	}
	if d := now.Sub(b.last).Seconds(); d > 0 {
		b.tokens += d * spec.rate
		if b.tokens > spec.burst {
			b.tokens = spec.burst
		}
	}
	b.last, b.seen = now, now
	if b.tokens < 1 {
		wait := int((1 - b.tokens) / spec.rate)
		if wait < 1 {
			wait = 1
		}
		return false, wait
	}
	b.tokens--
	return true, 0
}

func (c *antiCrawler) acquire(ip string, spec rateSpec) (func(), bool) {
	if spec.perIP == 0 && spec.global == 0 {
		return func() {}, true
	}
	c.mu.Lock()
	if spec.global > 0 && c.global >= spec.global {
		c.mu.Unlock()
		return nil, false
	}
	if spec.perIP > 0 && c.inflight[ip] >= spec.perIP {
		c.mu.Unlock()
		return nil, false
	}
	c.global++
	c.inflight[ip]++
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.global--
		if c.inflight[ip] <= 1 {
			delete(c.inflight, ip)
		} else {
			c.inflight[ip]--
		}
		c.mu.Unlock()
	}, true
}

func (c *antiCrawler) strike(ip string, n int) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.strikes[ip]
	if s == nil {
		if len(c.strikes) >= 20000 {
			c.strikes = make(map[string]*strikeState)
		}
		s = &strikeState{}
		c.strikes[ip] = s
	}
	s.bad += n
	s.last = now
	if s.bad >= 12 {
		s.until = now.Add(15 * time.Minute)
		s.bad = 0
	}
}

func (c *antiCrawler) banned(ip string) (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.strikes[ip]
	if s == nil || s.until.IsZero() {
		return 0, false
	}
	now := time.Now()
	if now.After(s.until) {
		s.until = time.Time{}
		return 0, false
	}
	return s.until.Sub(now), true
}

func (c *antiCrawler) gcLocked(now time.Time) {
	// 只按时间做全表清理：绝不因为「表变大」就在每次请求里扫全表，
	// 否则攻击者用大量伪造来源就能把限流器本身变成 CPU 放大器。
	if now.Sub(c.lastGC) < 10*time.Minute {
		return
	}
	c.lastGC = now
	for k, b := range c.buckets {
		if now.Sub(b.seen) > time.Hour {
			delete(c.buckets, k)
		}
	}
	for k, s := range c.strikes {
		if now.After(s.until) && now.Sub(s.last) > time.Hour {
			delete(c.strikes, k)
		}
	}
	// 硬上限：极端情况下宁可清空计数，也不让风控表本身变成内存漏洞。
	if len(c.buckets) > 20000 {
		c.buckets = make(map[string]*tokenBucket)
	}
	if len(c.strikes) > 20000 {
		c.strikes = make(map[string]*strikeState)
	}
}

func (c *antiCrawler) issueGate(w http.ResponseWriter, r *http.Request) {
	if c.gateOK(r) {
		return
	}
	exp := time.Now().Add(gateTTL).Unix()
	ua := r.UserAgent()
	mac := hmac.New(sha256.New, c.secret)
	fmt.Fprintf(mac, "%d\n%s", exp, ua)
	sig := hex.EncodeToString(mac.Sum(nil)[:16])
	http.SetCookie(w, &http.Cookie{
		Name:     gateCookie,
		Value:    strconv.FormatInt(exp, 10) + "." + sig,
		Path:     "/",
		MaxAge:   int(gateTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (c *antiCrawler) gateOK(r *http.Request) bool {
	ck, err := r.Cookie(gateCookie)
	if err != nil || ck.Value == "" {
		return false
	}
	parts := strings.SplitN(ck.Value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	mac := hmac.New(sha256.New, c.secret)
	fmt.Fprintf(mac, "%d\n%s", exp, r.UserAgent())
	want := mac.Sum(nil)[:16]
	got, err := hex.DecodeString(parts[1])
	if err != nil || subtle.ConstantTimeCompare(got, want) != 1 {
		return false
	}
	return true
}

func (c *antiCrawler) validToken(r *http.Request, token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	given := tokenFrom(r)
	return given != "" && subtle.ConstantTimeCompare([]byte(given), []byte(token)) == 1
}

func tooMany(w http.ResponseWriter, secs int) {
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error": "请求过于频繁，请稍后再试", "retryAfter": secs,
	})
}

// antiCrawl 挂在 identify 之后、auth 之前：既能识别已登录用户，又能在业务前挡掉异常流量。
func (s *Server) antiCrawl(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 本机直连不设限：桌面外壳、本机调试、localhost 播放都走这条。
		if netguard.IsLocalRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		ip := netguard.ClientIP(r)
		if ip == "" {
			ip = r.RemoteAddr
		}
		if wait, bad := s.guard.banned(ip); bad {
			tooMany(w, int(wait.Seconds()))
			return
		}
		if scannerPath(r.URL.Path) || badQuery(r.URL.RawQuery) {
			s.guard.strike(ip, 4)
			http.NotFound(w, r)
			return
		}
		if !exemptFromBotUA(r.URL.Path) && botUA(r.UserAgent()) {
			s.guard.strike(ip, 3)
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
			return
		}
		spec := specFor(r.URL.Path)
		if ok, retry := s.guard.take(ip, spec); !ok {
			tooMany(w, retry)
			return
		}
		release, ok := s.guard.acquire(ip, spec)
		if !ok {
			tooMany(w, 2)
			return
		}
		defer release()

		if protectedByGate(r.URL.Path) && !s.gateAccess(r) {
			s.guard.strike(ip, 1)
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "请从首页进入（浏览器门禁校验失败）", "guard": true,
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// gateAccess：本地、有效令牌、已登录会话、或首页签发的门禁 Cookie，满足其一即可。
func (s *Server) gateAccess(r *http.Request) bool {
	if netguard.IsLocalRequest(r) {
		return true
	}
	if s.guard.gateOK(r) {
		return true
	}
	if s.userFrom(r) != nil {
		return true
	}
	return s.guard.validToken(r, s.o.Cfg.AuthToken)
}
