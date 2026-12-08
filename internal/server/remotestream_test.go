package server

import "testing"

func TestRemoteStreamKnownSources(t *testing.T) {
	cases := []struct{ id, stream, name string }{
		{"kuwo:123456", "/api/kuwo/stream/123456", "酷我音乐"},
		{"netease:789", "/api/netease/stream/789", "网易云音乐"},
		{"kugou:" + "0123456789ABCDEF0123456789abcdef", "/api/kugou/stream/0123456789abcdef0123456789abcdef", "酷狗音乐"},
		{"gequbao:abc123", "/api/gequbao/stream/abc123", "歌曲宝"},
		{"itunes:42", "https://example.com/preview.m4a", ""},
		{"jamendo:x1", "https://cdn.jamendo.com/a.mp3", ""},
	}
	for _, c := range cases {
		stream, name, ok := remoteStream(c.id, c.stream)
		if !ok || stream != c.stream || name != c.name {
			t.Fatalf("%s => %q %q %v", c.id, stream, name, ok)
		}
	}
}

func TestRemoteStreamNoAddress(t *testing.T) {
	if _, _, ok := remoteStream("966dbd857b8b", ""); ok {
		t.Fatal("曲库 id 不该被当成在线歌")
	}
	if _, _, ok := remoteStream("netease:abc", ""); ok {
		t.Fatal("非数字网易云 id 不该拼路径")
	}
}
