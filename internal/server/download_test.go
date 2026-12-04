package server

import (
	"os"
	"path/filepath"
	"testing"
)

// placeFile 必须「绝不覆盖」：同名文件已在时换 (2)，而不是把原来那份顶掉。
func TestPlaceFileNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tmp := write(".dl-a.mp3", "new")
	if got, err := placeFile(tmp, dir, "歌.mp3"); err != nil || filepath.Base(got) != "歌.mp3" {
		t.Fatalf("首次落盘 = %q, %v", got, err)
	}
	write("歌.mp3", "old")
	tmp2 := write(".dl-b.mp3", "second")
	got, err := placeFile(tmp2, dir, "歌.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "歌 (2).mp3" {
		t.Fatalf("同名应换成 (2)，实际 %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "歌.mp3")); string(b) != "old" {
		t.Fatalf("原文件被覆盖：%q", b)
	}
}

func TestNormName(t *testing.T) {
	same := [][2]string{
		{"Guns N' Roses", "guns n' roses"},
		{"周杰伦　", " 周杰伦"},
		{"花海（Live）", "花海(live)"},
	}
	for _, p := range same {
		if normName(p[0]) != normName(p[1]) {
			t.Errorf("应视为同一首：%q vs %q", p[0], p[1])
		}
	}
	if normName("A") == normName("B") {
		t.Error("不同名字被判成同一个")
	}
}

func TestSuggestNameChineseStyle(t *testing.T) {
	cases := []struct {
		title, artist, want string
	}{
		{"生活如霜", "烟嗓船长", "生活如霜(烟嗓船长).mp3"},
		{"生活如霜", "", "生活如霜.mp3"},
		{"", "烟嗓船长", "烟嗓船长.mp3"},
	}
	for _, c := range cases {
		if got := suggestName(c.title, c.artist, ".mp3"); got != c.want {
			t.Errorf("suggestName(%q,%q) = %q, want %q", c.title, c.artist, got, c.want)
		}
	}
}

func TestCheckPlayableDownload(t *testing.T) {
	dir := t.TempDir()
	html := filepath.Join(dir, "bad.mp3")
	if err := os.WriteFile(html, append([]byte("<html><body>403</body></html>"), make([]byte, 210<<10)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPlayableDownload(html, ".mp3", 200); err == nil {
		t.Fatal("HTML 错误页不应被判为可播放音频")
	}
	short := filepath.Join(dir, "short.mp3")
	if err := os.WriteFile(short, []byte("ID3"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPlayableDownload(short, ".mp3", 200); err == nil {
		t.Fatal("过小文件不应被判为可播放音频")
	}
}

func TestProxyStreamKey(t *testing.T) {
	cases := map[string]string{
		"/api/kuwo/stream/219226340?token=1": "kuwo:219226340",
		"https://x/api/netease/stream/456#a": "netease:456",
		"/api/kugou/stream/abcDEF":           "kugou:abcDEF",
		"/media/abc":                         "",
		"/api/kuwo/stream/":                  "",
	}
	for in, want := range cases {
		if got := proxyStreamKey(in); got != want {
			t.Errorf("proxyStreamKey(%q) = %q, want %q", in, got, want)
		}
	}
}
