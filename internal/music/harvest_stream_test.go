package music

import (
	"context"
	"testing"
)

func TestHarvestKeywordsFromResumesAtCursor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 预算已用完：不应发起任何请求
	var got []string
	n, sources, next := (&Searcher{}).HarvestKeywordsFrom(ctx, 0, 3, func(text, src string) {
		got = append(got, src)
	})
	if n != 0 || len(got) != 0 {
		t.Fatalf("已取消的采集不应产出词：n=%d got=%d", n, len(got))
	}
	if next != 3 {
		t.Fatalf("游标应停在 3，实际 %d", next)
	}
	var pending int
	for _, s := range sources {
		if s.Error == "本轮采集预算用完，下次继续" {
			pending++
		}
	}
	if pending != len((&Searcher{}).harvestSteps())-3 {
		t.Fatalf("剩余来源标记数不对：%d sources=%d", pending, len(sources))
	}
}

func TestHarvestKeywordsFromClampsStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, next := (&Searcher{}).HarvestKeywordsFrom(ctx, 0, 99, nil)
	if next != 0 {
		t.Fatalf("越界起点应回到 0，实际 %d", next)
	}
}
