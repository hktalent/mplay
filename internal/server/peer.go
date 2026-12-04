package server

import (
	"bytes"
	"crypto/subtle"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/peer"
)

// 这一组是「跨实例」的接口（v1.7.0，v2.3.0 起读接口默认开放）。
//
// 两台机器通过本机扫描、UDP 组播或手写 peers 互相发现后，列表就是双方曲库的
// 并集；点一首本地没有的歌时，本进程把浏览器指到对端（https 直接 302，省掉
// 本机带宽），对端只有内网 http 时退回本机反代（浏览器的 CSP 只允许 https
// 的外部媒体源）。访问令牌不再是一致性前提。

// handlePeerSnapshot 给对端拉取用：只返回本机曲库，绝不把「从别人那儿合并来的
// 那条」再往外发，否则 A↔B 互指会把条目翻倍。
func (s *Server) handlePeerSnapshot(w http.ResponseWriter, r *http.Request) {
	// 本机配了访问令牌时，快照也要求同一令牌：否则任何知道地址的人都能把整库
	// 元数据拉走。未配令牌的实例仍按 P2P 共享的既有约定开放。
	if !isLocal(r) {
		if want := strings.TrimSpace(s.o.Cfg.AuthToken); want != "" {
			given := strings.TrimSpace(r.Header.Get("X-Mplay-Token"))
			if subtle.ConstantTimeCompare([]byte(given), []byte(want)) != 1 {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "需要访问令牌"})
				return
			}
		}
	}
	name := s.nodeName()
	// v2.2.8：共享固定开启。旧配置里的 share:false 不再能把曲库藏起来；
	// 导入列表能对回曲库的曲目本来就在 Lib 里，因此也随快照一起发出。
	share := true
	items := s.o.Lib.List()
	out := make([]media.Entry, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, e := range items {
		// 同一份文件可能同时出现在扫描目录和导入列表的旧路径里；对外只发一条，
		// 对端按歌名 + 歌手 + 字节数 + 类型去重，不会看到两行。
		k := dedupeKey(e)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, redactEntry(e, false))
	}
	// peers 是本机手写的名单，随快照发出去实现一跳扩散；不转发「别人转告的」
	// 那批，免得一条链无限放大。
	writeJSON(w, http.StatusOK, map[string]any{
		"node":    name,
		"nodeId":  s.nodeID(),
		"share":   share,
		"version": s.o.Version,
		"total":   len(out),
		"items":   out,
		"peers":   s.o.Cfg.Peers,
	})
}

// nodeID 是本机实例 ID（配置里没有时退回进程内生成的临时值，避免空字符串
// 让对方的 ID 前缀退化）。
func (s *Server) nodeID() string {
	if id := strings.TrimSpace(s.o.Cfg.NodeID); id != "" {
		return id
	}
	if s.o.Peers != nil {
		if id := s.o.Peers.SelfID(); id != "" {
			return id
		}
	}
	return ""
}

// nodeName 是本机自报的名字：配置里的 nodeName 优先，否则主机名。
func (s *Server) nodeName() string {
	if n := strings.TrimSpace(s.o.Cfg.NodeName); n != "" {
		return n
	}
	if s.o.Peers != nil {
		if n := strings.TrimSpace(s.o.Peers.Self()); n != "" {
			return n
		}
	}
	return "mplay"
}

