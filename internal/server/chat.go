package server

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// chatTTL 是「聊天还开着」的有效期。前端每 15 秒报一次心跳，60 秒没心跳
// 就当作聊天窗口已关闭；它只影响这台实例上的同曲听众。
const chatTTL = 60 * time.Second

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
}

func NewChatPresence() *ChatPresence {
	return &ChatPresence{
		byTrack: map[string]map[string]int64{},
		now:     time.Now,
	}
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
	defer c.mu.Unlock()
	c.pruneLocked(c.now())
	m := c.byTrack[trackID]
	if m == nil {
		return 0, false
	}
	_, self = m[clientID]
	return len(m), self
}

// Counts 返回所有正在聊天的歌曲及人数，给曲库列表做徽标。
func (c *ChatPresence) Counts() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(c.now())
	out := make(map[string]int, len(c.byTrack))
	for track, m := range c.byTrack {
		if len(m) > 0 {
			out[track] = len(m)
		}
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
		s.events.broadcast("chat-state", st)
	}
}

func (s *Server) chatSweeper() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for range t.C {
		if states := s.chat.Sweep(); len(states) > 0 {
			s.chatBroadcast(states)
		}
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
	count, self := s.chat.Status(body.TrackID, body.Client)
	writeJSON(w, http.StatusOK, map[string]any{
		"trackId": body.TrackID, "count": count, "self": self, "active": body.Active,
	})
}
