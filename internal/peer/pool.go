// Package peer 管理 mplay 实例之间的在线池。
//
// 场景：家里那台机器跑着 mplay（有完整曲库），公网那台也跑着 mplay（只有一部分
// 歌）。读接口默认开放，令牌不再是一致的必要条件：两台互相发现后，列表就是
// 两边曲库的并集；点一首只有家里才有的歌，浏览器直接（或经本机反代）去家里取流。
//
// v1.8.0 起它还是一个「在线池」：每台把自己的 peers 名单随快照一起发出去，
// 于是 A 配置了 B、B 配置了 C 时，A 也能看到 C（一跳扩散），界面上显示在线台数，
// 任何能看到这些条目的人都能点播。共享固定开启。
//
// 取舍：
//   - 自己亲手写的地址（configured）与别人转告的地址（discovered）分开管：
//     后者只接受 http/https、挡掉回环与链路本地地址、最多 32 台、10 分钟没
//     再听到就淘汰。这样「共享」不至于把一台公网实例变成内网扫描器。
//   - 拉取走 /api/peer/snapshot；令牌只作为可选头带上，老实例若仍要求令牌
//     才可能需要它。新实例对快照/媒体读默认匿名开放，不再因为两台令牌不同
//     而互相看不见。
//   - 远端条目用 p<实例 ID 前 8 位>-<原 ID> 指代。用 ID 而不是下标，是因为
//     在线池有人进有人出，下标一变，前端排队里的那条就对不上了。
package peer

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/media"
)

// TokenHeader 是同令牌的传递方式，与服务端 tokenFrom 认的头一致。
const TokenHeader = "X-Mplay-Token"

// 在线池的几条护栏。
const (
	maxDiscovered = 32               // 别人转告的地址最多收这么多
	gossipTTL     = 10 * time.Minute // 这么久没再听到就淘汰
)

// Node 是一台对端的运行时状态。
type Node struct {
	Config config.Peer

	ID         string // 对端自报的实例 ID（v1.8.0 起）
	Online     bool   // 上一次拉取是否成功
	Err        string // 失败原因（给界面看的一句话）
	Version    string
	Name       string // 对端自报的名字，没写就用配置里的
	Shared     bool   // 对端是否允许共享（关掉的人不贡献条目）
	Discovered bool   // 由别台转告的地址，不是本机配置里写的
	FetchedAt  time.Time
	Items      []media.Entry // 对端曲库快照（ID 是对端自己的 ID）
}

// Info 是给 API 用的对端状态描述。
type Info struct {
	Name       string `json:"name"`
	URL        string `json:"url,omitempty"`
	Online     bool   `json:"online"`
	Error      string `json:"error,omitempty"`
	Count      int    `json:"count"`
	Version    string `json:"version,omitempty"`
	FetchedAt  int64  `json:"fetchedAt,omitempty"`
	Shared     bool   `json:"shared"`
	Discovered bool   `json:"discovered,omitempty"`
	Self       bool   `json:"self,omitempty"`
}

// Pool 是在线池，并发安全。
type Pool struct {
	mu    sync.RWMutex
	nodes []*Node // configured，顺序跟配置一致
	token string
	http  *http.Client

	// 本机身份：给 /api/peer/snapshot 自报家门，并用来在别人转告的名单里
	// 认出「那是我自己」。
	self    string
	selfID  string
	selfURL string // 本机监听地址（规范化成 http://host:port），用来过滤别人转告的「我自己」
	share   bool

	// discovered 是「别人转告的」对端，与 config 里的分开存，配置一变不会被清掉
	// 又要等一轮扩散才回来。
	discovered []*Node
}

// New 建一个空池；SetPeers 之后才有对端。
func New(self string, token string) *Pool {
	return &Pool{
		self:  self,
		token: token,
		share: true,
		http: &http.Client{
			// 拉快照要有上限：对端是公网地址，卡住不能把刷新循环拖死。
			Timeout: 20 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return fmt.Errorf("too many redirects")
				}
				return nil
			},
		},
	}
}

// Self 返回本机在别人眼里的名字。
func (p *Pool) Self() string { return p.self }

