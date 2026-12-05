package music

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/config"
)

func TestLiveHarvestAll(t *testing.T) {
	if os.Getenv("MPLAY_LIVE_HARVEST") == "" {
		t.Skip("set MPLAY_LIVE_HARVEST=1 to hit live sites")
	}
	if testing.Short() {
		t.Skip("short")
	}
	s := New(&config.Config{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cands, srcs := s.HarvestKeywords(ctx, 2000)
	t.Logf("total=%d", len(cands))
	for _, src := range srcs {
		t.Logf("%s count=%d err=%q", src.ID, src.Count, src.Error)
	}
}

func TestLiveKuwoHarvest(t *testing.T) {
	if os.Getenv("MPLAY_LIVE_HARVEST") == "" {
		t.Skip("set MPLAY_LIVE_HARVEST=1 to hit live sites")
	}
	if testing.Short() {
		t.Skip("short")
	}
	s := New(&config.Config{})
	for _, tc := range []struct {
		name string
		fn   func(context.Context, *keywordCollector) HarvestSource
	}{
		{"rank", s.HarvestKuwoRanks},
		{"singers", s.HarvestKuwoSingers},
		{"playlists", s.HarvestKuwoPlaylists},
	} {
		c := &keywordCollector{seen: map[string]bool{}, max: 2000}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		src := tc.fn(ctx, c)
		cancel()
		t.Logf("%s: count=%d err=%q sample=%v", tc.name, src.Count, src.Error, func() []string {
			var out []string
			for i, x := range c.list {
				if i >= 5 {
					break
				}
				out = append(out, x.Text)
			}
			return out
		}())
	}
}
