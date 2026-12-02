package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/media"
)

// 曲库列表分页：前端一页一页往后翻，必须保证
//  1. total 始终是整库条数（不是这一页的条数）；
//  2. offset 与 limit 拼起来能无重复、无遗漏地覆盖全部条目。
//
// 曲库上千条而前端只取前几百条时，新加的歌会「看不见」——这个测试锁住这条链路。
func TestLibraryOffsetPaging(t *testing.T) {
	dir := t.TempDir()
	music := filepath.Join(dir, "Music")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		p := filepath.Join(music, fmt.Sprintf("track%02d.mp3", i))
		if err := os.WriteFile(p, []byte("not-a-real-mp3"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lib := media.NewLibrary(filepath.Join(dir, "cache"), func() []string { return []string{music} })
	if err := lib.Scan(context.Background()); err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	s := &Server{o: Options{Cfg: &config.Config{MediaDirs: []string{music}}, Lib: lib, Version: "test"}}

	type page struct {
		Items []media.Entry `json:"items"`
		Total int           `json:"total"`
	}
	fetch := func(query string) page {
		rec := httptest.NewRecorder()
		s.handleLibrary(rec, httptest.NewRequest(http.MethodGet, "/api/library?"+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 返回 %d", query, rec.Code)
		}
		var p page
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatalf("解析 %s 失败: %v", query, err)
		}
		return p
	}

	seen := map[string]bool{}
	for offset := 0; offset < 8; offset += 3 {
		p := fetch(fmt.Sprintf("limit=3&offset=%d&sort=title", offset))
		if p.Total != 7 {
			t.Fatalf("offset=%d 时 total=%d，应为整库 7 条", offset, p.Total)
		}
		if len(p.Items) > 3 {
			t.Fatalf("offset=%d 返回 %d 条，超过 limit", offset, len(p.Items))
		}
		for _, e := range p.Items {
			if seen[e.ID] {
				t.Fatalf("条目 %s 在分页里重复出现", e.Path)
			}
			seen[e.ID] = true
		}
	}
	if len(seen) != 7 {
		t.Fatalf("分页累计只拿到 %d 条，应为 7 条", len(seen))
	}

	// 越过末尾不该报错，只是空页
	if p := fetch("limit=3&offset=99"); p.Total != 7 || len(p.Items) != 0 {
		t.Fatalf("offset 越界应返回空页，实际 items=%d total=%d", len(p.Items), p.Total)
	}
	// 负数 offset 按 0 处理
	if p := fetch("limit=3&offset=-5"); len(p.Items) != 3 {
		t.Fatalf("负 offset 应按 0 处理，实际 %d 条", len(p.Items))
	}
}