// SelfID 返回本机实例 ID。
func (p *Pool) SelfID() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.selfID
}

// SetSelfURL 记下本机监听地址：别人把我们的地址转告回来时，靠它认出来。
// addr 允许是 127.0.0.1:8737 或 http://host:port 两种写法。
func (p *Pool) SetSelfURL(addr string) {
	addr = strings.TrimRight(strings.TrimSpace(addr), "/")
	if addr == "" {
		return
	}
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	if u, err := url.Parse(addr); err == nil {
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			host = "127.0.0.1"
		}
		port := u.Port()
		if port == "" {
			if u.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		addr = u.Scheme + "://" + host + ":" + port
	}
	p.mu.Lock()
	p.selfURL = addr
	p.mu.Unlock()
}

// SetSelf 更新本机名字（配置改了 NodeName 时）。
func (p *Pool) SetSelf(name string) {
	p.mu.Lock()
	p.self = name
	p.mu.Unlock()
}

// SetIdentity 更新本机的实例 ID。v2.2.8 起本机始终共享，share 参数只为
// 兼容旧调用点保留，不再能关闭共享。
func (p *Pool) SetIdentity(id string, share bool) {
	_ = share
	p.mu.Lock()
	p.selfID = id
	p.share = true
	p.mu.Unlock()
}

// Share 报告本机当前是否共享曲库。
func (p *Pool) Share() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.share
}

// SetToken 更新令牌（设置里改令牌后，下一次刷新就用新的）。
func (p *Pool) SetToken(token string) {
	p.mu.Lock()
	p.token = token
	p.mu.Unlock()
}

// SetPeers 用新配置替换「自己写的」对端。同一地址的旧快照会被保留：改了名字
// 不该让列表空一下再去重新拉。转告来的那批不动。
func (p *Pool) SetPeers(list []config.Peer) {
	p.mu.Lock()
	defer p.mu.Unlock()

	old := make(map[string]*Node, len(p.nodes))
	for _, n := range p.nodes {
		old[n.Config.URL] = n
	}
	nodes := make([]*Node, 0, len(list))
	for _, c := range list {
		if prev, ok := old[c.URL]; ok {
			prev.Config = c
			nodes = append(nodes, prev)
			continue
		}
		nodes = append(nodes, &Node{Config: c})
	}
	p.nodes = nodes
}

// Start 在后台按 interval 刷新；ctx 结束即退出。
func (p *Pool) Start(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 45 * time.Second
	}
	p.Refresh(ctx)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				p.Refresh(ctx)
			}
		}
	}()
}

type snapshot struct {
	Node    string        `json:"node"`
	NodeID  string        `json:"nodeId,omitempty"`
	Share   *bool         `json:"share,omitempty"`
	Version string        `json:"version"`
	Total   int           `json:"total"`
	Items   []media.Entry `json:"items"`
	Peers   []config.Peer `json:"peers,omitempty"`
}

// Refresh 并发拉一遍所有对端（自己写的 + 别人转告的），顺带收集转告的名单。
func (p *Pool) Refresh(ctx context.Context) {
	p.mu.RLock()
	targets := make([]*Node, 0, len(p.nodes)+len(p.discovered))
	targets = append(targets, p.nodes...)
	targets = append(targets, p.discovered...)
	token, selfID := p.token, p.selfID
	p.mu.RUnlock()

	var mu sync.Mutex
	var gossiped []config.Peer
	var wg sync.WaitGroup
	for _, n := range targets {
		wg.Add(1)
		go func(n *Node) {
			defer wg.Done()
			snap, err := p.fetch(ctx, n.Config.URL, token)
			p.mu.Lock()
			n.FetchedAt = time.Now()
			if err != nil {
				n.Online = false
				n.Err = err.Error()
				p.mu.Unlock()
				// 保留上一份条目：对端临时掉线时列表不该整段消失，界面按
				// PeerOnline=false 变灰即可。
				return
			}
			n.Online = true
			n.Err = ""
			n.Version = snap.Version
			n.ID = snap.NodeID
			// 同一份配置被两个进程共用时 nodeId 相同；不能因此把它当自己
			// 丢掉，也不能让两台对端用同一个远端 ID 前缀。用地址哈希派生
			// 一个仅供本进程使用的稳定 ID。
			if selfID != "" && strings.EqualFold(n.ID, selfID) {
				sum := sha1.Sum([]byte(strings.TrimRight(n.Config.URL, "/")))
				n.ID = hex.EncodeToString(sum[:])[:16]
			}
			if strings.TrimSpace(snap.Node) != "" {
				n.Name = snap.Node
			}
			n.Shared = true
			if snap.Share != nil {
				n.Shared = *snap.Share
			}
			if !n.Shared {
				// 明确说了不共享：立刻把条目清掉，别留上一轮的残影。
				n.Items = nil
			} else {
				n.Items = snap.Items
			}
			g := snap.Peers
			p.mu.Unlock()

			if len(g) > 0 {
				mu.Lock()
				gossiped = append(gossiped, g...)
				mu.Unlock()
			}
		}(n)
	}
	wg.Wait()

	p.mu.Lock()
	p.mergeDiscoveredLocked(gossiped, selfID)
	p.mu.Unlock()
}

