package peer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/media"
)

// fakePeer 模拟一台对端：/api/peer/snapshot 需要正确的令牌头。
func fakePeer(t *testing.T, token string, node string, items []media.Entry) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/peer/snapshot" {
			http.NotFound(w, r)
			return
		}
		if token != "" && r.Header.Get(TokenHeader) != token {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "需要访问令牌"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"node": node, "version": "1.7.0", "total": len(items), "items": items,
		})
	}))
}

func TestRefreshMergesAndPrefixes(t *testing.T) {
	home := fakePeer(t, "s3cret", "家中", []media.Entry{
		{ID: "aaa111", Title: "牡丹亭", Artist: "浮生生", Size: 100},
		{ID: "bbb222", Title: "只在家里", Artist: "某人", Size: 200},
	})
	defer home.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.URL}})
	p.Refresh(context.Background())

	nodes := p.Nodes()
	if len(nodes) != 1 || !nodes[0].Online || nodes[0].Count != 2 {
		t.Fatalf("对端状态不对: %+v", nodes)
	}
	// 对端自报的名字优先于配置里的名字
	if nodes[0].Name != "家中" {
		t.Fatalf("名字应为对端自报，实际 %q", nodes[0].Name)
	}

	entries := p.Entries()
	if len(entries) != 2 {
		t.Fatalf("应返回 2 条，实际 %d", len(entries))
	}
	if entries[0].ID != "p0-aaa111" || entries[0].Peer != "家中" {
		t.Fatalf("前缀/来源不对: %+v", entries[0])
	}
	if entries[0].PeerOnline == nil || !*entries[0].PeerOnline {
		t.Fatalf("在线标记应为 true")
	}

	node, orig, ok := p.Lookup("p0-aaa111")
	if !ok || orig != "aaa111" || node.Config.URL != home.URL {
		t.Fatalf("Lookup 解析错误: %v %q", ok, orig)
	}
	if _, _, ok := p.Lookup("p9-aaa111"); ok {
		t.Fatalf("越界下标不该被解析")
	}
	if _, _, ok := p.Lookup("aaa111"); ok {
		t.Fatalf("本地 ID 不该被当成远端 ID")
	}
}

func TestTokenMismatchMarksOffline(t *testing.T) {
	home := fakePeer(t, "other-token", "家中", nil)
	defer home.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.URL}})
	p.Refresh(context.Background())

	n := p.Nodes()[0]
	if n.Online || !strings.Contains(n.Error, "令牌") {
		t.Fatalf("令牌不一致应离线并说明原因，实际 %+v", n)
	}
	if len(p.Entries()) != 0 {
		t.Fatalf("离线对端不该产出条目")
	}
}

func TestRefreshKeepsLastSnapshotWhenPeerDrops(t *testing.T) {
	items := []media.Entry{{ID: "aaa111", Title: "留着", Size: 1}}
	home := fakePeer(t, "s3cret", "家中", items)
	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.URL}})
	p.Refresh(context.Background())
	if !p.Nodes()[0].Online {
		t.Fatalf("第一次拉取应在线")
	}

	home.Close()
	p.Refresh(context.Background())
	n := p.Nodes()[0]
	if n.Online {
		t.Fatalf("对端关掉后应离线")
	}
	if n.Count != 1 {
		t.Fatalf("离线时保留上一份快照，不应清空（实际 %d）", n.Count)
	}
	entries := p.Entries()
	if len(entries) != 1 || entries[0].PeerOnline == nil || *entries[0].PeerOnline {
		t.Fatalf("离线条目应带 PeerOnline=false：%+v", entries)
	}
}

func TestSetPeersKeepsSnapshotForSameURL(t *testing.T) {
	home := fakePeer(t, "s3cret", "家中", []media.Entry{{ID: "aaa111", Title: "x", Size: 1}})
	defer home.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.URL}})
	p.Refresh(context.Background())

	// 只改名字，不该把已经拉到的条目丢掉
	p.SetPeers([]config.Peer{{Name: "家里的 Mac", URL: home.URL}})
	if got := p.Nodes()[0].Count; got != 1 {
		t.Fatalf("改名后条目应保留，实际 %d", got)
	}
}

func TestConcurrentRefreshIsSafe(t *testing.T) {
	home := fakePeer(t, "s3cret", "家中", []media.Entry{{ID: "aaa111", Title: "x", Size: 1}})
	defer home.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.URL}})

	var wg sync.WaitGroup
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.Refresh(ctx)
			_ = p.Entries()
			_ = p.Nodes()
			_, _, _ = p.Lookup("p0-aaa111")
		}()
	}
	wg.Wait()
	if len(p.Entries()) != 1 {
		t.Fatalf("并发刷新后条目数不对: %d", len(p.Entries()))
	}
}

func TestURLKeepsTokenAndQuery(t *testing.T) {
	p := New("x", "tok")
	got := p.URL("https://home.example.com", "tok", "/media/abc")
	want := "https://home.example.com/media/abc?token=tok"
	if got != want {
		t.Fatalf("期望 %q，实际 %q", want, got)
	}
	got = p.URL("https://home.example.com", "", "/media/abc")
	if got != "https://home.example.com/media/abc" {
		t.Fatalf("无令牌时不该加参数: %q", got)
	}
	_ = time.Now
}
