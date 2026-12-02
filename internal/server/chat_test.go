package server

import (
	"testing"
	"time"
)

func TestChatPresenceCountsAndSwitch(t *testing.T) {
	c := NewChatPresence()
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }

	if st := c.Set("song-a", "u1", true); len(st) != 1 || st[0].TrackID != "song-a" || st[0].Count != 1 {
		t.Fatalf("first join = %#v", st)
	}
	if st := c.Set("song-a", "u2", true); len(st) != 1 || st[0].Count != 2 {
		t.Fatalf("second join = %#v", st)
	}
	st := c.Set("song-b", "u1", true) // 同一个客户端换歌，旧歌必须归零
	if len(st) != 2 {
		t.Fatalf("switch states = %#v, want old + new", st)
	}
	counts := c.Counts()
	if counts["song-a"] != 1 || counts["song-b"] != 1 {
		t.Fatalf("counts after switch = %#v", counts)
	}
	if n, self := c.Status("song-b", "u1"); n != 1 || !self {
		t.Fatalf("status = %d,%v", n, self)
	}
	c.Set("song-b", "u1", false)
	if n, _ := c.Status("song-b", "u1"); n != 0 {
		t.Fatalf("after stop count = %d", n)
	}
}

func TestChatPresenceTTLAndHeartbeat(t *testing.T) {
	c := NewChatPresence()
	now := time.Unix(2000, 0)
	c.now = func() time.Time { return now }
	c.Set("s", "u", true)
	now = now.Add(50 * time.Second)
	c.Set("s", "u", true) // 心跳续期
	now = now.Add(50 * time.Second)
	if st := c.Sweep(); len(st) != 0 {
		t.Fatalf("heartbeat should keep alive, swept %#v", st)
	}
	now = now.Add(20 * time.Second) // 距离最后一次心跳 70 秒
	st := c.Sweep()
	if len(st) != 1 || st[0].TrackID != "s" || st[0].Count != 0 {
		t.Fatalf("expired sweep = %#v", st)
	}
}

func TestChatPresenceStopAll(t *testing.T) {
	c := NewChatPresence()
	c.Set("a", "u", true)
	c.Set("b", "u", true) // 换歌后 u 只在 b
	if st := c.Set("", "u", false); len(st) != 1 || st[0].TrackID != "b" || st[0].Count != 0 {
		t.Fatalf("stop all = %#v", st)
	}
	if len(c.Counts()) != 0 {
		t.Fatalf("counts not empty: %#v", c.Counts())
	}
}
