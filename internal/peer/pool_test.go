package peer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/media"
)

// fakeNode 模拟一台对端：/api/peer/snapshot 需要正确的令牌头。
type fakeNode struct {
	token  string
	id     string
	name   string
	share  bool
	items  []media.Entry
	gossip []config.Peer
	srv    *httptest.Server
}

func newFakeNode(t *testing.T, token, id, name string, share bool, items []media.Entry, gossip ...config.Peer) *fakeNode {
	t.Helper()
	n := &fakeNode{token: token, id: id, name: name, share: share, items: items, gossip: gossip}
	n.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/media/") {
			if r.Header.Get("Range") == "" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(make([]byte, 2048))
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(make([]byte, 1024))
			return
		}
		if r.URL.Path != "/api/peer/snapshot" {
			http.NotFound(w, r)
			return
		}
		if n.token != "" && r.Header.Get(TokenHeader) != n.token {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "需要访问令牌"})
			return
		}
		out := n.items
		if !n.share {
			out = nil
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"node": n.name, "nodeId": n.id, "share": n.share, "version": "1.8.0",
			"total": len(out), "items": out, "peers": n.gossip,
		})
	}))
	return n
}

func keyOf(id string) string { return strings.ToLower(id)[:8] }

func TestRefreshMergesAndPrefixes(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaaaaaa11112222", "家中", true, []media.Entry{
		{ID: "aaa111", Title: "牡丹亭", Artist: "浮生生", Size: 100},
		{ID: "bbb222", Title: "只在家里", Artist: "某人", Size: 200},
	})
	defer home.srv.Close()

	p := New("公网", "s3cret")
	p.SetIdentity("ffffffff00001111", true)
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	p.Refresh(context.Background())

	nodes := p.Nodes()
	// 第一项是自己，第二项是配置里的对端
	if len(nodes) != 2 || !nodes[0].Self || !nodes[1].Online || nodes[1].Count != 2 {
		t.Fatalf("在线池状态不对: %+v", nodes)
	}
	if nodes[1].Name != "家中" {
		t.Fatalf("名字应为对端自报，实际 %q", nodes[1].Name)
	}

	entries := p.Entries()
	if len(entries) != 2 {
		t.Fatalf("应返回 2 条，实际 %d", len(entries))
	}
	wantID := "p" + keyOf("aaaaaaaa11112222") + "-aaa111"
	if entries[0].ID != wantID || entries[0].Peer != "家中" {
		t.Fatalf("前缀/来源不对: got %q want %q", entries[0].ID, wantID)
	}
	if entries[0].PeerOnline == nil || !*entries[0].PeerOnline {
		t.Fatalf("在线标记应为 true")
	}

	node, orig, ok := p.Lookup(wantID)
	if !ok || orig != "aaa111" || node.Config.URL != home.srv.URL {
		t.Fatalf("Lookup 解析错误: %v %q", ok, orig)
	}
	if _, _, ok := p.Lookup("pdeadbeef-aaa111"); ok {
		t.Fatalf("不存在的 key 不该被解析")
	}
	if _, _, ok := p.Lookup("aaa111"); ok {
		t.Fatalf("本地 ID 不该被当成远端 ID")
	}
}

func TestTokenMismatchMarksOffline(t *testing.T) {
	home := newFakeNode(t, "other-token", "aaaa000011112222", "家中", true, nil)
	defer home.srv.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	p.Refresh(context.Background())

	n := p.Nodes()[1]
	if n.Online || !strings.Contains(n.Error, "令牌") {
		t.Fatalf("令牌不一致应离线并说明原因，实际 %+v", n)
	}
	if len(p.Entries()) != 0 {
		t.Fatalf("离线对端不该产出条目")
	}
	if got := p.Online(); got != 1 {
		t.Fatalf("离线时在线数应只有自己，实际 %d", got)
	}
}

