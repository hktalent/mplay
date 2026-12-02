package server

import (
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// chatTTL 是「聊天还开着」的有效期。前端每 15 秒报一次心跳，60 秒没心跳
// 就当作聊天窗口已关闭；它只影响这台实例上的同曲听众。
const chatTTL = 60 * time.Second

// remoteChatTTL 是跨实例聊天状态的有效期。每台实例每 15 秒把自己的本地人数
// 重新广播一次，75 秒没再收到就当作那台机器已退出，避免远端掉线后人数一直挂着。
const remoteChatTTL = 75 * time.Second

// chatWireTTL 是 P2P 转发跳数：本机变更发一跳，收到的实例再转给它的对端。
// 每一跳递减，既能让 A→B→C 的链路上也看到状态，又不会在对等网里无限回环。
const chatWireTTL = 3

// ChatState 是一首歌当前的聊天状态快照，直接通过 WebSocket 广播。
type ChatState struct {
	TrackID string `json:"trackId"`
	Count   int    `json:"count"`
	At      int64  `json:"at"`
}

// ChatPresence 记录「哪台客户端正在为哪首歌开着聊天」。
// 一个客户端同一时间只属于一首歌：切歌时旧歌的状态会被主动清掉。
type ChatPresence struct {
	mu      sync.Mutex
	byTrack map[string]map[string]int64 // trackID -> clientID -> last seen (unix nano)
	now     func() time.Time

	// remote 是别的实例报来的人数：origin -> trackID -> 状态。按 origin 去重，
	// 这样 A→B→C 转告的同一份人数不会被加两次。
	remoteMu sync.Mutex
	remote   map[string]map[string]remoteChat
}

type remoteChat struct {
	Count int
	At    int64 // 本机最后一次收到这份状态的 unix nano
}

func NewChatPresence() *ChatPresence {
	return &ChatPresence{
		byTrack: map[string]map[string]int64{},
		remote:  map[string]map[string]remoteChat{},
		now:     time.Now,
	}
}

func (c *ChatPresence) pruneRemoteLocked(now time.Time) {
	cut := now.Add(-remoteChatTTL).UnixNano()
	for origin, tracks := range c.remote {
		for track, st := range tracks {
			if st.At < cut {
				delete(tracks, track)
			}
		}
		if len(tracks) == 0 {
			delete(c.remote, origin)
		}
	}
}

// ApplyRemote 接收一台对端报来的人数，返回「本机可见总数是否变化」。
// count=0 表示那台机器上这首歌的聊天已经结束。
func (c *ChatPresence) ApplyRemote(origin, trackID string, count int) bool {
	origin = cleanChatID(origin, 64)
	trackID = cleanChatID(trackID, 512)
	if origin == "" || trackID == "" {
		return false
	}
	if count < 0 {
		count = 0
	}
	if count > 1000 {
		count = 1000
	}

	c.remoteMu.Lock()
	defer c.remoteMu.Unlock()
	now := c.now()
	c.pruneRemoteLocked(now)
	tracks := c.remote[origin]
	old := 0
	if tracks != nil {
		if st, ok := tracks[trackID]; ok {
			old = st.Count
		}
	}
	if count == 0 {
		if tracks != nil {
			delete(tracks, trackID)
			if len(tracks) == 0 {
				delete(c.remote, origin)
			}
		}
	} else {
		if tracks == nil {
			tracks = map[string]remoteChat{}
			c.remote[origin] = tracks
		}
		tracks[trackID] = remoteChat{Count: count, At: now.UnixNano()}
	}
	return old != count
}

func (c *ChatPresence) remoteCount(trackID string) int {
	c.remoteMu.Lock()
	defer c.remoteMu.Unlock()
	c.pruneRemoteLocked(c.now())
	n := 0
	for _, tracks := range c.remote {
		if st, ok := tracks[trackID]; ok {
			n += st.Count
		}
	}
	return n
}

func (c *ChatPresence) remoteCounts() map[string]int {
	c.remoteMu.Lock()
	defer c.remoteMu.Unlock()
	c.pruneRemoteLocked(c.now())
	out := map[string]int{}
	for _, tracks := range c.remote {
		for track, st := range tracks {
			out[track] += st.Count
		}
	}
	return out
}

// SweepRemote 清掉超时的对端状态，并返回远端人数发生变化的歌曲，
// 让浏览器不必等到下一次查询才发现「那台机器已经退出了」。
func (c *ChatPresence) SweepRemote() []ChatState {
	c.remoteMu.Lock()
	defer c.remoteMu.Unlock()
	before := map[string]int{}
	for _, tracks := range c.remote {
		for track, st := range tracks {
			before[track] += st.Count
		}
	}
	c.pruneRemoteLocked(c.now())
	after := map[string]int{}
	for _, tracks := range c.remote {
		for track, st := range tracks {
			after[track] += st.Count
		}
	}
	changed := map[string]bool{}
	for track, n := range before {
		if after[track] != n {
			changed[track] = true
		}
	}
	for track, n := range after {
		if before[track] != n {
			changed[track] = true
		}
	}
	out := make([]ChatState, 0, len(changed))
	for track := range changed {
		out = append(out, ChatState{TrackID: track, Count: 0, At: c.now().UnixMilli()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TrackID < out[j].TrackID })
	return out
}

// Total 返回本地 + 所有已知对端的聊天人数。
func (c *ChatPresence) Total(trackID string) int {
	trackID = cleanChatID(trackID, 512)
	c.mu.Lock()
	c.pruneLocked(c.now())
	n := len(c.byTrack[trackID])
	c.mu.Unlock()
	return n + c.remoteCount(trackID)
}

// LocalStates 返回本机自己的聊天人数快照，用于定期向对端广播续期。
func (c *ChatPresence) LocalStates() []ChatState {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(c.now())
	out := make([]ChatState, 0, len(c.byTrack))
	for track, m := range c.byTrack {
		if len(m) > 0 {
			out = append(out, ChatState{TrackID: track, Count: len(m), At: c.now().UnixMilli()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TrackID < out[j].TrackID })
	return out
}

func cleanChatID(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max]
	}
	return s
}

func (c *ChatPresence) pruneLocked(now time.Time) {
	cut := now.Add(-chatTTL).UnixNano()
	for track, m := range c.byTrack {
		for client, ts := range m {
			if ts < cut {
				delete(m, client)
			}
		}
		if len(m) == 0 {
			delete(c.byTrack, track)
		}
	}
}

func (c *ChatPresence) statesLocked(changed map[string]bool) []ChatState {
	out := make([]ChatState, 0, len(changed))
	for track := range changed {
		n := 0
		if m := c.byTrack[track]; m != nil {
			n = len(m)
		}
		out = append(out, ChatState{TrackID: track, Count: n, At: c.now().UnixMilli()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TrackID < out[j].TrackID })
	return out
}

// Set 更新一台客户端的聊天状态，返回计数发生变化的歌曲。
// active=true 且换歌时，会同时返回旧歌和新歌两份状态。
func (c *ChatPresence) Set(trackID, clientID string, active bool) []ChatState {
	trackID = cleanChatID(trackID, 512)
	clientID = cleanChatID(clientID, 64)
	if clientID == "" {
		clientID = "anon"
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.pruneLocked(now)
	changed := map[string]bool{}

	if active && trackID != "" {
		// 一个客户端只保留一首歌的聊天状态，避免切歌后旧状态继续挂名。
		for oldTrack, m := range c.byTrack {
			if oldTrack == trackID {
				continue
			}
			if _, ok := m[clientID]; ok {
				delete(m, clientID)
				changed[oldTrack] = true
				if len(m) == 0 {
					delete(c.byTrack, oldTrack)
				}
			}
		}
		m := c.byTrack[trackID]
		if m == nil {
			m = map[string]int64{}
			c.byTrack[trackID] = m
		}
		if _, ok := m[clientID]; !ok {
			changed[trackID] = true
		}
		m[clientID] = now.UnixNano()
	} else {
		targets := []string{trackID}
		if trackID == "" {
			targets = nil
			for track := range c.byTrack {
				targets = append(targets, track)
			}
		}
		for _, track := range targets {
			m := c.byTrack[track]
			if m == nil {
				continue
			}
			if _, ok := m[clientID]; ok {
				delete(m, clientID)
				changed[track] = true
			}
			if len(m) == 0 {
				delete(c.byTrack, track)
			}
		}
	}
	return c.statesLocked(changed)
}

// Sweep 清掉过期聊天并返回计数发生变化的歌曲，供后台定时广播。
func (c *ChatPresence) Sweep() []ChatState {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	changed := map[string]bool{}
	for track, m := range c.byTrack {
		before := len(m)
		cut := now.Add(-chatTTL).UnixNano()
		for client, ts := range m {
			if ts < cut {
				delete(m, client)
			}
		}
		if len(m) == 0 {
			delete(c.byTrack, track)
		}
		if len(m) != before {
			changed[track] = true
		}
	}
	return c.statesLocked(changed)
}

// Status 返回某首歌的聊天人数与该客户端自己是否在聊天。
func (c *ChatPresence) Status(trackID, clientID string) (count int, self bool) {
	trackID = cleanChatID(trackID, 512)
	clientID = cleanChatID(clientID, 64)
	c.mu.Lock()
	c.pruneLocked(c.now())
	local, self := 0, false
	if m := c.byTrack[trackID]; m != nil {
		local = len(m)
		_, self = m[clientID]
	}
	c.mu.Unlock()
	return local + c.remoteCount(trackID), self
}

// Counts 返回所有正在聊天的歌曲及人数，给曲库列表做徽标。
func (c *ChatPresence) Counts() map[string]int {
	c.mu.Lock()
	c.pruneLocked(c.now())
	out := make(map[string]int, len(c.byTrack))
	for track, m := range c.byTrack {
		if len(m) > 0 {
			out[track] = len(m)
		}
	}
	c.mu.Unlock()
	for track, n := range c.remoteCounts() {
		out[track] += n
	}
	return out
}

func (s *Server) watchInfo() map[string]any {
	out := map[string]any{"enabled": false, "roots": 0, "directories": 0, "debounceMs": 900}
	if s.o.Lib == nil {
		return out
	}
	st := s.o.Lib.WatchStatus()
	out["enabled"], out["roots"] = st.Enabled, st.Roots
	out["directories"], out["debounceMs"] = st.Directories, st.DebounceMS
	return out
}

func (s *Server) chatCounts() map[string]int {
	if s.chat == nil {
		return map[string]int{}
	}
	return s.chat.Counts()
}

func (s *Server) chatBroadcast(states []ChatState) {
	for _, st := range states {
		st.Count = s.chat.Total(st.TrackID)
		s.events.broadcast("chat-state", st)
	}
}

// chatWire 是跨实例广播的一帧：Origin 用来去重，TTL 用来限制转发跳数。
type chatWire struct {
	Origin  string `json:"origin"`
	TrackID string `json:"trackId"`
	Count   int    `json:"count"`
	At      int64  `json:"at"`
	TTL     int    `json:"ttl,omitempty"`
}

func (s *Server) chatPublishStates(states []ChatState, ttl int) {
	if s.o.Peers == nil {
		return
	}
	origin := s.nodeID()
	if origin == "" {
		return
	}
	for _, st := range states {
		if st.TrackID == "" {
			continue
		}
		if ttl <= 0 {
			ttl = 1
		}
		s.o.Peers.PublishChat(chatWire{
			Origin: origin, TrackID: st.TrackID, Count: st.Count,
			At: time.Now().UnixMilli(), TTL: ttl,
		})
	}
}

func (s *Server) chatSweeper() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for range t.C {
		states := append(s.chat.Sweep(), s.chat.SweepRemote()...)
		if len(states) > 0 {
			s.chatBroadcast(states)
		}
		// 除了人数变化时的即时广播，每 15 秒把所有本地人数再报一次，
		// 让对端的 remoteChatTTL 能持续续期。
		s.chatPublishStates(s.chat.LocalStates(), chatWireTTL)
	}
}

func (s *Server) handleChatStatus(w http.ResponseWriter, r *http.Request) {
	track := r.URL.Query().Get("track")
	cid := r.URL.Query().Get("cid")
	count, self := s.chat.Status(track, cid)
	writeJSON(w, http.StatusOK, map[string]any{
		"trackId": track, "count": count, "self": self, "at": time.Now().UnixMilli(),
	})
}

func (s *Server) handleChatSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrackID string `json:"trackId"`
		Client  string `json:"cid"`
		Active  bool   `json:"active"`
	}
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	states := s.chat.Set(body.TrackID, body.Client, body.Active)
	s.chatBroadcast(states)
	s.chatPublishStates(states, chatWireTTL)
	count, self := s.chat.Status(body.TrackID, body.Client)
	writeJSON(w, http.StatusOK, map[string]any{
		"trackId": body.TrackID, "count": count, "self": self, "active": body.Active,
	})
}

// handlePeerChat 接收对端广播来的聊天人数：只更新远端状态并向本机浏览器
// 推一次合并后的人数，然后按 TTL 继续转给下一跳。
func (s *Server) handlePeerChat(w http.ResponseWriter, r *http.Request) {
	var msg chatWire
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	if err := dec.Decode(&msg); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "聊天状态必须是 JSON"})
		return
	}
	msg.Origin = cleanChatID(msg.Origin, 64)
	msg.TrackID = cleanChatID(msg.TrackID, 512)
	if msg.Origin == "" || msg.TrackID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 origin 或 trackId"})
		return
	}
	// 自己的状态可能绕一圈转回来；本机 LocalStates 才是准的，别重复计。
	if msg.Origin == s.nodeID() {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if changed := s.chat.ApplyRemote(msg.Origin, msg.TrackID, msg.Count); changed {
		s.events.broadcast("chat-state", ChatState{
			TrackID: msg.TrackID, Count: s.chat.Total(msg.TrackID), At: time.Now().UnixMilli(),
		})
	}
	if msg.TTL > 1 && s.o.Peers != nil {
		msg.TTL--
		s.o.Peers.PublishChat(msg)
	}
	w.WriteHeader(http.StatusNoContent)
}
