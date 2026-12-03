package update

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"os"
	"path/filepath"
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