func TestRefreshKeepsLastSnapshotWhenPeerDrops(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaa000011112222", "家中", true, []media.Entry{{ID: "aaa111", Title: "留着", Size: 1}})
	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	p.Refresh(context.Background())
	if !p.Nodes()[1].Online {
		t.Fatalf("第一次拉取应在线")
	}

	home.srv.Close()
	p.Refresh(context.Background())
	n := p.Nodes()[1]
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

func TestShareOffHidesSongs(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaa000011112222", "家中", false, []media.Entry{{ID: "aaa111", Title: "别放我", Size: 1}})
	defer home.srv.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	p.Refresh(context.Background())

	if got := len(p.Entries()); got != 0 {
		t.Fatalf("对端关了共享，不该出现条目，实际 %d", got)
	}
	n := p.Nodes()[1]
	if !n.Online || n.Shared {
		t.Fatalf("对端仍在线但标为不共享，实际 %+v", n)
	}
	if p.Online() != 2 || p.Sharing() != 1 {
		t.Fatalf("在线 2 台、共享 1 台，实际 online=%d sharing=%d", p.Online(), p.Sharing())
	}
}

func TestGossipDiscoversThirdNode(t *testing.T) {
	// C 谁都没配置；B 配置了 C；A 只配置了 B。
	c := newFakeNode(t, "s3cret", "cccc000011112222", "公司", true, []media.Entry{{ID: "ccc111", Title: "C 的歌", Size: 3}})
	defer c.srv.Close()
	b := newFakeNode(t, "s3cret", "bbbb000011112222", "家中", true,
		[]media.Entry{{ID: "bbb111", Title: "B 的歌", Size: 2}},
		config.Peer{Name: "公司", URL: c.srv.URL})
	defer b.srv.Close()

	a := New("公网", "s3cret")
	a.SetIdentity("aaaa000011112222", true)
	a.SetPeers([]config.Peer{{Name: "家中", URL: b.srv.URL}})
	a.Refresh(context.Background())
	// 第一轮拿到了 B 转告的 C，第二轮才拉到 C 的曲库
	a.Refresh(context.Background())

	ids := map[string]bool{}
	for _, e := range a.Entries() {
		ids[e.Title] = true
	}
	if !ids["B 的歌"] || !ids["C 的歌"] {
		t.Fatalf("应同时看到 B 与 C 的歌，实际 %v", ids)
	}
	if got := a.Online(); got != 3 {
		t.Fatalf("在线台数应为 3（自己 + B + C），实际 %d", got)
	}

	var discovered int
	for _, n := range a.Nodes() {
		if n.Discovered {
			discovered++
			if n.URL != c.srv.URL {
				t.Fatalf("转告来的地址不对: %q", n.URL)
			}
		}
	}
	if discovered != 1 {
		t.Fatalf("应恰好有一台是转告来的，实际 %d", discovered)
	}

	// 转告来的条目也能解析回那台机器
	node, orig, ok := a.Lookup("p" + keyOf("cccc000011112222") + "-ccc111")
	if !ok || orig != "ccc111" || node.Config.URL != c.srv.URL {
		t.Fatalf("转告节点的条目无法回源: ok=%v orig=%q", ok, orig)
	}
}

func TestGossipSkipsSelfAndLocalhost(t *testing.T) {
	// B 转告：一个含 A 自己 ID 的地址、一个回环地址
	b := newFakeNode(t, "s3cret", "bbbb000011112222", "家中", true, nil,
		config.Peer{Name: "我", URL: "http://203.0.113.10:8737/aaaa000011112222"},
		config.Peer{Name: "偷偷探内网", URL: "http://169.254.169.254/latest/meta-data"},
	)
	defer b.srv.Close()

	a := New("公网", "s3cret")
	a.SetIdentity("aaaa000011112222", true)
	a.SetPeers([]config.Peer{{Name: "家中", URL: b.srv.URL}})
	a.Refresh(context.Background())

	for _, n := range a.Nodes() {
		if strings.Contains(n.URL, "169.254.169.254") {
			t.Fatalf("链路本地地址不该被接纳: %+v", n)
		}
		if strings.Contains(n.URL, "203.0.113.10") {
			t.Fatalf("含自己 ID 的地址不该被当成对端: %+v", n)
		}
	}
}

func TestStableKeyAcrossRefreshes(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaa000011112222", "家中", true, []media.Entry{{ID: "aaa111", Title: "x", Size: 1}})
	defer home.srv.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	p.Refresh(context.Background())
	first := p.Entries()[0].ID

	// 再刷新多轮，还插进来一个转告节点（顺序/数量都变了）
	c := newFakeNode(t, "s3cret", "cccc000011112222", "公司", true, nil)
	defer c.srv.Close()
	home.gossip = []config.Peer{{Name: "公司", URL: c.srv.URL}}
	p.Refresh(context.Background())
	p.Refresh(context.Background())

	if got := p.Entries()[0].ID; got != first {
		t.Fatalf("同一个对端的条目 ID 应保持稳定：%q → %q", first, got)
	}
}

func TestSetPeersKeepsSnapshotForSameURL(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaa000011112222", "家中", true, []media.Entry{{ID: "aaa111", Title: "x", Size: 1}})
	defer home.srv.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	p.Refresh(context.Background())

	p.SetPeers([]config.Peer{{Name: "家里的 Mac", URL: home.srv.URL}})
	if got := p.Nodes()[1].Count; got != 1 {
		t.Fatalf("改名后条目应保留，实际 %d", got)
	}
}

func TestConcurrentRefreshIsSafe(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaa000011112222", "家中", true, []media.Entry{{ID: "aaa111", Title: "x", Size: 1}})
	defer home.srv.Close()

	p := New("公网", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})

	var wg sync.WaitGroup
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.Refresh(ctx)
			_ = p.Entries()
			_ = p.Nodes()
			_ = p.Online()
			_, _, _ = p.Lookup("paaaa0000-aaa111")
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
}

