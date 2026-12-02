package crawl

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

type fakeSearch struct {
	pages map[string]int
	calls int
}

func (f *fakeSearch) SearchKuwoPage(ctx context.Context, q string, page, rn int) ([]music.Result, int, error) {
	f.calls++
	if f.pages[q] <= page {
		return nil, 0, nil
	}
	if q == "boom" {
		return nil, 0, errors.New("网络错误")
	}
	out := make([]music.Result, 0, 5)
	for i := 0; i < 5; i++ {
		rid := fmt.Sprintf("%d%d%02d", len(q), page, i)
		out = append(out, music.Result{
			Key: "kuwo:" + rid, Source: "kuwo", Title: q + " 第" + fmt.Sprint(i) + "首",
			Artist: "测试", Stream: "/api/kuwo/stream/" + rid,
		})
	}
	return out, 100, nil
}

func TestCrawlerRunsAndStops(t *testing.T) {
	c, err := New(t.TempDir(), &fakeSearch{pages: map[string]int{"a": 2, "boom": 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Start(Options{Queries: []string{"a", "boom"}, Pages: 2, Max: 100, DelayMS: 10}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := c.Status()
		if !st.Running {
			if st.Saved == 0 {
				t.Fatalf("没抓到任何记录: %+v", st)
			}
			if st.Errors == 0 {
				t.Fatalf("应记录一次错误: %+v", st)
			}
			if st.Store.Total != st.Saved {
				t.Fatalf("落盘总数不一致: %d vs %d", st.Store.Total, st.Saved)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("爬虫没有在 3 秒内结束")
}

func TestCrawlerStop(t *testing.T) {
	c, _ := New(t.TempDir(), &fakeSearch{pages: map[string]int{"a": 50}})
	defer c.Close()
	if err := c.Start(Options{Queries: []string{"a"}, Pages: 20, Max: 100000, DelayMS: 200}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	c.Stop()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !c.Status().Running {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("Stop 之后仍在运行")
}

func TestParseQueryListViaOptions(t *testing.T) {
	o := normalize(Options{Queries: []string{" 周杰伦 ", "", "摇滚"}})
	if len(o.Queries) != 2 || o.Queries[0] != "周杰伦" {
		t.Fatalf("关键词清洗异常: %+v", o.Queries)
	}
}
