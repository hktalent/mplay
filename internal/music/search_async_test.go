package music

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/config"
)

// 同一个查询、同一个音源被并发调用时只该真正打一次外网。
func TestRunSourceSingleFlight(t *testing.T) {
	s := New(config.Default())
	var calls int32
	job := sourceJob{id: "fake", name: "假音源", fn: func(ctx context.Context, q string, limit int) ([]Result, error) {
		atomic.AddInt32(&calls, 1)
		time.Sleep(60 * time.Millisecond)
		return []Result{{Title: "晴天", Artist: "周杰伦", Source: "fake"}}, nil
	}}

	done := make(chan int, 5)
	for i := 0; i < 5; i++ {
		go func() {
			res, err := s.runSource(context.Background(), job, "晴天", 10)
			if err != "" || len(res) != 1 {
				t.Errorf("结果异常: %v %q", res, err)
			}
			done <- len(res)
		}()
	}
	for i := 0; i < 5; i++ {
		<-done
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("单飞失效：外网请求 %d 次，期望 1 次", got)
	}

	// 命中单源缓存，再调不会增加请求数。
	if _, _ = s.runSource(context.Background(), job, "晴天", 10); atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("单源缓存未命中，请求数 %d", calls)
	}
}

func TestSortResultsRelevance(t *testing.T) {
	in := []Result{
		{Title: "不是晴天", Artist: "别人", Source: "kuwo"},
		{Title: "晴天", Artist: "周杰伦", Source: "netease", Preview: true},
		{Title: "晴天", Artist: "周杰伦", Source: "kuwo"},
		{Title: "晴天娃娃", Artist: "周杰伦", Source: "kuwo"},
	}
	sortResults("晴天", in)
	if in[0].Title != "晴天" || in[0].Preview {
		t.Fatalf("完整可播放的同名曲应排第一，实际 %+v", in[0])
	}
	if in[1].Title != "晴天" || !in[1].Preview {
		t.Fatalf("同名试听应排第二，实际 %+v", in[1])
	}
	if in[2].Title != "晴天娃娃" {
		t.Fatalf("前缀匹配应排在包含匹配之前，实际 %+v", in[2])
	}
}

func TestCacheStampIncludesNewSources(t *testing.T) {
	cfg := config.Default()
	base := CacheStamp(cfg)
	cfg.EnableNeteaseSong = false
	if CacheStamp(cfg) == base {
		t.Fatal("关闭网易云后指纹应变化")
	}
	cfg.EnableNeteaseSong = true
	cfg.EnableKugouSearch = false
	if CacheStamp(cfg) == base {
		t.Fatal("关闭酷狗后指纹应变化")
	}
}

func TestKugouHashAndNeteaseID(t *testing.T) {
	if _, ok := KugouHash("B3A52A7A958BF0AED0EBFBA2E9A818B7"); !ok {
		t.Fatal("大写 hash 应被接受")
	}
	for _, bad := range []string{"", "abc", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz", "b3a52a7a958bf0aed0ebfba2e9a818b7x"} {
		if _, ok := KugouHash(bad); ok {
			t.Fatalf("非法 hash 被接受: %q", bad)
		}
	}
	if _, ok := NeteaseID("5257138"); !ok {
		t.Fatal("纯数字 ID 应被接受")
	}
	for _, bad := range []string{"", "12a", "1/2", "-1"} {
		if _, ok := NeteaseID(bad); ok {
			t.Fatalf("非法 ID 被接受: %q", bad)
		}
	}
}

// 前台预算把源掐断时不能把「context canceled」当成源的失败写进缓存，
// 否则后台补全会读到假失败、45 秒内不再重试。
func TestCanceledSourceNotCached(t *testing.T) {
	s := New(config.Default())
	var calls int32
	job := sourceJob{id: "slow", name: "慢源", fn: func(ctx context.Context, q string, limit int) ([]Result, error) {
		atomic.AddInt32(&calls, 1)
		<-ctx.Done()
		return nil, ctx.Err()
	}}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	_, msg := s.runSource(ctx, job, "任意词", 5)
	cancel()
	if msg == "" {
		t.Fatal("超时应返回错误信息")
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 40*time.Millisecond)
	s.runSource(ctx2, job, "任意词", 5)
	cancel2()
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("被取消的源不该写缓存：第二次调用后 requests=%d，期望 2", got)
	}
}