func TestProbeChecksSnapshotAndStream(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaa000011112222", "家中", true,
		[]media.Entry{{ID: "aaa111", Title: "能放", Size: 2048}})
	defer home.srv.Close()

	p := New("户外", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})

	res := p.Probe(context.Background())
	if len(res) != 1 {
		t.Fatalf("应检查 1 台对端，实际 %d", len(res))
	}
	r := res[0]
	if !r.SnapshotOK || !r.Online || r.Items != 1 {
		t.Fatalf("快照这一段应通过: %+v", r)
	}
	if !r.MediaOK || r.MediaCode != http.StatusPartialContent || r.MediaBytes != 1024 || r.MediaType != "audio/mpeg" {
		t.Fatalf("取流这一段应通过并被识别: %+v", r)
	}
}

func TestProbeReportsWrongToken(t *testing.T) {
	home := newFakeNode(t, "other", "aaaa000011112222", "家中", true, nil)
	defer home.srv.Close()

	p := New("户外", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	r := p.Probe(context.Background())[0]
	if r.SnapshotOK || r.Online || !strings.Contains(r.Error, "令牌") {
		t.Fatalf("令牌不一致应在快照这一步报出来: %+v", r)
	}
}

func TestProbeReportsShareOff(t *testing.T) {
	home := newFakeNode(t, "s3cret", "aaaa000011112222", "家中", false,
		[]media.Entry{{ID: "aaa111", Title: "藏起来", Size: 1}})
	defer home.srv.Close()

	p := New("户外", "s3cret")
	p.SetPeers([]config.Peer{{Name: "家中", URL: home.srv.URL}})
	r := p.Probe(context.Background())[0]
	if !r.SnapshotOK || r.Items != 0 || !strings.Contains(r.MediaError, "共享") {
		t.Fatalf("关共享应说明是没歌可取: %+v", r)
	}
}