// mergeDiscoveredLocked 把别人转告的名单并进 discovered：跳过自己、跳过已经
// 手写在配置里的地址，只收 http/https，挡掉回环/链路本地地址。
func (p *Pool) mergeDiscoveredLocked(gossiped []config.Peer, selfID string) {
	known := make(map[string]*Node, len(p.nodes)+len(p.discovered))
	for _, n := range p.nodes {
		known[strings.TrimRight(n.Config.URL, "/")] = n
	}
	for _, n := range p.discovered {
		known[strings.TrimRight(n.Config.URL, "/")] = n
	}

	out := make([]*Node, 0, maxDiscovered)
	seen := make(map[string]bool, len(gossiped))
	for _, g := range gossiped {
		u := strings.TrimRight(strings.TrimSpace(g.URL), "/")
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		if !safeDiscoveredURL(u) {
			continue
		}
		if p.selfURL != "" && strings.TrimRight(u, "/") == p.selfURL {
			continue // 别人把我们自己的地址转告了回来
		}
		if n, ok := known[u]; ok {
			// 已经在池子里（手写或上一轮转告的）：保留快照，只补名字。
			if n.Name == "" && strings.TrimSpace(g.Name) != "" {
				n.Name = g.Name
			}
			if n.Discovered {
				out = append(out, n)
			}
			continue
		}
		if selfID != "" && strings.Contains(u, selfID) {
			continue
		}
		if len(out) >= maxDiscovered {
			break
		}
		out = append(out, &Node{Config: config.Peer{Name: g.Name, URL: u}, Discovered: true})
	}

	// 保留这一轮没被提到的老发现项（TTL 内），自己这台永远不进来。
	now := time.Now()
	for _, n := range p.discovered {
		u := strings.TrimRight(n.Config.URL, "/")
		if seen[u] {
			continue
		}
		if !n.FetchedAt.IsZero() && now.Sub(n.FetchedAt) > gossipTTL {
			continue
		}
		if len(out) >= maxDiscovered {
			break
		}
		out = append(out, n)
	}
	p.discovered = out
}

// safeDiscoveredURL 只放行 http/https 地址：链路本地（169.254.x、fe80::）与
// 0.0.0.0 挡掉，避免别人的名单把我当成内网探测器。回环放行——本机多实例
// （127.0.0.1:8833/8834）是这个功能最常见的调试形态；且请求路径固定为
// /api/peer/snapshot，被利用去扫端口的价值很低。
func safeDiscoveredURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return false
		}
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	return true
}

func (p *Pool) fetch(ctx context.Context, base, token string) (*snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/peer/snapshot", nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接失败：%v", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, fmt.Errorf("对端拒绝访问（%d，可能仍要求访问令牌）", resp.StatusCode)
	case http.StatusForbidden:
		return nil, fmt.Errorf("对端拒绝访问（403，可能只允许本机读取）")
	default:
		return nil, fmt.Errorf("对端返回 %d", resp.StatusCode)
	}
	var snap snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return nil, fmt.Errorf("返回内容无法解析：%v", err)
	}
	return &snap, nil
}

