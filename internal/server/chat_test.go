package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/peer"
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

func TestChatRemoteMergeDedupAndExpiry(t *testing.T) {
	c := NewChatPresence()
	now := time.Unix(3000, 0)
	c.now = func() time.Time { return now }

	if !c.ApplyRemote("node-a", "song-x", 2) {
		t.Fatalf("first remote state should change")
	}
	if c.Total("song-x") != 2 {
		t.Fatalf("total = %d, want 2", c.Total("song-x"))
	}
	// 同一台机器重复转告同一份状态不能翻倍
	if c.ApplyRemote("node-a", "song-x", 2) {
		t.Fatalf("same origin same count should not change")
	}
	if !c.ApplyRemote("node-b", "song-x", 1) {
		t.Fatalf("second origin should change")
	}
	if counts := c.Counts(); counts["song-x"] != 3 {
		t.Fatalf("merged counts = %#v, want 3", counts)
	}
	if c.ApplyRemote("node-b", "song-x", 0) != true {
		t.Fatalf("zero should clear remote state")
	}
	if c.Total("song-x") != 2 {
		t.Fatalf("after remote stop total = %d, want 2", c.Total("song-x"))
	}

	now = now.Add(remoteChatTTL + time.Second)
	if c.Total("song-x") != 0 {
		t.Fatalf("stale remote state should expire, total = %d", c.Total("song-x"))
	}
}

func TestChatPresenceBroadcastsAcrossPeers(t *testing.T) {
	token := "chat-token"
	cfgA := &config.Config{AuthToken: token, NodeID: "aaaa1111bbbb2222"}
	cfgB := &config.Config{AuthToken: token, NodeID: "cccc3333dddd4444"}
	sA := New(Options{Cfg: cfgA, Version: "test"})
	sB := New(Options{Cfg: cfgB, Version: "test"})
	tsA := httptest.NewServer(sA.Handler())
	defer tsA.Close()
	tsB := httptest.NewServer(sB.Handler())
	defer tsB.Close()

	poolA := peer.New("A", token)
	poolA.SetIdentity(cfgA.NodeID, true)
	poolA.SetPeers([]config.Peer{{Name: "B", URL: tsB.URL}})
	sA.o.Peers = poolA

	poolB := peer.New("B", token)
	poolB.SetIdentity(cfgB.NodeID, true)
	poolB.SetPeers([]config.Peer{{Name: "A", URL: tsA.URL}})
	sB.o.Peers = poolB

	postChat := func(t *testing.T, base, cid string) {
		t.Helper()
		body := strings.NewReader(`{"trackId":"song-1","cid":"` + cid + `","active":true}`)
		req, err := http.NewRequest(http.MethodPost, base+"/api/chat", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(peer.TokenHeader, token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/chat = %d", resp.StatusCode)
		}
	}
	count := func(t *testing.T, base string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+"/api/chat?track=song-1&cid=observer", nil)
		req.Header.Set(peer.TokenHeader, token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			Count int `json:"count"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Count
	}

	postChat(t, tsA.URL, "a-client")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && count(t, tsB.URL) < 1 {
		time.Sleep(20 * time.Millisecond)
	}
	if n := count(t, tsB.URL); n != 1 {
		t.Fatalf("B should see A's chat, got %d", n)
	}

	postChat(t, tsB.URL, "b-client")
	for time.Now().Before(deadline) && count(t, tsA.URL) < 2 {
		time.Sleep(20 * time.Millisecond)
	}
	if n := count(t, tsA.URL); n != 2 {
		t.Fatalf("A should see both chats, got %d", n)
	}
	if n := count(t, tsB.URL); n != 2 {
		t.Fatalf("B should see both chats, got %d", n)
	}
}

func TestChatRemoteSweepReportsExpiry(t *testing.T) {
	c := NewChatPresence()
	now := time.Unix(4000, 0)
	c.now = func() time.Time { return now }
	c.ApplyRemote("node-a", "song-y", 2)
	now = now.Add(remoteChatTTL + time.Second)
	states := c.SweepRemote()
	if len(states) != 1 || states[0].TrackID != "song-y" {
		t.Fatalf("sweep remote = %#v, want song-y", states)
	}
	if c.Total("song-y") != 0 {
		t.Fatalf("after sweep total = %d, want 0", c.Total("song-y"))
	}
}
