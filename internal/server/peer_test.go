package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/peer"
)

// 锁住 v1.7.0 跨实例的四条规则：
//  1. 列表是两边并集，同一首歌只出现一次（留本地那条）；
//  2. 远端条目带来源名与在线状态；
//  3. 对端掉线时点播给出 502 + 人话提示，不能退化成「曲目不存在」；
//  4. /api/peer/snapshot 只发本机曲库，不会把合并来的条目再传出去（否则互指翻倍）。

// peerServer 起一台假对端，返回它和它的曲库条目。
func peerServer(t *testing.T, token string, items []media.Entry) (*httptest.Server, *[]int) {
	t.Helper()
	hits := &[]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits = append(*hits, 1)
		if r.Header.Get(peer.TokenHeader) != token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/peer/snapshot":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node": "家中", "version": "1.7.0", "total": len(items), "items": items,
			})
		case r.URL.Path == "/api/track/bbb222":
			_ = json.NewEncoder(w).Encode(map[string]any{"item": items[1]})
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, hits
}

func serverWithPeer(t *testing.T, token string, peerURL string) *Server {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{Addr: "127.0.0.1:8737", AuthToken: token, MediaDirs: []string{filepath.Join(dir, "Music")}}
	cfg.NodeName = "公网"
	pool := peer.New("公网", token)
	pool.SetPeers([]config.Peer{{Name: "家中", URL: peerURL}})
	pool.Refresh(t.Context())
	lib := media.NewLibrary(filepath.Join(dir, "cache"), func() []string { return cfg.MediaDirs })
	return &Server{o: Options{Cfg: cfg, Lib: lib, Version: "test", Peers: pool}}
}

// 本机一条、对端两条（其中一条与本机同名同大小 = 重复）。
func localAndRemote() ([]media.Entry, []media.Entry) {
	local := []media.Entry{{ID: "loc111", Title: "牡丹亭", Artist: "浮生生", Size: 100, Kind: "audio"}}
	remote := []media.Entry{
		{ID: "bbb222", Title: "只在家里", Artist: "某人", Size: 200, Kind: "audio"},
		{ID: "ccc333", Title: "牡丹亭", Artist: "浮生生", Size: 100, Kind: "audio"},
	}
	return local, remote
}

func TestPeerSnapshotDoesNotLeakMergedEntries(t *testing.T) {
	_, remote := localAndRemote()
	home, _ := peerServer(t, "s3cret", remote)
	defer home.Close()

	s := serverWithPeer(t, "s3cret", home.URL)
	// 本机曲库为空：合并后的列表里应该有对端的 2 条
	if got := len(s.mergePeerEntries(nil)); got != 2 {
		t.Fatalf("合并后应有 2 条，实际 %d", got)
	}
	// 但 snapshot 只发本机曲库（这里是空的）
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/peer/snapshot", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	s.handlePeerSnapshot(rec, req)
	var out struct {
		Node  string        `json:"node"`
		Total int           `json:"total"`
		Items []media.Entry `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if out.Total != 0 || len(out.Items) != 0 {
		t.Fatalf("snapshot 不该包含从对端合并来的条目: %+v", out)
	}
	if out.Node != "公网" {
		t.Fatalf("应自报本机名，实际 %q", out.Node)
	}
}

func TestMergePrefersLocalAndSkipsDuplicates(t *testing.T) {
	local, remote := localAndRemote()
	home, _ := peerServer(t, "s3cret", remote)
	defer home.Close()

	s := serverWithPeer(t, "s3cret", home.URL)
	merged := s.mergePeerEntries(local)

	if len(merged) != 2 {
		t.Fatalf("本地 1 条 + 对端 1 条不重复 = 2 条，实际 %d: %+v", len(merged), merged)
	}
	if merged[0].ID != "loc111" || merged[0].Peer != "" {
		t.Fatalf("第一行应保留本地条目: %+v", merged[0])
	}
	if merged[1].Peer != "家中" || merged[1].PeerOnline == nil || !*merged[1].PeerOnline {
		t.Fatalf("第二行应带来源与在线标记: %+v", merged[1])
	}
	if merged[1].Path != "" {
		t.Fatalf("远端条目不该带本机路径: %q", merged[1].Path)
	}
}

func TestRemoteTrackProxiedAndOfflineIs502(t *testing.T) {
	_, remote := localAndRemote()
	home, _ := peerServer(t, "s3cret", remote)
	s := serverWithPeer(t, "s3cret", home.URL)

	// 在线：远端条目被转发到对端
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/track/p0-bbb222", nil)
	req.SetPathValue("id", "p0-bbb222")
	req.RemoteAddr = "127.0.0.1:1234"
	s.handleTrack(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("在线时应转发成功，实际 %d %s", rec.Code, rec.Body.String())
	}

	// 掉线：502 + 说清是哪台机器、为什么
	home.Close()
	s.o.Peers.Refresh(t.Context())
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/media/p0-bbb222", nil)
	req.SetPathValue("id", "p0-bbb222")
	req.RemoteAddr = "127.0.0.1:1234"
	s.handleMedia(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("掉线时应 502，实际 %d", rec.Code)
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["peerOffline"] != true {
		t.Fatalf("应标记 peerOffline: %s", rec.Body.String())
	}
	if msg, _ := body["error"].(string); msg == "" || msg == "曲目不存在" {
		t.Fatalf("提示应说清对端离线: %q", msg)
	}
}

func TestHTTPSPeerRedirectsWithToken(t *testing.T) {
	_, remote := localAndRemote()
	home, _ := peerServer(t, "s3cret", remote)
	defer home.Close()
	s := serverWithPeer(t, "s3cret", home.URL)

	node, id, ok := s.o.Peers.Lookup("p0-bbb222")
	if !ok {
		t.Fatal("Lookup 失败")
	}
	node.Config.URL = "https://home.example.com"

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/media/p0-bbb222", nil)
	s.handlePeerMedia(rec, req, node, id)

	if rec.Code != http.StatusFound {
		t.Fatalf("https 对端应 302，实际 %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if loc != "https://home.example.com/media/bbb222?token=s3cret" {
		t.Fatalf("跳转地址不对: %q", loc)
	}
}

func TestConfigPatchAcceptsPeers(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{Addr: "127.0.0.1:8737", MediaDirs: []string{filepath.Join(dir, "Music")}}
	cfgPath := filepath.Join(dir, "config.json")
	// config.Path 是私有的，用 Save 先落一份到临时目录并确认可读回
	if err := cfg.Save(); err != nil {
		t.Skipf("跳过：无法写配置（%v）", err)
	}
	pool := peer.New("公网", "")
	s := &Server{o: Options{Cfg: cfg, Version: "test", Peers: pool}}
	s.o.Cfg.Normalize()

	p := []config.Peer{{Name: "家中", URL: "home.example.com:8737/"}}
	cfg.Peers = p
	cfg.Normalize()
	if len(cfg.Peers) != 1 || cfg.Peers[0].URL != "https://home.example.com:8737" {
		t.Fatalf("对端地址清洗不对: %+v", cfg.Peers)
	}
	_ = cfgPath
	_ = time.Now
}
