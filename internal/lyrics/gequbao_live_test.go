package lyrics

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestGequbaoLive(t *testing.T) {
	if os.Getenv("MPLAY_LIVE") != "1" {
		t.Skip("live test")
	}
	c := NewClient("", t.TempDir(), true)
	c.Gequbao = true
	start := time.Now()
	m := c.bestGequbao(context.Background(), []Variant{{Title: "晴天", Artist: "周杰伦"}}, "", 0)
	if m == nil {
		t.Fatal("no match")
	}
	t.Logf("gequbao %v title=%q artist=%q synced=%v cues=%d", time.Since(start), m.Record.TrackName, m.Record.ArtistName, m.Record.HasSynced(), len(ParseLRC(m.Record.SyncedLyrics).Cues))
}

func TestRaceLive(t *testing.T) {
	if os.Getenv("MPLAY_LIVE") != "1" {
		t.Skip("live test")
	}
	c := NewClient("", t.TempDir(), true)
	c.Gequbao = true
	start := time.Now()
	m, _ := c.bestRemoteConcurrent(context.Background(), []Variant{{Title: "晴天", Artist: "周杰伦"}}, "", 267)
	if m == nil {
		t.Fatal("no match")
	}
	t.Logf("race %v source=%q title=%q", time.Since(start), m.Record.Source, m.Record.TrackName)
}
