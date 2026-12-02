package music

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/hktalent/mplay/internal/config"
)

// 真实联网自检：默认跳过，开发/回归时用 MPLAY_LIVE=1 go test ./internal/music -run Live 跑。
func TestKuwoLive(t *testing.T) {
	if os.Getenv("MPLAY_LIVE") == "" {
		t.Skip("设置 MPLAY_LIVE=1 才跑真实联网用例")
	}
	cfg := config.Default()
	cfg.EnableITunes, cfg.EnableArchive = false, false
	cfg.JamendoClientID = ""
	s := New(cfg)
	res, err := s.searchKuwo(context.Background(), "花海 周杰伦", 5)
	if err != nil {
		t.Fatalf("searchKuwo: %v", err)
	}
	if len(res) == 0 {
		t.Fatal("没有搜到结果")
	}
	var got Result
	for _, r := range res {
		if strings.Contains(r.Title, "花海") {
			got = r
			break
		}
	}
	if got.Key == "" {
		t.Fatalf("结果里没有花海: %+v", res)
	}
	rid := strings.TrimPrefix(got.Key, "kuwo:")
	u, err := s.ResolveKuwo(context.Background(), rid)
	if err != nil {
		t.Fatalf("ResolveKuwo(%s): %v", rid, err)
	}
	if !strings.HasPrefix(u, "https://") || !strings.Contains(u, ".mp3") {
		t.Fatalf("直链异常: %q", u)
	}
	t.Logf("%s / %s -> %s", got.Title, got.Artist, u)
}
