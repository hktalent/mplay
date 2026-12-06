package server

import (
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/music"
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
	workers, wait, timeout := harvestParams("idle")
	if workers != 1 {
		t.Fatalf("白天空闲必须单线程，got %d", workers)
	}
	if wait <= harvestKeywordWait {
		t.Fatalf("白天空闲词间隔应更长，got %v", wait)
	}
	if timeout > harvestJobTimeout {
		t.Fatalf("白天空闲超时不应超过夜间，got %v", timeout)
	}

	workers, wait, timeout = harvestParams("schedule")
	if workers != harvestWorkers || wait != harvestKeywordWait || timeout != harvestJobTimeout {
		t.Fatalf("夜间批次参数被改坏: %d %v %v", workers, wait, timeout)
	}
	if workers != 3 {
		t.Fatalf("夜间应保持 3 路并发，got %d", workers)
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

func TestHarvestQueuePersistsProgress(t *testing.T) {
	dir := t.TempDir()
	q := newHarvestQueue(dir)
	cands := []music.HarvestCandidate{{Text: "周杰伦", Source: "kuwo-hot"}, {Text: "林俊杰", Source: "gequbao"}, {Text: "周杰伦"}}
	added, requeued := q.enqueue(cands, time.Now())
	if added != 2 || requeued != 0 {
		t.Fatalf("入队去重失败: added=%d requeued=%d", added, requeued)
	}
	if p, _, total, _ := q.counts(); p != 2 || total != 2 {
		t.Fatalf("队列数量不对: pending=%d total=%d", p, total)
	}

	// 两个 worker 同时领取，不能拿到同一个词。
	it1, ok1 := q.claim()
	it2, ok2 := q.claim()
	if !ok1 || !ok2 || it1.Text == it2.Text {
		t.Fatalf("并发领取重复: %q %q", it1.Text, it2.Text)
	}
	q.markDone(it1.Text, 3, "")
	if p, _, _, _ := q.counts(); p != 1 {
		t.Fatalf("完成一个后应剩 1 个待跑，got %d", p)
	}

	// 模拟重启：新实例从文件恢复，已完成的不会重跑，未完成的仍在。
	q2 := newHarvestQueue(dir)
	p, done, total, _ := q2.counts()
	if p != 1 || done != 1 || total != 2 {
		t.Fatalf("重启恢复进度不对: pending=%d done=%d total=%d", p, done, total)
	}
	it, ok := q2.claim()
	if !ok || it.Text != it2.Text {
		t.Fatalf("应继续跑未完成的词，got %q", it.Text)
	}
}

func TestHarvestQueueRequeuesStaleDone(t *testing.T) {
	q := newHarvestQueue(t.TempDir())
	now := time.Now()
	q.enqueue([]music.HarvestCandidate{{Text: "旧词"}}, now)
	it, _ := q.claim()
	q.markDone(it.Text, 1, "")

	// 72 小时后再被采集到：重新排队刷新缓存，而不是永久跳过。
	added, requeued := q.enqueue([]music.HarvestCandidate{{Text: "旧词"}}, now.Add(73*time.Hour))
	if added != 0 || requeued != 1 {
		t.Fatalf("过期词应重新入队: added=%d requeued=%d", added, requeued)
	}
	if p, _, _, _ := q.counts(); p != 1 {
		t.Fatalf("重新入队后应待跑 1 个，got %d", p)
	}
}

func TestHarvestQueueEnqueueOnePersists(t *testing.T) {
	dir := t.TempDir()
	q := newHarvestQueue(dir)
	q.enqueueOne("晴天", "kuwo-rank", time.Now())
	q.enqueueOne("晴天", "kuwo-rank", time.Now()) // 去重
	q.enqueueOne("夜曲", "qq-singers", time.Now())
	if p, d, tot, _ := q.counts(); p != 2 || d != 0 || tot != 2 {
		t.Fatalf("入队计数错误 pending=%d done=%d total=%d", p, d, tot)
	}
	q2 := newHarvestQueue(dir)
	if p, d, tot, _ := q2.counts(); p != 2 || d != 0 || tot != 2 {
		t.Fatalf("重启后应能重放 journal：pending=%d done=%d total=%d", p, d, tot)
	}
	q2.markDone("晴天", 3, "")
	q3 := newHarvestQueue(dir)
	if p, d, tot, _ := q3.counts(); p != 1 || d != 1 || tot != 2 {
		t.Fatalf("完成标记未落盘：pending=%d done=%d total=%d", p, d, tot)
	}
}
