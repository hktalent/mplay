package server

import (
	"path/filepath"
	"testing"
)

func TestInsightsDownloadsRankAndPersist(t *testing.T) {
	dir := t.TempDir()
	s := newInsightStore(dir)
	s.recordDownload("晴天", "周杰伦", "netease:1")
	s.recordDownload("晴天 (Live)", "周杰伦", "kugou:2")
	s.recordDownload("稻香", "周杰伦", "kuwo:3")

	top := s.Downloads(10)
	if len(top) != 2 {
		t.Fatalf("want 2 merged rows, got %d: %+v", len(top), top)
	}
	if top[0].Title != "晴天" || top[0].Count != 2 {
		t.Fatalf("want 晴天 x2 first, got %+v", top[0])
	}

	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
	s.flush()

	again := newInsightStore(dir)
	top2 := again.Downloads(10)
	if len(top2) != 2 || top2[0].Count != 2 {
		t.Fatalf("downloads not restored: %+v", top2)
	}
	if _, err := filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
}
