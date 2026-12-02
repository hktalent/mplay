// Package peer 管理「同令牌的其他 mplay 实例」。
//
// 场景：家里那台机器跑着 mplay（有完整曲库），公网那台也跑着 mplay（只有一部分
// 歌）。两台填同一枚访问令牌、把对方写进 peers，公网实例的列表就是两台曲库的
// 并集；点一首只有家里才有的歌，浏览器直接（或经本机反代）去家里取流。
//
// 取舍：
//   - 不搞自动发现，地址只从配置来。能往哪儿发请求必须是用户亲手写的，否则
//     一台公网实例等于给了别人一个内网探测器。
//   - 拉取走 /api/peer/snapshot，复用同一枚令牌（X-Mplay-Token）。令牌不一致就
//     401，这里标记为「令牌不一致」而不是默默显示空列表——不然用户会以为家里
//     没歌。
//   - 对端条目在本地用 p<下标>-<原 ID> 指代，下标就是配置里的顺序；重启后只要
//     配置不变，前端存的播放队列还能对上。
package peer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/media"
)

// TokenHeader 是同令牌的传递方式，与服务端 tokenFrom 认的头一致。
const TokenHeader = "X-Mplay-Token"

// Node 是一台对端的运行时状态。
type Node struct {
	Config config.Peer

	Online    bool   // 上一次拉取是否成功
	Err       string // 失败原因（给界面看的一句话）
	Version   string
	Name      string // 对端自报的名字，没写就用配置里的
	FetchedAt time.Time
	Items     []media.Entry // 对端曲库快照（ID 是对端自己的 ID）
}

// Info 是给 API 用的对端状态描述。
type Info struct {
	Name      string `json:"name"`
	URL       string `json:"url,omitempty"`
	Online    bool   `json:"online"`
	Error     string `json:"error,omitempty"`
	Count     int    `json:"count"`
	Version   string `json:"version,omitempty"`
	FetchedAt int64  `json:"fetchedAt,omitempty"`
}

// Pool 是所有对端的集合，并发安全。
type Pool struct {
	mu    sync.RWMutex
	nodes []*Node
	token string
	http  *http.Client

	// 本机名字：给 /api/peer/snapshot 自报家门用。
	self string
}

// New 建一个空池；SetPeers 之后才有对端。
func New(self string, token string) *Pool {
	return &Pool{
		token: token,
		self:  self,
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

// SetSelf 更新本机名字（配置改了 NodeName 时）。
func (p *Pool) SetSelf(name string) {
	p.mu.Lock()
	p.self = name
	p.mu.Unlock()
}

// SetToken 更新令牌（设置里改令牌后，下一次刷新就用新的）。
func (p *Pool) SetToken(token string) {
	p.mu.Lock()
	p.token = token
	p.mu.Unlock()
}

// SetPeers 用新配置替换对端列表。同一地址的旧快照会被保留：改了名字不该
// 让列表空一下再去重新拉。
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
	Version string        `json:"version"`
	Total   int           `json:"total"`
	Items   []media.Entry `json:"items"`
}

// Refresh 并发拉一遍所有对端。单台失败不影响其他台。
func (p *Pool) Refresh(ctx context.Context) {
	p.mu.RLock()
	nodes := append([]*Node(nil), p.nodes...)
	token := p.token
	p.mu.RUnlock()

	var wg sync.WaitGroup
	for _, n := range nodes {
		wg.Add(1)
		go func(n *Node) {
			defer wg.Done()
			snap, err := p.fetch(ctx, n.Config.URL, token)
			p.mu.Lock()
			defer p.mu.Unlock()
			n.FetchedAt = time.Now()
			if err != nil {
				n.Online = false
				n.Err = err.Error()
				// 保留上一份条目：对端临时掉线时列表不该整段消失，界面按
				// PeerOnline=false 变灰即可。
				return
			}
			n.Online = true
			n.Err = ""
			n.Version = snap.Version
			if strings.TrimSpace(snap.Node) != "" {
				n.Name = snap.Node
			}
			n.Items = snap.Items
		}(n)
	}
	wg.Wait()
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
		return nil, fmt.Errorf("访问令牌不一致（对端要求另一枚令牌）")
	case http.StatusForbidden:
		return nil, fmt.Errorf("对端未设置访问令牌，拒绝公网请求")
	default:
		return nil, fmt.Errorf("对端返回 %d", resp.StatusCode)
	}
	var snap snapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return nil, fmt.Errorf("返回内容无法解析：%v", err)
	}
	return &snap, nil
}

// Entries 返回所有对端的条目副本：ID 加 p<下标>- 前缀，带上来源名与在线状态。
// 离线对端也返回（带 PeerOnline=false），由界面决定怎么显示。
func (p *Pool) Entries() []media.Entry {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]media.Entry, 0, 64)
	for i, n := range p.nodes {
		prefix := "p" + strconv.Itoa(i) + "-"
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

// Nodes 返回对端状态快照（顺序与配置一致）。
func (p *Pool) Nodes() []Info {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]Info, 0, len(p.nodes))
	for _, n := range p.nodes {
		info := Info{
			Name:    n.Config.Name,
			URL:     n.Config.URL,
			Online:  n.Online,
			Error:   n.Err,
			Count:   len(n.Items),
			Version: n.Version,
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

// Lookup 解析一个远端 ID：p<下标>-<原 ID> → (对端, 原 ID, 是否找到)。
func (p *Pool) Lookup(id string) (*Node, string, bool) {
	if !strings.HasPrefix(id, "p") {
		return nil, "", false
	}
	dash := strings.IndexByte(id, '-')
	if dash <= 1 {
		return nil, "", false
	}
	idx, err := strconv.Atoi(id[1:dash])
	if err != nil {
		return nil, "", false
	}
	orig := id[dash+1:]
	if orig == "" {
		return nil, "", false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	if idx < 0 || idx >= len(p.nodes) {
		return nil, "", false
	}
	n := p.nodes[idx]
	// 返回副本，避免调用方拿着指针读到一半被刷新改写。
	copied := *n
	return &copied, orig, true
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
