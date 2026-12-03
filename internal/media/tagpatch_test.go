package media

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func ptr(s string) *string { return &s }

func writeID3Fixture(t *testing.T, path string, frames map[string][]byte, audio []byte) {
	t.Helper()
	var body bytes.Buffer
	for id, payload := range frames {
		body.WriteString(id)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(payload)))
		body.Write(sz[:])
		body.Write([]byte{0, 0})
		body.Write(payload)
	}
	head := []byte{'I', 'D', '3', 0x03, 0x00, 0x00,
		byte(body.Len() >> 21 & 0x7F), byte(body.Len() >> 14 & 0x7F),
		byte(body.Len() >> 7 & 0x7F), byte(body.Len() & 0x7F)}
	all := append(head, body.Bytes()...)
	all = append(all, audio...)
	if err := os.WriteFile(path, all, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestApplyTagPatchMP3PreservesOtherFrames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.mp3")
	audio := []byte{0xFF, 0xFB, 0x90, 0x00, 'A', 'U', 'D', 'I', 'O'}
	lyric := append([]byte{0x01, 'e', 'n', 'g'}, utf16Payload("第一行歌词")...)
	writeID3Fixture(t, path, map[string][]byte{
		"TIT2": id3TextPayload("旧标题"),
		"TPE1": id3TextPayload("旧歌手"),
		"USLT": lyric, // 内嵌歌词：改标题时必须保留
	}, audio)

	if err := ApplyTagPatch(path, ".mp3", TagPatch{Title: ptr("新标题")}); err != nil {
		t.Fatalf("写标签失败: %v", err)
	}
	tags := ReadTags(path, ".mp3")
	if tags.Title != "新标题" {
		t.Fatalf("标题没写进去: %+v", tags)
	}
	if tags.Artist != "旧歌手" {
		t.Fatalf("没点名的歌手被改了: %+v", tags)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, audio) {
		t.Fatal("音频帧被破坏了")
	}
	if !bytes.Contains(raw, []byte("USLT")) {
		t.Fatal("内嵌歌词帧丢了")
	}
}

func TestApplyTagPatchMP3ClearField(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.mp3")
	writeID3Fixture(t, path, map[string][]byte{
		"TIT2": id3TextPayload("有标题"),
		"TALB": id3TextPayload("有专辑"),
	}, []byte{0xFF, 0xFB, 0x00})
	if err := ApplyTagPatch(path, ".mp3", TagPatch{Title: ptr("")}); err != nil {
		t.Fatal(err)
	}
	tags := ReadTags(path, ".mp3")
	if tags.Title != "" {
		t.Fatalf("标题应该被清空: %+v", tags)
	}
	if tags.Album != "有专辑" {
		t.Fatalf("专辑不该受影响: %+v", tags)
	}
}

func TestApplyTagPatchUnsupported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.m4a")
	os.WriteFile(path, []byte("anything"), 0o644)
	if err := ApplyTagPatch(path, ".m4a", TagPatch{Title: ptr("x")}); err == nil {
		t.Fatal("m4a 应该明确报不支持，而不是悄悄写坏")
	}
}

// ── FLAC ─────────────────────────────────────────

func flacFixture(t *testing.T, path string, entries []string, audio []byte) {
	t.Helper()
	var out bytes.Buffer
	out.WriteString("fLaC")
	// STREAMINFO（34 字节，全 0 就够解析了）
	hdr := []byte{flacTypeStream, 0, 0, 34}
	out.Write(hdr)
	out.Write(make([]byte, 34))
	vc := vorbisComment{Vendor: "fixture", Entries: entries}
	data := vc.build()
	hdr = []byte{0x80 | flacTypeVorbisTag, byte(len(data) >> 16), byte(len(data) >> 8), byte(len(data))}
	out.Write(hdr)
	out.Write(data)
	out.Write(audio)
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateFLACTags(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.flac")
	audio := []byte("AUDIO-FRAMES-HERE")
	flacFixture(t, path, []string{"TITLE=旧标题", "ARTIST=旧歌手", "LYRICS=保留歌词"}, audio)

	if err := UpdateFLACTags(path, map[string]string{"TITLE": "新标题", "DATE": "2026"}); err != nil {
		t.Fatalf("写 FLAC 失败: %v", err)
	}
	got, err := ReadFLACTags(path)
	if err != nil {
		t.Fatal(err)
	}
	if got["TITLE"] != "新标题" {
		t.Fatalf("标题没改: %v", got)
	}
	if got["ARTIST"] != "旧歌手" {
		t.Fatalf("没点名的歌手被改了: %v", got)
	}
	if got["LYRICS"] != "保留歌词" {
		t.Fatalf("歌词注释丢了: %v", got)
	}
	if got["DATE"] != "2026" {
		t.Fatalf("新键没写进去: %v", got)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(raw, audio) {
		t.Fatal("音频帧没被完整保留到文件尾")
	}

	// 删除字段
	if err := UpdateFLACTags(path, map[string]string{"ARTIST": ""}); err != nil {
		t.Fatal(err)
	}
	got, _ = ReadFLACTags(path)
	if _, ok := got["ARTIST"]; ok {
		t.Fatal("空值应该删除该键")
	}

	// 标签块之后还得是合法 FLAC（能被我们自己的读取器读回来）
	if err := ApplyTagPatch(path, ".flac", TagPatch{Album: ptr("专辑X")}); err != nil {
		t.Fatal(err)
	}
	got, _ = ReadFLACTags(path)
	if got["ALBUM"] != "专辑X" {
		t.Fatalf("ALBUM 没写进去: %v", got)
	}
}

func TestFLACWithoutCommentBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.flac")
	var out bytes.Buffer
	out.WriteString("fLaC")
	out.Write([]byte{0x80 | flacTypeStream, 0, 0, 34})
	out.Write(make([]byte, 34))
	out.Write([]byte("AUDIO"))
	os.WriteFile(path, out.Bytes(), 0o644)

	if err := UpdateFLACTags(path, map[string]string{"TITLE": "补一个"}); err != nil {
		t.Fatalf("没有注释块时应该能插进去: %v", err)
	}
	got, _ := ReadFLACTags(path)
	if got["TITLE"] != "补一个" {
		t.Fatalf("插入失败: %v", got)
	}
}
