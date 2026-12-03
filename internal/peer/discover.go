package peer

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hktalent/mplay/internal/config"
)

// 自动发现不依赖访问令牌：本机回环端口扫描负责「一台机器开了两个 mplay」
// 这种最常见的情况，UDP 组播负责同一局域网里的其他机器。快照与媒体读接口
// 默认开放，所以令牌不一致的实例也能互相看见、互相点播；发现到的地址只进
// discovered 池，不写配置，下一轮 Refresh 就会拉快照。
const (
	discoverGroup     = "239.255.77.37:8750"
	localScanFirst    = 8737
	localScanLast     = 8747
	localScanInterval = 30 * time.Second
	announceInterval  = 10 * time.Second
)

type announcePacket struct {
	Magic   string `json:"magic"`
	Node    string `json:"node"`
	NodeID  string `json:"nodeId"`
	Port    int    `json:"port"`
	Version string `json:"version,omitempty"`
}

// StartDiscovery 启动自动发现，直到 ctx 结束。selfPort 是本机实际监听端口，
// 用来跳过自己；令牌只用于向仍要求令牌的老实例证明身份，新实例的读接口
// 默认匿名开放，因此没有令牌也要发/收组播。
func (p *Pool) StartDiscovery(ctx context.Context, selfPort int, version string) {
	if selfPort <= 0 {
		return
	}
	p.mu.RLock()
	selfID := p.selfID
	selfName := p.self
	p.mu.RUnlock()

	go p.localScanLoop(ctx, selfPort)
	go p.announceLoop(ctx, selfPort, selfName, selfID, version)
	go p.listenLoop(ctx, selfPort)
}

func (p *Pool) localScanLoop(ctx context.Context, selfPort int) {
	p.scanLocal(ctx, selfPort)
	t := time.NewTicker(localScanInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.scanLocal(ctx, selfPort)
		}
	}
}

func (p *Pool) scanLocal(ctx context.Context, selfPort int) {
	p.mu.RLock()
	token := p.token
	p.mu.RUnlock()
	client := &http.Client{Timeout: 1200 * time.Millisecond}
	added := false
	for port := localScanFirst; port <= localScanLast; port++ {
		if port == selfPort {
			continue
		}
		base := "http://127.0.0.1:" + strconv.Itoa(port)
		node, ok := probePeer(client, base, token)
		if !ok {
			continue
		}
		if p.addDiscovered(config.Peer{Name: node, URL: base}) {
			added = true
		}
	}
	if added {
		// 发现完立刻拉一次，不必等下一个 45 秒周期，否则刚启动的桌面端
		// 会有将近一分钟看不到已经在本机跑着的实例。
		p.Refresh(ctx)
	}
}

// probePeer 拉一次快照，只有确实是 mplay 才认。节点 ID 相同不代表是自己：
// 同一份配置文件被两个进程共用时 ID 会一样，用 URL 过滤自己更可靠。
func probePeer(client *http.Client, base, token string) (string, bool) {
	req, err := http.NewRequest(http.MethodGet, base+"/api/peer/snapshot", nil)
	if err != nil {
		return "", false
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var snap struct {
		Node   string `json:"node"`
		NodeID string `json:"nodeId"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return "", false
	}
	if strings.TrimSpace(snap.NodeID) == "" {
		return "", false
	}
	name := strings.TrimSpace(snap.Node)
	if name == "" {
		name = "mplay"
	}
	return name, true
}

func (p *Pool) announceLoop(ctx context.Context, port int, node, id, version string) {
	group, err := net.ResolveUDPAddr("udp4", discoverGroup)
	if err != nil {
		return
	}
	conn, err := net.DialUDP("udp4", nil, group)
	if err != nil {
		return
	}
	defer conn.Close()
	b, _ := json.Marshal(announcePacket{Magic: "mplay-discovery", Node: node, NodeID: id, Port: port, Version: version})
	send := func() { _, _ = conn.Write(b) }
	send()
	t := time.NewTicker(announceInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			send()
		}
	}
}

func (p *Pool) listenLoop(ctx context.Context, selfPort int) {
	group, err := net.ResolveUDPAddr("udp4", discoverGroup)
	if err != nil {
		return
	}
	conn, err := net.ListenMulticastUDP("udp4", nil, group)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(64 * 1024)
	buf := make([]byte, 4096)
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		var pkt announcePacket
		if json.Unmarshal(buf[:n], &pkt) != nil || pkt.Magic != "mplay-discovery" || pkt.Port <= 0 {
			continue
		}
		p.mu.RLock()
		token, selfID := p.token, p.selfID
		p.mu.RUnlock()
		// 只丢弃「本进程自己发出的那一条」：同配置的另一进程 nodeId 相同但
		// 端口不同，必须保留，否则它会永远发现不了。
		if pkt.Port == selfPort && selfID != "" && strings.EqualFold(pkt.NodeID, selfID) {
			continue
		}
		host := src.IP.String()
		if host == "" || src.IP.IsUnspecified() {
			continue
		}
		base := "http://" + net.JoinHostPort(host, strconv.Itoa(pkt.Port))
		node, ok := probePeer(client, base, token)
		if !ok {
			continue
		}
		p.addDiscovered(config.Peer{Name: node, URL: base})
	}
}

// addDiscovered 把发现到的地址放进 discovered 池；已经手写在配置里、已经
// 在池里、或者就是自己，都跳过。
func (p *Pool) addDiscovered(c config.Peer) bool {
	u := strings.TrimRight(strings.TrimSpace(c.URL), "/")
	if u == "" || !safeDiscoveredURL(u) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.selfURL != "" && u == p.selfURL {
		return false
	}
	for _, n := range p.nodes {
		if strings.TrimRight(n.Config.URL, "/") == u {
			return false
		}
	}
	for _, n := range p.discovered {
		if strings.TrimRight(n.Config.URL, "/") == u {
			return false
		}
	}
	if len(p.discovered) >= maxDiscovered {
		return false
	}
	p.discovered = append(p.discovered, &Node{Config: c, Discovered: true})
	return true
}