// PublishChat 把一帧聊天状态异步发给所有已知对端：手写地址与转告地址都发，
// 在线与否都试一次（首次启动还没跑 Refresh 时也要能广播）。失败不重试，
// 下一个 15 秒周期会再发一次；聊天不能被慢对端拖住播放请求。
func (p *Pool) PublishChat(payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	p.mu.RLock()
	token := p.token
	seen := make(map[string]bool, len(p.nodes)+len(p.discovered))
	urls := make([]string, 0, len(p.nodes)+len(p.discovered))
	for _, n := range p.allLocked() {
		u := strings.TrimRight(strings.TrimSpace(n.Config.URL), "/")
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		urls = append(urls, u)
	}
	p.mu.RUnlock()

	for _, base := range urls {
		go p.postChat(base, token, data)
	}
}

func (p *Pool) postChat(base, token string, data []byte) {
	req, err := http.NewRequest(http.MethodPost, base+"/api/peer/chat", bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
	_ = resp.Body.Close()
}

// key 是拼远端 ID 用的稳定前缀：对端实例 ID 的前 8 位；老版本没有 ID 时退回
// 地址哈希（同一台机器地址不变就不会变）。
func (n *Node) key() string {
	if id := strings.ToLower(strings.TrimSpace(n.ID)); len(id) >= 8 {
		return id[:8]
	}
	sum := sha1.Sum([]byte(strings.TrimRight(n.Config.URL, "/")))
	return hex.EncodeToString(sum[:])[:8]
}

// allLocked 返回 configured + discovered（调用方需持锁）。
func (p *Pool) allLocked() []*Node {
	out := make([]*Node, 0, len(p.nodes)+len(p.discovered))
	out = append(out, p.nodes...)
	out = append(out, p.discovered...)
	return out
}

// Entries 返回所有对端的条目副本：ID 加 p<key>- 前缀，带上来源名与在线状态。
// 离线对端也返回（带 PeerOnline=false），由界面决定怎么显示；明确关了共享的
// 在线对端不贡献任何条目。
func (p *Pool) Entries() []media.Entry {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]media.Entry, 0, 64)
	for _, n := range p.allLocked() {
		if n.Online && !n.Shared {
			continue
		}
		prefix := "p" + n.key() + "-"
		online := n.Online
		name := n.Config.Name
		if n.Name != "" {
			name = n.Name
		}
		for _, e := range n.Items {
			e.ID = prefix + e.ID
			e.Peer = name
			e.PeerOnline = &online
			out = append(out, e)
		}
	}
	return out
}

// Nodes 返回在线池状态（自己排第一，然后是手写的、再是转告的）。
func (p *Pool) Nodes() []Info {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]Info, 0, len(p.nodes)+len(p.discovered)+1)
	out = append(out, Info{Name: p.self, Online: true, Shared: p.share, Self: true})
	for _, n := range p.allLocked() {
		info := Info{
			Name:       n.Config.Name,
			URL:        n.Config.URL,
			Online:     n.Online,
			Error:      n.Err,
			Count:      len(n.Items),
			Version:    n.Version,
			Shared:     n.Shared,
			Discovered: n.Discovered,
		}
		if n.Name != "" {
			info.Name = n.Name
		}
		if !n.FetchedAt.IsZero() {
			info.FetchedAt = n.FetchedAt.Unix()
		}
		out = append(out, info)
	}
	return out
}

// Online 统计在线的台数（含自己）。
func (p *Pool) Online() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	n := 1
	for _, node := range p.allLocked() {
		if node.Online {
			n++
		}
	}
	return n
}

// Sharing 统计正在共享曲库的台数（含自己）。
func (p *Pool) Sharing() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	n := 0
	if p.share {
		n = 1
	}
	for _, node := range p.allLocked() {
		if node.Online && node.Shared {
			n++
		}
	}
	return n
}

