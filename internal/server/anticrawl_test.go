package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hktalent/mplay/internal/config"
)

func guardTestServer(token string) *Server {
	return &Server{
		o:     Options{Cfg: &config.Config{AuthToken: token}},
		guard: newAntiCrawler(),
	}
}

func guardOKHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
}

func TestAntiCrawlRequiresGateCookieForRemote(t *testing.T) {
	s := guardTestServer("")
	h := s.securityHeaders(s.antiCrawl(guardOKHandler()))

	// 1) 远程直接打 API：没有门禁 Cookie，必须 403。
	req := httptest.NewRequest(http.MethodGet, "/api/library?limit=20", nil)
	req.RemoteAddr = "203.0.113.9:4567"
	req.Header.Set("User-Agent", "Mozilla/5.0 test")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("远程裸请求应 403，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 2) 先访问首页拿门禁 Cookie，再带 Cookie 请求同一 API：应 200。
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.9:4567"
	req.Header.Set("User-Agent", "Mozilla/5.0 test")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("首页应签发门禁 Cookie")
	}
	req = httptest.NewRequest(http.MethodGet, "/api/library?limit=20", nil)
	req.RemoteAddr = "203.0.113.9:4567"
	req.Header.Set("User-Agent", "Mozilla/5.0 test")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("带门禁 Cookie 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAuthEntryBypassesGate(t *testing.T) {
	s := guardTestServer("s3cret")
	h := s.antiCrawl(guardOKHandler())

	// 登录/注册是建立会话的入口，不能因为还没拿到门禁 Cookie 就被挡在外面。
	for _, path := range []string{"/api/auth/login", "/api/auth/register"} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.RemoteAddr = "203.0.113.13:4567"
		req.Header.Set("User-Agent", "Mozilla/5.0")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 应绕过门禁，实际 %d: %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestAntiCrawlRejectsBotAndScanner(t *testing.T) {
	s := guardTestServer("")
	h := s.antiCrawl(guardOKHandler())

	req := httptest.NewRequest(http.MethodGet, "/api/library", nil)
	req.RemoteAddr = "203.0.113.10:4567"
	req.Header.Set("User-Agent", "python-requests/2.31")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("脚本 UA 应 403，实际 %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/wp-admin/setup.php", nil)
	req.RemoteAddr = "203.0.113.11:4567"
	req.Header.Set("User-Agent", "Mozilla/5.0")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("扫描路径应 404，实际 %d", rec.Code)
	}
}

func TestAntiCrawlTokenBypassesGate(t *testing.T) {
	s := guardTestServer("s3cret")
	h := s.antiCrawl(guardOKHandler())

	req := httptest.NewRequest(http.MethodGet, "/api/library", nil)
	req.RemoteAddr = "203.0.113.12:4567"
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("X-Mplay-Token", "s3cret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("有效令牌应绕过门禁，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGateCookieBindsUserAgent(t *testing.T) {
	c := newAntiCrawler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("User-Agent", "UA-A")
	c.issueGate(rec, req)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("应签发 1 个 Cookie，实际 %d", len(cookies))
	}
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.AddCookie(cookies[0])
	req2.Header.Set("User-Agent", "UA-B")
	if c.gateOK(req2) {
		t.Fatal("换 UA 后门禁 Cookie 应失效")
	}
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.AddCookie(cookies[0])
	req3.Header.Set("User-Agent", "UA-A")
	if !c.gateOK(req3) {
		t.Fatal("同 UA 门禁 Cookie 应有效")
	}
}