// mergePeerEntries 把对端条目并进本地列表：同一首歌两边都有时只留本地那条
// （本地播放不依赖网络，且带真实路径、歌词状态更准）。
func (s *Server) mergePeerEntries(local []media.Entry) []media.Entry {
	// 本地自己也可能有重复：同一首歌放在两个扫描目录、或导入列表里残留了
	// 旧路径。先按同一套键去重本地，再并入对端；否则「去重后的曲库」在
	// 本机多目录场景下仍然是重复的。
	seen := make(map[string]bool, len(local))
	out := make([]media.Entry, 0, len(local))
	for _, e := range local {
		k := dedupeKey(e)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	if s.o.Peers == nil {
		return out
	}
	remote := s.o.Peers.Entries()
	for _, e := range remote {
		k := dedupeKey(e)
		if seen[k] {
			continue
		}
		seen[k] = true
		// 对端条目不该带本机路径；即使对端漏了也在这里抹掉。
		e.Path = ""
		e.Dir = ""
		e.Sidecars = nil
		out = append(out, e)
	}
	return out
}

// dedupeKey 判定「同一首歌」：歌名 + 歌手 + 字节数。同名不同版本（现场/live）
// 时长或大小一般不同，不会被误合并；同一份文件在两台机器上大小必然相同。
func dedupeKey(e media.Entry) string {
	norm := func(v string) string {
		return strings.ToLower(strings.Join(strings.Fields(v), " "))
	}
	title := norm(e.Title)
	if title == "" {
		title = norm(e.Name)
	}
	artist := norm(e.Artist)
	if artist == "" {
		artist = norm(e.AlbumArtist)
	}
	// 优先用「标题 + 歌手 + 类型 + 时长」判断同一首歌：同一首歌在另一台
	// 机器上可能重新压过码率，字节数不同但时长几乎一致；只按 size 会漏掉
	// 大量跨机重复。时长按 2 秒取整，避免容器/解码头带来的 0.1 秒误差；
	// 没有时长时退回字节数，避免把同名不同版本硬合并。
	if e.Duration > 0 {
		bucket := int64(e.Duration) / 2
		return title + "|" + artist + "|" + e.Kind + "|d" + strconv.FormatInt(bucket, 10)
	}
	return title + "|" + artist + "|" + e.Kind + "|s" + strconv.FormatInt(e.Size, 10)
}

// peerOf 解析远端 ID：第三个返回值表示「这个 ID 是别的机器的」，与在线状态无关。
// 对端掉线时 node 为 nil 并已经写好 502，调用方直接 return 即可——不能假装
// 不是远端 ID 继续查本地曲库，那样会变成一句误导人的「曲目不存在」。
func (s *Server) peerOf(w http.ResponseWriter, r *http.Request) (*peer.Node, string, bool) {
	if s.o.Peers == nil {
		return nil, "", false
	}
	id := r.PathValue("id")
	node, orig, ok := s.o.Peers.Lookup(id)
	if !ok {
		return nil, "", false
	}
	if !node.Online {
		msg := "对端「" + node.Config.Name + "」当前离线，这首歌在本地没有副本"
		if node.Err != "" {
			msg += "（" + node.Err + "）"
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": msg, "peer": node.Config.Name, "peerOffline": true,
		})
		return nil, "", true
	}
	return node, orig, true
}

// peerRedirect 决定怎么把请求送到对端：https 直接 302 让浏览器去取（Range
// 由对端处理，本机不占带宽）；http（典型是局域网里的那台）走本机反代，否则
// 会被浏览器的 CSP 拦掉外部 http 媒体源。
func (s *Server) peerRedirect(w http.ResponseWriter, r *http.Request, node *peer.Node, resourcePath string) {
	token := strings.TrimSpace(s.o.Cfg.AuthToken)
	// relay=1：即使对端是 https 也由本机中转。浏览器直连失败（证书不被信任、
	// 端口被挡、WAF 拦 Range/查询串）时前端会自动带这个参数重试一次。
	if r.URL.Query().Get("relay") == "1" {
		s.proxyPeer(w, r, node, resourcePath)
		return
	}
	if strings.HasPrefix(node.Config.URL, "https://") {
		http.Redirect(w, r, s.o.Peers.URL(node.Config.URL, token, resourcePath), http.StatusFound)
		return
	}
	s.proxyPeer(w, r, node, resourcePath)
}

