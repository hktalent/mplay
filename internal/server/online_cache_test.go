package server

import (
	"net/http"
	"testing"
)

func TestFullRangeTotal(t *testing.T) {
	ok := &http.Response{StatusCode: 200, ContentLength: 1000}
	if total, full := fullRangeTotal("", ok); !full || total != 1000 {
		t.Fatalf("200 整段应可缓存, got %d %v", total, full)
	}

	part := &http.Response{StatusCode: 206, Header: http.Header{}}
	part.Header.Set("Content-Range", "bytes 0-999/1000")
	if total, full := fullRangeTotal("bytes=0-", part); !full || total != 1000 {
		t.Fatalf("0- 整段 206 应可缓存, got %d %v", total, full)
	}

	part.Header.Set("Content-Range", "bytes 100-999/1000")
	if _, full := fullRangeTotal("bytes=100-", part); full {
		t.Fatal("非 0 起点不该缓存")
	}

	part2 := &http.Response{StatusCode: 206, Header: http.Header{}}
	part2.Header.Set("Content-Range", "bytes 0-99/1000")
	if _, full := fullRangeTotal("bytes=0-99", part2); full {
		t.Fatal("只取前 100 字节不该缓存")
	}
}

func TestValidCacheKey(t *testing.T) {
	for _, k := range []string{"kuwo-228908", "netease-123", "kugou-4b5f1359"} {
		if !validCacheKey(k) {
			t.Fatalf("%q 应合法", k)
		}
	}
	for _, k := range []string{"", "../etc/passwd", "a/b", "kuwo 1"} {
		if validCacheKey(k) {
			t.Fatalf("%q 应非法", k)
		}
	}
}
