package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/media"
)

// 这些测试锁住 v2.3.0 的门禁边界：
//  1. 读接口（曲库、封面、媒体流）默认开放，不因为没令牌/来自反代而 403；
//  2. 写方法仍然需要本机直连或正确令牌，并且必须同源，挡住 CSRF。
func testServer(t *testing.T, token string) *Server {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{Addr: "127.0.0.1:8737", AuthToken: token, MediaDirs: []string{filepath.Join(dir, "Music")}}
	return &Server{o: Options{Cfg: cfg, Version: "test"}}
}

func guarded() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
}

func do(s *Server, method, target string, hdr map[string]string, remote string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.auth(guarded()).ServeHTTP(rec, r)
	return rec
}

func TestReadsOpenWithoutToken(t *testing.T) {
	s := testServer(t, "")
	// 本机、反代、公网三种来源都允许读曲库/媒体/封面。
	for _, remote := range []string{"127.0.0.1:5000", "127.0.0.1:5000", "203.0.113.9:5000"} {
		hdr := map[string]string{}
		if remote == "127.0.0.1:5000" {
			hdr["X-Forwarded-For"] = "203.0.113.9"
		}
		for _, path := range []string{"/api/config", "/api/library", "/media/abc", "/cover/abc"} {
			rec := do(s, http.MethodGet, path, hdr, remote)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s 来源读 %s 应放行，实际 %d", remote, path, rec.Code)
			}
		}
	}
	// 远程写仍然要拒绝：没有令牌时不给公网改配置。
	if rec := do(s, http.MethodPost, "/api/config", nil, "203.0.113.9:5000"); rec.Code != http.StatusForbidden {
		t.Fatalf("公网无令牌写配置应 403，实际 %d", rec.Code)
	}
	// 健康检查保持开放，便于监控
	if rec := do(s, http.MethodGet, "/api/health", nil, "203.0.113.9:5000"); rec.Code != http.StatusOK {
		t.Fatalf("健康检查应保持开放，实际 %d", rec.Code)
	}
}

func TestReadsOpenEvenWithTokenConfigured(t *testing.T) {
	s := testServer(t, "s3cret")
	// 浏览曲库、播放媒体不再强制令牌。
	if rec := do(s, http.MethodGet, "/api/library", nil, "127.0.0.1:5000"); rec.Code != http.StatusOK {
		t.Fatalf("设了令牌后匿名读曲库也应放行，实际 %d", rec.Code)
	}
	if rec := do(s, http.MethodGet, "/media/abc?token=wrong", nil, "203.0.113.9:5000"); rec.Code != http.StatusOK {
		t.Fatalf("媒体读不应因为错误令牌被挡住，实际 %d", rec.Code)
	}
	// 远程写需要正确令牌。
	if rec := do(s, http.MethodPost, "/api/config", nil, "203.0.113.9:5000"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("远程无令牌写应 401，实际 %d", rec.Code)
	}
	if rec := do(s, http.MethodPost, "/api/config", map[string]string{"X-Mplay-Token": "s3cret"}, "203.0.113.9:5000"); rec.Code != http.StatusOK {
		t.Fatalf("远程带令牌写应放行，实际 %d", rec.Code)
	}
	// 本机写不强制令牌：桌面外壳直接保存配置的路径仍可用。
	if rec := do(s, http.MethodPost, "/api/config", nil, "127.0.0.1:5000"); rec.Code != http.StatusOK {
		t.Fatalf("本机写应放行，实际 %d", rec.Code)
	}
}

func TestWriteRequiresSameOrigin(t *testing.T) {
	s := testServer(t, "")
	hdr := map[string]string{"Origin": "https://evil.example"}
	if rec := do(s, http.MethodPost, "/api/config", hdr, "127.0.0.1:5000"); rec.Code != http.StatusForbidden {
		t.Fatalf("外站 Origin 的写请求应 403，实际 %d", rec.Code)
	}
	if rec := do(s, http.MethodGet, "/api/config", hdr, "127.0.0.1:5000"); rec.Code != http.StatusOK {
		t.Fatalf("读请求不该被 Origin 规则影响，实际 %d", rec.Code)
	}
}

func TestConfigRedactionForRemote(t *testing.T) {
	s := testServer(t, "")
	cfg := s.o.Cfg
	cfg.MediaDirs = []string{"/Users/someone/Music"}
	// 本机：暴露绝对路径
	r := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	if got := s.publicConfig(isLocal(r))["configPath"]; got != cfg.Path() {
		t.Fatalf("本机应看到配置路径，实际 %v", got)
	}
	// 远程：路径隐藏，目录只留名字
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	out := s.publicConfig(isLocal(r))
	if out["configPath"] != "" {
		t.Fatalf("远程不应看到配置路径，实际 %v", out["configPath"])
	}
	dirs, _ := out["mediaDirs"].([]string)
	if len(dirs) != 1 || dirs[0] != "Music" {
		t.Fatalf("远程只应看到目录名，实际 %v", out["mediaDirs"])
	}
}

func TestEntryRedaction(t *testing.T) {
	e := media.Entry{Path: "/Users/someone/Music/a.mp3", Dir: "/Users/someone/Music", Name: "a.mp3"}
	if out := redactEntry(e, false); out.Path != "" || out.Dir != "" || out.Name != "a.mp3" {
		t.Fatalf("远程条目应清掉路径但保留文件名: %+v", out)
	}
	if out := redactEntry(e, true); out.Path != e.Path {
		t.Fatalf("本机条目应保留完整路径: %+v", out)
	}
}

func TestAuthEntryBypassesAccessToken(t *testing.T) {
	s := testServer(t, "s3cret")
	// 远程登录/注册还没有会话，不能被「写操作必须带访问令牌」拦住；
	// 否则开启 authToken 的家庭部署无法从公网登录。
	for _, path := range []string{"/api/auth/login", "/api/auth/register"} {
		rec := do(s, http.MethodPost, path, map[string]string{
			"Origin": "http://example.com",
		}, "203.0.113.9:5000")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 应绕过访问令牌，实际 %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	// 其余远程写接口仍然必须带令牌。
	if rec := do(s, http.MethodPost, "/api/config", map[string]string{
		"Origin": "http://example.com",
	}, "203.0.113.9:5000"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("配置写仍应要求令牌，实际 %d", rec.Code)
	}
}