// proxyPeer 把请求原样转给对端（含 Range 头），把响应头和状态码照搬回来。
func (s *Server) proxyPeer(w http.ResponseWriter, r *http.Request, node *peer.Node, resourcePath string) {
	token := strings.TrimSpace(s.o.Cfg.AuthToken)
	target := node.Config.URL + resourcePath

	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, nil)
	if err != nil {
		errJSON(w, http.StatusBadGateway, err, "拼不出对端地址")
		return
	}
	for _, h := range []string{"Range", "Accept", "Accept-Language"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if token != "" {
		req.Header.Set(peer.TokenHeader, token)
	}
	resp, err := s.peerHTTP.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": "连接对端「" + node.Config.Name + "」失败：" + err.Error(), "peer": node.Config.Name,
		})
		return
	}
	defer resp.Body.Close()

	h := w.Header()
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges",
		"Last-Modified", "ETag", "Content-Disposition", "Cache-Control"} {
		if v := resp.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// handlePeerMedia / handlePeerCover / handlePeerTrack / handlePeerLyric 是各个
// 路由上的「这条是别人的」分支。
func (s *Server) handlePeerMedia(w http.ResponseWriter, r *http.Request, node *peer.Node, id string) {
	w.Header().Set("Cache-Control", "private, max-age=600")
	s.peerRedirect(w, r, node, "/media/"+id)
}

func (s *Server) handlePeerCover(w http.ResponseWriter, r *http.Request, node *peer.Node, id string) {
	s.peerRedirect(w, r, node, "/cover/"+id)
}

// handlePeerTrack 从快照里取这一条，而不是把对端的 /api/track 原样转回来：
// 对端若把本机当成「本机直连」，那条响应里会带它的绝对路径，而这里是要发给
// 公网浏览器的。快照本来就脱敏过，直接用它更安全。
func (s *Server) handlePeerTrack(w http.ResponseWriter, r *http.Request, node *peer.Node, id string) {
	for _, e := range node.Items {
		if e.ID != id {
			continue
		}
		e.ID = r.PathValue("id") // 带 p<下标>- 前缀，前端才知道它在别处
		e.Peer = node.Config.Name
		if n := node.Name; n != "" {
			e.Peer = n
		}
		writeJSON(w, http.StatusOK, map[string]any{"item": redactEntry(e, false)})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{
		"error": "对端「" + node.Config.Name + "」的曲库里没有这条（可能刚被移走，等下一次刷新）",
		"peer":  node.Config.Name,
	})
}

func (s *Server) handlePeerLyric(w http.ResponseWriter, r *http.Request, node *peer.Node, id string) {
	path := "/api/lyric/" + id
	if q := r.URL.RawQuery; q != "" {
		path += "?" + q
	}
	s.proxyPeer(w, r, node, path)
}

// peerInfos 给前端看的对端状态；非本机直连时隐去地址（家里那台的内网/DDNS
// 地址属于侦察情报，界面只需要名字和在线状态）。
func (s *Server) peerInfos(local bool) []peer.Info {
	if s.o.Peers == nil {
		return nil
	}
	list := s.o.Peers.Nodes()
	if local {
		return list
	}
	out := make([]peer.Info, 0, len(list))
	for _, p := range list {
		p.URL = ""
		out = append(out, p)
	}
	return out
}

// proxyPeerBody 与 proxyPeer 相同，但把请求体也带上（歌词手导这类小 POST）。
func (s *Server) proxyPeerBody(w http.ResponseWriter, r *http.Request, node *peer.Node, resourcePath string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "读取请求内容失败"})
		return
	}
	token := strings.TrimSpace(s.o.Cfg.AuthToken)
	req, err := http.NewRequestWithContext(r.Context(), r.Method, node.Config.URL+resourcePath, bytes.NewReader(body))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "拼不出对端地址"})
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if token != "" {
		req.Header.Set(peer.TokenHeader, token)
	}
	resp, err := s.peerHTTP.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": "连接对端「" + node.Config.Name + "」失败：" + err.Error(), "peer": node.Config.Name,
		})
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// mergedStats 把本地统计换成「并集统计」：四个数字要和列表对得上，否则界面上
// 写着「共 2 个」而列表有四行，用户只会以为哪里坏了。远程条目的歌词状态照实
// 计入（对端没配歌词就是待配），扫描状态、缓存目录这些本机信息保持不动。
func mergedStats(base map[string]any, items []media.Entry) map[string]any {
	if len(items) == 0 {
		return base
	}
	var total, audio, video, withLyric, audioWithLyric, noLyric, pending int
	var bytes int64
	for _, e := range items {
		total++
		if e.Kind == "video" {
			video++
		} else {
			audio++
			switch {
			case e.LyricSource != "":
				audioWithLyric++
			case e.NoLyric != "":
				noLyric++
			default:
				pending++
			}
		}
		if e.LyricSource != "" {
			withLyric++
		}
		bytes += e.Size
	}
	out := make(map[string]any, len(base)+8)
	for k, v := range base {
		out[k] = v
	}
	out["total"] = total
	out["audio"] = audio
	out["video"] = video
	out["withLyric"] = withLyric
	out["audioWithLyric"] = audioWithLyric
	out["noLyric"] = noLyric
	out["pending"] = pending
	out["bytes"] = bytes
	out["localTotal"] = base["total"]
	return out
}

// swarmInfo 是给界面的在线池概况：在线几台、其中几台在共享、各自几首。
func (s *Server) swarmInfo() map[string]any {
	if s.o.Peers == nil {
		return map[string]any{"online": 1, "sharing": 0, "nodes": []any{}}
	}
	nodes := s.o.Peers.Nodes()
	// 非本机直连时不把对端地址送出去（同上：属于侦察情报）。
	for i := range nodes {
		if !nodes[i].Self {
			nodes[i].URL = ""
		}
	}
	return map[string]any{
		"online":  s.o.Peers.Online(),
		"sharing": s.o.Peers.Sharing(),
		"self":    s.nodeName(),
		"nodes":   nodes,
	}
}

// handlePeerProbe 是本机专用的「这对端到底能不能放歌」体检：先看快照在不在，
// 再照浏览器/反代会走的路径真取 1KB 音频。哪一段断了（连不上 / 读接口被拒 /
// 拒绝 Range / 403）在设置页一眼可见，不用猜。
func (s *Server) handlePeerProbe(w http.ResponseWriter, r *http.Request) {
	if s.o.Peers == nil {
		writeJSON(w, http.StatusOK, map[string]any{"peers": []any{}})
		return
	}
	list := s.o.Peers.Probe(r.Context())
	local := isLocal(r)
	for i := range list {
		if !local {
			list[i].URL = "" // 对端地址属于侦察情报，远程访问时不回传
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": list})
}
