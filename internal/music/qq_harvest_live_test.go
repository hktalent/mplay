package music

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/config"
)

func TestLiveQQHarvest(t *testing.T) {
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
		{"toplist", s.HarvestQQToplist},
		{"singers", s.HarvestQQSingers},
		{"category", s.HarvestQQCategory},
	} {
		c := &keywordCollector{seen: map[string]bool{}, max: 2000}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		start := time.Now()
		src := tc.fn(ctx, c)
		cancel()
		var sample []string
		for i, x := range c.list {
			if i >= 8 {
				break
			}
			sample = append(sample, x.Text)
		}
		t.Logf("%s: count=%d err=%q took=%s sample=%v", tc.name, src.Count, src.Error, time.Since(start).Round(time.Millisecond), sample)
	}
}
