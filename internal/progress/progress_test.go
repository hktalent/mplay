package progress

import (
	"fmt"
	"testing"
)

func TestSaveAndResume(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// 刚点开：0 秒心跳不该覆盖上次的 150 秒
	if _, err := s.Save("u1", "t1", 150, 300); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("u1", "t1", 0, 300); err != nil {
		t.Fatal(err)
	}
	rec, ok := s.Get("u1", "t1")
	if !ok || rec.Pos != 150 {
		t.Fatalf("普通心跳把进度清零了: %+v", rec)
	}
	// 拖动后退应该生效
	if _, err := s.Save("u1", "t1", 40, 300); err != nil {
		t.Fatal(err)
	}
	rec, _ = s.Get("u1", "t1")
	if rec.Pos != 40 {
		t.Fatalf("拖动后退没有生效: %+v", rec)
	}
	// 听完
	if _, err := s.Save("u1", "t1", 295, 300); err != nil {
		t.Fatal(err)
	}
	rec, _ = s.Get("u1", "t1")
	if !rec.Done {
		t.Fatalf("应该判定为听完: %+v", rec)
	}
	if n := len(s.Recent("u1", 10, true)); n != 0 {
		t.Fatalf("听完的歌不该出现在继续收听里，得到 %d", n)
	}
}

func TestUserIsolation(t *testing.T) {
	s, _ := New(t.TempDir())
	s.Save("a", "t1", 30, 100)
	if _, ok := s.Get("b", "t1"); ok {
		t.Fatal("不同账号不该共享进度")
	}
	s.Played("b", "t1")
	rec, _ := s.Get("b", "t1")
	if rec.Plays != 1 {
		t.Fatalf("播放次数应该是 1: %+v", rec)
	}
	if len(s.Recent("b", 0, false)) != 1 {
		t.Fatal("最近播放应该只有 1 条")
	}
}

func TestEvict(t *testing.T) {
	s, _ := New(t.TempDir())
	for i := 0; i < MaxPerUser+50; i++ {
		if _, err := s.Save("u", fmt.Sprintf("t%04d", i), 30, 100); err != nil {
			t.Fatal(err)
		}
		// 时间戳分辨率是秒，这里把绝大部分记录的 At 改老一点，确保淘汰有明确顺序
	}
	if n := s.Count("u"); n > MaxPerUser {
		t.Fatalf("应该裁剪到 %d 条，得到 %d", MaxPerUser, n)
	}
}

func TestReopen(t *testing.T) {
	dir := t.TempDir()
	s, _ := New(dir)
	s.Save("u", "t1", 66, 200)
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := s2.Get("u", "t1")
	if !ok || rec.Pos != 66 {
		t.Fatalf("重开后进度应该还在: %+v", rec)
	}
}
