package media

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteMP3Tags(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "t.mp3")
	// 假音频：一段 0xFF 同步字开头就够了，写标签不需要真的能解码。
	body := append([]byte{0xFF, 0xFB, 0x90, 0x00}, bytes.Repeat([]byte{0x11}, 2048)...)
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}
	cover := []byte("\x89PNG\r\n\x1a\n" + string(bytes.Repeat([]byte{0}, 100)))
	if err := WriteMP3Tags(p, ID3Meta{
		Title: "花海", Artist: "周杰伦", Album: "魔杰座", Year: "2008",
		Cover: cover, CoverMIME: "image/png",
		Extra: map[string]string{"KUWO_RID": "474678847"},
	}); err != nil {
		t.Fatal(err)
	}
	tags := ReadTags(p, ".mp3")
	if tags.Title != "花海" || tags.Artist != "周杰伦" || tags.Album != "魔杰座" {
		t.Fatalf("标签没写进去: %+v", tags)
	}
	if len(tags.Cover) != len(cover) {
		t.Fatalf("封面长度不对: %d vs %d", len(tags.Cover), len(cover))
	}
	// 音频字节必须一个不少（除了被替换的旧标签）。
	data, _ := os.ReadFile(p)
	if !bytes.HasSuffix(data, body) {
		t.Fatal("音频数据被改动了")
	}
	// 再写一次：旧标签应被替换掉而不是叠加。
	if err := WriteMP3Tags(p, ID3Meta{Title: "花海2", Artist: "周杰伦"}); err != nil {
		t.Fatal(err)
	}
	if tags := ReadTags(p, ".mp3"); tags.Title != "花海2" {
		t.Fatalf("二次写入叠加了旧标签: %+v", tags)
	}
}
