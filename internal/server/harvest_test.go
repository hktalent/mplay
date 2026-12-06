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

func TestHarvestParamsIdleIsSingleThread(t *testing.T) {
	limit, workers, wait, timeout := harvestParams("idle")
	if workers != 1 {
		t.Fatalf("白天空闲必须单线程，got %d", workers)
	}
	if limit > harvestRunLimit || limit <= 0 {
		t.Fatalf("白天空闲批量应小于夜间全速批次，got %d", limit)
	}
	if wait <= harvestKeywordWait {
		t.Fatalf("白天空闲词间隔应更长，got %v", wait)
	}
	if timeout > harvestJobTimeout {
		t.Fatalf("白天空闲超时不应超过夜间，got %v", timeout)
	}

	limit, workers, wait, timeout = harvestParams("schedule")
	if workers != harvestWorkers || limit != harvestRunLimit || wait != harvestKeywordWait || timeout != harvestJobTimeout {
		t.Fatalf("夜间批次参数被改坏: %d %d %v %v", limit, workers, wait, timeout)
	}
}

func TestIdleWindowOnlyDaytime(t *testing.T) {
	h := &harvestJob{}
	night := time.Date(2026, 12, 6, 3, 0, 0, 0, time.Local)
	h.tryIdle(night)
	if !h.idleSince.IsZero() {
		t.Fatalf("夜里不应累计空闲起点: %v", h.idleSince)
	}
	// 白天没有 srv（systemIdle 恒 false）时应清空空闲起点，不能排队。
	day := time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)
	h.idleSince = day.Add(-30 * time.Minute)
	h.tryIdle(day)
	if !h.idleSince.IsZero() {
		t.Fatalf("无服务端时不应继续累计: %v", h.idleSince)
	}
}

func TestTryIdleNeedsSustainedQuietThenQueuesOneBatch(t *testing.T) {
	h := &harvestJob{kick: make(chan struct{}, 1), idleProbe: func() bool { return true }}
	day := time.Date(2026, 12, 6, 12, 0, 0, 0, time.Local)

	h.tryIdle(day)
	if !h.idleSince.Equal(day) {
		t.Fatalf("空闲起点没记下: %v", h.idleSince)
	}
	h.tryIdle(day.Add(5 * time.Minute))
	if h.pending != "" {
		t.Fatalf("不到 10 分钟就排队了: %q", h.pending)
	}
	h.tryIdle(day.Add(11 * time.Minute))
	if h.pending != "idle" {
		t.Fatalf("连续空闲后应排一轮 idle，got %q", h.pending)
	}
	if !h.idleSince.IsZero() {
		t.Fatalf("排队后应清空空闲起点")
	}

	// 跑完一轮后 45 分钟内不再排下一轮。
	h.pending = ""
	h.lastIdle = day.Add(11 * time.Minute).Unix()
	h.idleSince = time.Time{}
	h.tryIdle(day.Add(16 * time.Minute))
	if h.pending != "" {
		t.Fatalf("45 分钟冷却没生效: %q", h.pending)
	}
}
