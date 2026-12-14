package netguard

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// 这些用例锁住「本地私人文件（照片相册 / 本地视频）」的来源判定：
// 局域网里怎么看都行，经公网反代（m.51pwn.com / Cloudflare 隧道）一律拒绝。
func TestIsLANRequest(t *testing.T) {
	cases := []struct {
		name   string
		remote string
		hdr    map[string]string
		want   bool
	}{
		{"本机直连", "127.0.0.1:5000", nil, true},
		{"本机 IPv6 直连", "[::1]:5000", nil, true},
		{"局域网 192.168", "192.168.1.9:5000", nil, true},
		{"局域网 10.", "10.1.2.3:5000", nil, true},
		{"Tailscale 100.64", "100.64.0.7:5000", nil, true},
		{"公网直连", "203.0.113.9:5000", nil, false},
		{"公网直连但伪装回环", "127.0.0.1:5000", map[string]string{"X-Forwarded-For": "203.0.113.9"}, false},
		{"Cloudflare 隧道", "127.0.0.1:5000", map[string]string{"CF-Connecting-IP": "203.0.113.9"}, false},
		{"Cloudflare 隧道另一头", "10.0.0.5:5000", map[string]string{"CF-Connecting-IP": "203.0.113.9"}, false},
		{"nginx 反代", "127.0.0.1:5000", map[string]string{"X-Real-IP": "203.0.113.9"}, false},
		{"Forwarded 头", "127.0.0.1:5000", map[string]string{"Forwarded": "for=203.0.113.9"}, false},
		{"CF-Ray 但不带 IP", "127.0.0.1:5000", map[string]string{"CF-Connecting-IP": ""}, true},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/api/photos/list", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.hdr {
			r.Header.Set(k, v)
		}
		if got := IsLANRequest(r); got != c.want {
			t.Fatalf("%s：IsLANRequest=%v，期望 %v", c.name, got, c.want)
		}
	}
}

// 反代场景下 IsLocalRequest 也不能把公网请求当本机。
func TestIsLocalRequestRejectsProxy(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if IsLocalRequest(r) {
		t.Fatal("带 CF-Connecting-IP 的请求不应被当作本机直连")
	}
	if IsLANRequest(r) {
		t.Fatal("带 CF-Connecting-IP 的请求不应被当作局域网直连")
	}
}