// Lookup 解析一个远端 ID：p<key>-<原 ID> → (对端, 原 ID, 是否找到)。
func (p *Pool) Lookup(id string) (*Node, string, bool) {
	if !strings.HasPrefix(id, "p") {
		return nil, "", false
	}
	dash := strings.IndexByte(id, '-')
	if dash <= 1 {
		return nil, "", false
	}
	key := strings.ToLower(id[1:dash])
	orig := id[dash+1:]
	if orig == "" {
		return nil, "", false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, n := range p.allLocked() {
		if n.key() != key {
			continue
		}
		// 返回副本，避免调用方拿着指针读到一半被刷新改写。
		copied := *n
		return &copied, orig, true
	}
	return nil, "", false
}

// URL 拼出对端某个资源的绝对地址，令牌以查询参数带上（浏览器直接取流时
// 没有自定义头可用）。
func (p *Pool) URL(base string, token string, resourcePath string) string {
	u := base + resourcePath
	if token != "" {
		sep := "?"
		if strings.Contains(u, "?") {
			sep = "&"
		}
		u += sep + "token=" + token
	}
	return u
}

// SortByTitle 只是给测试和调试用的稳定排序，正式排序在 server 层做。
func SortByTitle(items []media.Entry) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Title < items[j].Title })
}

// Probe 是对端的播放链路体检结果：快照能不能拉、第一首歌能不能取到 1KB。
type Probe struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Online     bool   `json:"online"`
	SnapshotOK bool   `json:"snapshotOk"`
	Error      string `json:"error,omitempty"`
	Items      int    `json:"items"`
	MediaOK    bool   `json:"mediaOk"`
	MediaCode  int    `json:"mediaCode,omitempty"`
	MediaBytes int    `json:"mediaBytes,omitempty"`
	MediaType  string `json:"mediaType,omitempty"`
	MediaError string `json:"mediaError,omitempty"`
	ElapsedMS  int64  `json:"elapsedMs,omitempty"`
}

// Probe 逐个对端检查「列表拿得到吗、歌放得出来吗」。串行跑，避免把对端打满。
func (p *Pool) Probe(ctx context.Context) []Probe {
	p.mu.RLock()
	list := make([]*Node, 0, len(p.nodes)+len(p.discovered))
	list = append(list, p.nodes...)
	list = append(list, p.discovered...)
	token := p.token
	p.mu.RUnlock()

	out := make([]Probe, 0, len(list))
	for _, n := range list {
		start := time.Now()
		pr := Probe{Name: n.Config.Name, URL: n.Config.URL}
		snap, err := p.fetch(ctx, n.Config.URL, token)
		pr.ElapsedMS = time.Since(start).Milliseconds()
		if err != nil {
			pr.Error = err.Error()
			out = append(out, pr)
			continue
		}
		pr.SnapshotOK = true
		pr.Online = true
		pr.Items = len(snap.Items)
		if pr.Name == "" && snap.Node != "" {
			pr.Name = snap.Node
		}
		if len(snap.Items) == 0 {
			pr.MediaError = "对端没有可取的曲目（可能关掉了共享）"
			out = append(out, pr)
			continue
		}
		// 真取 1KB：走的就是浏览器/反代那条路（Range + 令牌查询参数）
		if err := p.probeMedia(ctx, n.Config.URL, token, snap.Items[0].ID, &pr); err != nil {
			pr.MediaError = err.Error()
		}
		out = append(out, pr)
	}
	return out
}

func (p *Pool) probeMedia(ctx context.Context, base, token, id string, pr *Probe) error {
	u := base + "/media/" + url.PathEscape(id)
	if token != "" {
		u += "?token=" + url.QueryEscape(token)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", "bytes=0-1023")
	resp, err := p.http.Do(req)
	if err != nil {
		return fmt.Errorf("取流失败：%v", err)
	}
	defer resp.Body.Close()
	pr.MediaCode = resp.StatusCode
	pr.MediaType = resp.Header.Get("Content-Type")
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	pr.MediaBytes = len(body)
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("对端拒绝取流（%d）：多半是令牌不一致", resp.StatusCode)
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent:
		return fmt.Errorf("对端返回 %d", resp.StatusCode)
	}
	if len(body) == 0 {
		return fmt.Errorf("取到 0 字节")
	}
	pr.MediaOK = true
	return nil
}
