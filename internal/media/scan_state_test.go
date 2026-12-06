package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanStateRoundTripAndDayReset(t *testing.T) {
	dir := t.TempDir()
	l := NewLibrary(dir, func() []string { return []string{"/music/a"} })
	today := scanDayKey(time.Now())
	st := &scanState{
		Day: today, WorkedSec: 600, Roots: []string{"/music/a"},
		Files:    []scanFile{{Path: "/music/a/x.mp3", Size: 1, Mtime: 2}},
		DirFiles: map[string][]string{"/music/a": {"/music/a/x.lrc"}},
		Index:    1, Entries: []*Entry{{ID: "abc", Path: "/music/a/x.mp3"}}, Reused: 3,
	}
	if err := l.saveScanState(st); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	got := l.loadScanState([]string{"/music/a"}, today)
	if got == nil || got.Index != 1 || got.WorkedSec != 600 || len(got.Entries) != 1 || got.Reused != 3 {
		t.Fatalf("断点恢复失败: %+v", got)
	}
	// 根目录变化就不能复用断点。
	if got := l.loadScanState([]string{"/music/b"}, today); got != nil {
		t.Fatalf("根目录变化应丢弃断点")
	}
	// 跨天：额度清零，但断点保留。
	tomorrow := scanDayKey(time.Now().Add(24 * time.Hour))
	got = l.loadScanState([]string{"/music/a"}, tomorrow)
	if got == nil || got.WorkedSec != 0 || got.Index != 1 || got.Day != tomorrow {
		t.Fatalf("跨天重置额度失败: %+v", got)
	}
}

func TestNextScanResumeDelayIsNextEarlyMorning(t *testing.T) {
	loc := time.Local
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, loc)
	d := nextScanResumeDelay(now)
	want := time.Date(2026, 12, 7, 3, 30, 0, 0, loc).Sub(now)
	if d != want {
		t.Fatalf("白天应等到次日 03:30，got=%s want=%s", d, want)
	}
	early := time.Date(2026, 12, 6, 2, 0, 0, 0, loc)
	if d := nextScanResumeDelay(early); d != 90*time.Minute {
		t.Fatalf("凌晨应等到当天 03:30，got=%s", d)
	}
}

func TestCompletedScanRemovesState(t *testing.T) {
	dir := t.TempDir()
	media := filepath.Join(dir, "a.mp3")
	if err := os.WriteFile(media, []byte("not-audio"), 0o644); err != nil {
		t.Skip("无法写测试文件")
	}
	libDir := filepath.Join(dir, "lib")
	_ = os.MkdirAll(libDir, 0o755)
	l := NewLibrary(libDir, func() []string { return []string{dir} })
	if err := l.Scan(nil); err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(libDir, scanStateFile)); !os.IsNotExist(err) {
		t.Fatalf("扫描完成后应删除断点文件")
	}
}

func TestScanStopsWhenDailyBudgetExhausted(t *testing.T) {
	dir := t.TempDir()
	libDir := filepath.Join(dir, "cache")
	_ = os.MkdirAll(libDir, 0o755)
	root := filepath.Join(dir, "music")
	_ = os.MkdirAll(root, 0o755)
	if err := os.WriteFile(filepath.Join(root, "a.mp3"), []byte("x"), 0o644); err != nil {
		t.Skip("无法写测试文件")
	}
	l := NewLibrary(libDir, func() []string { return []string{root} })
	today := scanDayKey(time.Now())
	if err := l.saveScanState(&scanState{
		Day: today, WorkedSec: int64(scanDailyBudget.Seconds()), Roots: []string{root},
		Files:    []scanFile{{Path: filepath.Join(root, "a.mp3"), Size: 1, Mtime: 1}},
		DirFiles: map[string][]string{},
	}); err != nil {
		t.Fatal(err)
	}
	err := l.Scan(nil)
	if !errors.Is(err, ErrScanPaused) {
		t.Fatalf("额度用完应立即暂停，got=%v", err)
	}
	if _, err := os.Stat(filepath.Join(libDir, scanStateFile)); err != nil {
		t.Fatalf("暂停后断点文件应保留: %v", err)
	}
}
