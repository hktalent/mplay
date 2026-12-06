package music

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSearchCachePersist(t *testing.T) {
	dir := t.TempDir()
	c := NewSearchCache(dir, "stamp1", 3)
	c.Put("  周杰伦   ", 5, []Result{{Title: "花海", Artist: "周杰伦", Source: "kuwo"}}, nil)
	if e, ok := c.Get("周杰伦"); !ok || len(e.Results) != 1 || e.Results[0].Title != "花海" {
		t.Fatalf("内存命中失败: %+v %v", e, ok)
	}
	c.Flush()
	c.Close()

	c2 := NewSearchCache(dir, "stamp1", 3)
	defer c2.Close()
	if e, ok := c2.Get(" 周杰伦 "); !ok || e.Results[0].Title != "花海" {
		t.Fatalf("重启后没命中: %+v %v", e, ok)
	}
	if filepath.Base(c2.Path()) != "search-cache.json" {
		t.Fatalf("路径异常: %s", c2.Path())
	}

	// 指纹变化必须整体作废（换了音源/解析逻辑后不能拿旧结果糊住）
	c3 := NewSearchCache(dir, "stamp2", 3)
	defer c3.Close()
	if _, ok := c3.Get("周杰伦"); ok {
		t.Fatal("指纹变化后旧缓存仍然生效")
	}
}

func TestTrimEntry(t *testing.T) {
	e := CacheEntry{Results: []Result{{Title: "a"}, {Title: "b"}, {Title: "c"}}}
	if got := TrimEntry(e, 2); len(got) != 2 || got[1].Title != "b" {
		t.Fatalf("trim 失败: %+v", got)
	}
	if got := TrimEntry(e, 0); len(got) != 3 {
		t.Fatalf("limit=0 应原样返回: %+v", got)
	}
}

func TestSearchCacheSkipsOversizeFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "search-cache.json")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxCacheBytes + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	c := NewSearchCache(dir, "stamp", 3)
	defer c.Close()
	if _, ok := c.Get("周杰伦"); ok {
		t.Fatal("超大缓存不应被加载")
	}
	if _, err := os.Stat(p + ".oversize"); err != nil {
		t.Fatalf("超大缓存应被另存为 .oversize: %v", err)
	}
}
