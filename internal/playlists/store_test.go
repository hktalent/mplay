package playlists

import (
	"os"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestCreateAddDedup(t *testing.T) {
	s := newStore(t)
	p, err := s.Create("  通勤  ")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "通勤" {
		t.Fatalf("名字未去空格: %q", p.Name)
	}
	n, p, err := s.AddTracks(p.ID, []Track{
		{ID: "a", Title: "晴天", Artist: "周杰伦"},
		{ID: "a", Title: "晴天", Artist: "周杰伦"}, // 同 id 重复
		{ID: "b", Title: "晴天", Artist: "周杰伦"}, // 同歌同歌手，也应跳过
		{ID: "c", Title: "稻香", Artist: "周杰伦"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(p.Tracks) != 2 {
		t.Fatalf("去重失败: added=%d tracks=%d", n, len(p.Tracks))
	}
}

func TestPersistence(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Create("乐队")
	if _, _, err := s.AddTracks(p.ID, []Track{{ID: "x", Title: "温柔", Artist: "五月天"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "playlists.json")); err != nil {
		t.Fatalf("没有落盘: %v", err)
	}
	again, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	list := again.List()
	if len(list) != 1 || len(list[0].Tracks) != 1 || list[0].Tracks[0].Title != "温柔" {
		t.Fatalf("重新加载后数据不对: %+v", list)
	}
}

func TestRenameDeleteMoveRemove(t *testing.T) {
	s := newStore(t)
	p, _ := s.Create("A")
	_, p, _ = s.AddTracks(p.ID, []Track{
		{ID: "1", Title: "一"}, {ID: "2", Title: "二"}, {ID: "3", Title: "三"},
	})
	if _, err := s.Rename(p.ID, "B"); err != nil {
		t.Fatal(err)
	}
	p2, err := s.Move(p.ID, "3", -1)
	if err != nil {
		t.Fatal(err)
	}
	if p2.Tracks[1].ID != "3" {
		t.Fatalf("上移没生效: %+v", p2.Tracks)
	}
	if p2.Tracks[0].ID != "1" || p2.Tracks[2].ID != "2" {
		t.Fatalf("顺序错乱: %+v", p2.Tracks)
	}
	if _, err := s.RemoveTrack(p.ID, "1"); err != nil {
		t.Fatal(err)
	}
	if got := s.List()[0]; len(got.Tracks) != 2 {
		t.Fatalf("删除后剩 %d 条", len(got.Tracks))
	}
	if err := s.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if len(s.List()) != 0 {
		t.Fatal("删除列表失败")
	}
}

func TestUpsertByName(t *testing.T) {
	s := newStore(t)
	if _, err := s.UpsertByName("周杰伦", "music", []Track{{Title: "晴天"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertByName("周杰伦", "music", []Track{{Title: "稻香"}, {Title: "七里香"}}); err != nil {
		t.Fatal(err)
	}
	list := s.List()
	if len(list) != 1 {
		t.Fatalf("同名导入应覆盖，不该出现 %d 张", len(list))
	}
	if len(list[0].Tracks) != 2 {
		t.Fatalf("覆盖后条数不对: %d", len(list[0].Tracks))
	}
}

func TestBrokenFileDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "playlists.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatalf("坏文件不该让启动失败: %v", err)
	}
	if len(s.List()) != 0 {
		t.Fatal("坏文件应当当成空库")
	}
	if _, err := os.Stat(filepath.Join(dir, "playlists.json.broken")); err != nil {
		t.Fatalf("坏文件应当备份: %v", err)
	}
}
