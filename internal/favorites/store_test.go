package favorites

import "testing"

func TestStoreAddRemove(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	added, err := s.Add(Item{ID: "kuwo:123", Title: "花海", Artist: "周杰伦"})
	if err != nil || !added {
		t.Fatalf("首次收藏应返回 added: %v %v", added, err)
	}
	if again, err := s.Add(Item{ID: "kuwo:123"}); err != nil || again {
		t.Fatalf("重复收藏应更新而非新增: %v %v", again, err)
	}
	if !s.Has("kuwo:123") || s.Count() != 1 {
		t.Fatalf("状态异常: %d", s.Count())
	}
	if it := s.List()[0]; it.Title != "花海" || it.Artist != "周杰伦" {
		t.Fatalf("重复收藏丢了元信息: %+v", it)
	}
	if err := s.Remove("kuwo:123"); err != nil || s.Count() != 0 {
		t.Fatalf("移除失败: %v", err)
	}
	if err := s.Remove("kuwo:123"); err != ErrNotFound {
		t.Fatalf("重复移除应报 ErrNotFound，得到 %v", err)
	}
}

func TestStoreReload(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	_, _ = s.Add(Item{ID: "abc", Title: "hello"})
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Count() != 1 || !s2.Has("abc") {
		t.Fatalf("重启后没读到收藏: %d", s2.Count())
	}
}
