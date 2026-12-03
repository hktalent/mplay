package update

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.4.4", "2.4.3", 1},
		{"v2.4.3", "2.4.3", 0},
		{"2.4.3", "2.4.4", -1},
		{"2.10.0", "2.9.9", 1},
		{"3.0", "3.0.0", 0},
		{"2.4.3-beta.1", "2.4.3", 0},
		{"2.4", "2.4.1", -1},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestPickAssetPrefersAppBundle(t *testing.T) {
	rel := &Release{Assets: []Asset{
		{Name: "mplay-desktop-3.0.0-linux-x64.tar.gz"},
		{Name: "mplay-desktop-3.0.0-macos-universal-cli.tar.gz"},
		{Name: "mplay-desktop-3.0.0-macos-universal.zip"},
	}}
	if a := PickAsset(rel, "darwin", "arm64"); a == nil || a.Name != "mplay-desktop-3.0.0-macos-universal.zip" {
		t.Fatalf("darwin 应优先 .app 的 zip，实际 %+v", a)
	}
}

func TestPickAsset(t *testing.T) {
	rel := &Release{Assets: []Asset{
		{Name: "mplay-desktop-2.4.4-macos-universal.zip"},
		{Name: "mplay-desktop-2.4.4-linux-x64.tar.gz"},
		{Name: "mplay-desktop-2.4.4-windows-x64.zip"},
		{Name: "mplay-2.4.4-linux-amd64.tar.gz"},
		{Name: "SHA256SUMS"},
	}}
	if a := PickAsset(rel, "darwin", "arm64"); a == nil || a.Name != "mplay-desktop-2.4.4-macos-universal.zip" {
		t.Fatalf("darwin asset = %+v", a)
	}
	if a := PickAsset(rel, "linux", "amd64"); a == nil || a.Name != "mplay-desktop-2.4.4-linux-x64.tar.gz" {
		t.Fatalf("linux asset = %+v", a)
	}
	if a := PickAsset(rel, "windows", "amd64"); a == nil || a.Name != "mplay-desktop-2.4.4-windows-x64.zip" {
		t.Fatalf("windows asset = %+v", a)
	}
}

func TestExtractBinaryZip(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "pkg.zip")
	f, _ := os.Create(archive)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("MPlay.app/Contents/MacOS/mplay")
	w.Write([]byte("#!/bin/sh\necho hi\n"))
	w2, _ := zw.Create("MPlay.app/Contents/MacOS/urlbox")
	w2.Write([]byte("urlbox"))
	zw.Close()
	f.Close()

	out := filepath.Join(dir, "bin", "mplay")
	if err := extractBinary(archive, out, "darwin"); err != nil {
		t.Fatalf("extract zip: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil || string(b) != "#!/bin/sh\necho hi\n" {
		t.Fatalf("content = %q err=%v", b, err)
	}
	st, _ := os.Stat(out)
	if st.Mode()&0o111 == 0 {
		t.Fatalf("mode = %v 应为可执行", st.Mode())
	}
}

func TestExtractBinaryTarGz(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "pkg.tar.gz")
	f, _ := os.Create(archive)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := []byte("binary")
	tw.WriteHeader(&tar.Header{Name: "mplay-desktop-2.4.4-linux-x64/bin/mplay", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	tw.Write(body)
	tw.Close()
	gz.Close()
	f.Close()

	out := filepath.Join(dir, "bin", "mplay")
	if err := extractBinary(archive, out, "linux"); err != nil {
		t.Fatalf("extract tar.gz: %v", err)
	}
	b, _ := os.ReadFile(out)
	if string(b) != "binary" {
		t.Fatalf("content = %q", b)
	}
}

func TestReleaseVersionUsesNotesOverTag(t *testing.T) {
	rel := &Release{Version: "3.0.0", Tag: "v3.0.0", Notes: "\ufeff## v2.3.6 · 刷新后保留歌曲来源路径\n\n- x"}
	if got := releaseVersion(rel); got != "2.3.6" {
		t.Fatalf("releaseVersion = %q, want 2.3.6（BOM 也要能识别）", got)
	}
	rel.Notes = "## v3.0.0 · 标题"
	if got := releaseVersion(rel); got != "3.0.0" {
		t.Fatalf("tag 与 notes 一致时 = %q, want 3.0.0", got)
	}
}

func TestProbeVersionRejectsOlderBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub 只适用于 Unix")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "mplay")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'mplay 2.3.6'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	v, err := probeVersion(bin)
	if err != nil {
		t.Fatalf("probeVersion: %v", err)
	}
	if CompareVersions(v, "3.0.1") >= 0 {
		t.Fatalf("probe 出 %q 不应 >= 3.0.1", v)
	}
}

func TestStatusDoesNotAdvertiseOlderLatest(t *testing.T) {
	rel := &Release{Version: "3.0.0", Tag: "v3.0.0", Notes: "## v2.3.6 · old", Assets: []Asset{{Name: "mplay-desktop-3.0.0-macos-universal.zip"}}}
	st := statusOf("3.0.2", rel)
	if st.Latest != "3.0.2" || st.HasUpdate {
		t.Fatalf("latest=%q hasUpdate=%v，不应显示比当前旧的版本", st.Latest, st.HasUpdate)
	}
	if !strings.Contains(st.Notes, "发布说明实际是 v2.3.6") {
		t.Fatalf("notes 应保留 tag 不一致提示: %q", st.Notes)
	}
}
