package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 照片相册 / 本地视频是本机私人内容：只给本机或同一局域网的直连，
// 经公网反代（m.51pwn.com、Cloudflare 隧道）进来的请求必须被挡在数据之前。
func TestPhotosDeniedBehindProxy(t *testing.T) {
	s := testServer(t, "")
	paths := []string{
		"/api/photos/config",
		"/api/photos/list",
		"/api/photos/file?p=a.jpg",
	}
	// 1. 公网直连
	for _, p := range paths {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		r.RemoteAddr = "203.0.113.9:5000"
		rec := httptest.NewRecorder()
		s.servePhotos(rec, r)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("公网读 %s 应 403，实际 %d", p, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "localNetworkOnly") {
			t.Fatalf("公网读 %s 应带 localNetworkOnly 标记，实际 %s", p, rec.Body.String())
		}
	}
	// 2. 反代场景：RemoteAddr 是回环，但带着代理头
	for _, p := range paths {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("CF-Connecting-IP", "203.0.113.9")
		rec := httptest.NewRecorder()
		s.servePhotos(rec, r)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("经 Cloudflare 隧道读 %s 应 403，实际 %d", p, rec.Code)
		}
	}
	// 3. 本地视频同样
	for _, p := range []string{"/api/viz/videos", "/api/viz/video?n=a.mp4"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		rec := httptest.NewRecorder()
		s.serveVizVideo(rec, r)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("经反代读 %s 应 403，实际 %d", p, rec.Code)
		}
	}
}

// 局域网设备的写操作（选照片目录）不必再要访问令牌，但公网一律拒绝。
func TestPhotosWriteGate(t *testing.T) {
	s := testServer(t, "")
	if rec := do(s, http.MethodPost, "/api/photos/config", map[string]string{"Content-Type": "application/json"}, "192.168.1.9:5000"); rec.Code != http.StatusOK {
		t.Fatalf("局域网写照片目录应放行，实际 %d", rec.Code)
	}
	if rec := do(s, http.MethodPost, "/api/photos/config", nil, "203.0.113.9:5000"); rec.Code != http.StatusForbidden {
		t.Fatalf("公网写照片目录应 403，实际 %d", rec.Code)
	}
	if rec := do(s, http.MethodPost, "/api/photos/config", map[string]string{"CF-Connecting-IP": "203.0.113.9"}, "127.0.0.1:5000"); rec.Code != http.StatusForbidden {
		t.Fatalf("反代写照片目录应 403，实际 %d", rec.Code)
	}
}
// servePhotos 按路径分发到三个照片 handler，模拟真实路由（测试里不启整套引擎）。
func (s *Server) servePhotos(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/photos/config"):
		s.handlePhotosConfig(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/photos/list"):
		s.handlePhotosList(w, r)
	default:
		s.handlePhotosFile(w, r)
	}
}

func (s *Server) serveVizVideo(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/viz/videos" {
		s.handleVizVideos(w, r)
		return
	}
	s.handleVizVideo(w, r)
}
