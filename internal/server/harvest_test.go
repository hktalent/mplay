package server

import (
	"testing"
	"time"
)

func TestTrendWindowIsFiveDays(t *testing.T) {
	s := newInsightStore(t.TempDir())
	now := time.Now()
	s.mu.Lock()
	s.trends["old"] = &trendEntry{Query: "old", Count: 9, LastAt: now.Add(-6 * 24 * time.Hour).Unix()}
	s.trends["fresh"] = &trendEntry{Query: "fresh", Count: 1, LastAt: now.Add(-4 * 24 * time.Hour).Unix()}
	s.mu.Unlock()

	got := s.Trends(10)
	if len(got) != 1 || got[0].Query != "fresh" {
		t.Fatalf("5d window failed: %+v", got)
	}
}

func TestRecordHarvestDedupPerDay(t *testing.T) {
	s := newInsightStore(t.TempDir())
	s.recordHarvest("周杰伦", "kuwo-hot")
	s.recordHarvest("周杰伦", "kuwo-hot")
	s.mu.Lock()
	got := s.trends["周杰伦"].Count
	s.mu.Unlock()
	if got != 2 {
		t.Fatalf("same-day harvest should add weight once, got %d", got)
	}
	s.recordQuery("周杰伦")
	items := s.Trends(5)
	if len(items) != 1 || items[0].Count != 3 {
		t.Fatalf("real search should add count: %+v", items)
	}
	if items[0].Source != "kuwo-hot" {
		t.Fatalf("source lost: %+v", items[0])
	}
}

func TestNextHarvestTime(t *testing.T) {
	loc := time.Local
	morning := time.Date(2026, 12, 4, 2, 0, 0, 0, loc)
	if got := nextHarvestTime(morning); got.Hour() != 3 || got.Minute() != 30 || got.Day() != 4 {
		t.Fatalf("before window: %v", got)
	}
	after := time.Date(2026, 12, 4, 4, 0, 0, 0, loc)
	if got := nextHarvestTime(after); got.Day() != 5 || got.Hour() != 3 || got.Minute() != 30 {
		t.Fatalf("after window: %v", got)
	}
}
