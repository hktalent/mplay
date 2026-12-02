package crawl

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreRotatesUnderLimit(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.limit = 800 // 测试用的小分片，真实值是 30MiB
	const n = 120
	for i := 0; i < n; i++ {
		r := Record{RID: fmt.Sprintf("%d", i), Title: fmt.Sprintf("歌 %d", i), Artist: "测试", Query: "q"}
		ok, err := s.Add(r)
		if err != nil || !ok {
			t.Fatalf("add %d: %v %v", i, ok, err)
		}
	}
	ok, err := s.Add(Record{RID: "0", Title: "重复"})
	if err != nil || ok {
		t.Fatalf("重复 rid 应当被拒绝: %v %v", ok, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	st := s.Status()
	if st.Total != n {
		t.Fatalf("总数 %d, 期望 %d", st.Total, n)
	}
	if len(st.Shards) < 3 {
		t.Fatalf("应当滚动出多个分片，实际 %d", len(st.Shards))
	}
	for _, sh := range st.Shards {
		info, err := os.Stat(filepath.Join(dir, sh.Name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > s.limit {
			t.Fatalf("%s 超过上限: %d > %d", sh.Name, info.Size(), s.limit)
		}
	}
}

func TestStoreReopenDedupes(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewStore(dir)
	s.limit = 4096
	for i := 0; i < 30; i++ {
		s.Add(Record{RID: fmt.Sprintf("r%d", i), Title: "t"})
	}
	s.Close()

	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if !s2.Has("r7") {
		t.Fatal("重开后应当记得已有 rid")
	}
	ok, _ := s2.Add(Record{RID: "r7", Title: "again"})
	if ok {
		t.Fatal("重开后不应重复写入")
	}
	if got := s2.Status().Total; got != 30 {
		t.Fatalf("重开总数 %d", got)
	}
}

func TestMaxShardIs30MiB(t *testing.T) {
	if MaxShardBytes != 30<<20 {
		t.Fatalf("分片上限应为 30MiB，实际 %d", MaxShardBytes)
	}
}
