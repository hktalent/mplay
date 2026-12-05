package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRobotsAllowsHomeAndBlocksPrivatePaths(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleRobots(rec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	body := rec.Body.String()
	for _, want := range []string{"Allow: /", "Disallow: /api/", "Disallow: /media/", "Sitemap: https://m.51pwn.com/sitemap.xml"} {
		if !strings.Contains(body, want) {
			t.Fatalf("robots missing %q:\n%s", want, body)
		}
	}
}

func TestSitemapOnlyPublicEntry(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleSitemap(rec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "<loc>https://m.51pwn.com/</loc>") {
		t.Fatalf("sitemap missing home: %s", body)
	}
	if strings.Contains(body, "/api/") || strings.Contains(body, "/media/") {
		t.Fatalf("sitemap must not expose private paths: %s", body)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/xml") {
		t.Fatalf("content-type = %q", got)
	}
}

func TestRobotHeadersPublicAndPrivate(t *testing.T) {
	s := &Server{}
	base := s.securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	cases := []struct {
		path    string
		private bool
	}{
		{"/", false},
		{"/index.html", false},
		{"/robots.txt", false},
		{"/sitemap.xml", false},
		{"/api/health", true},
		{"/media/abc", true},
		{"/cover/abc", true},
		{"/lyric-window.html", true},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		base.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		got := rec.Header().Get("X-Robots-Tag")
		if c.private && !strings.Contains(got, "noindex") {
			t.Errorf("%s should be noindex, got %q", c.path, got)
		}
		if !c.private && strings.Contains(got, "noindex") {
			t.Errorf("%s should be indexable, got %q", c.path, got)
		}
	}
}
