package server

import (
	"net/http"
	"strings"
	"sync"
	"time"
)

// presenceTTL 是「还在听」的有效期。前端每 15 秒报一次心跳，三轮没来就当离线，
// 这样关掉页面 / 断网的人不会永远挂在人数里。
const presenceTTL = 45 * time.Second

// Listeners 统计每首歌正在被几台设备播放。
//
// 只按「这个实例」统计：它记录的是连到这台 mplay 的客户端，不是全网播放量。
// 跨实例的在线台数另有 swarm 那一套（v1.8.0），两者互不影响。
type Listeners struct {
	mu      sync.Mutex
	byTrack map[string]map[string]int64 // trackID -> clientID -> last seen (unix nano)
	clients map[string]int64
	now     func() time.Time
}

func NewListeners() *Listeners {
	return &Listeners{
		byTrack: map[string]map[string]int64{},
		clients: map[string]int64{},
		now:     time.Now,
	}
}

func (l *Listeners) pruneLocked(now time.Time) {
	cut := now.Add(-presenceTTL).UnixNano()
	for id, m := range l.byTrack {
		for c, ts := range m {
			if ts < cut {
				delete(m, c)
			}
		}
		if len(m) == 0 {
			delete(l.byTrack, id)
		}
	}
	for c, ts := range l.clients {
		if ts < cut {
			delete(l.clients, c)
		}
	}
}

// Touch 记下「这台客户端在放这首」，返回这首的人数与全站在听人数。
// stop=true 表示暂停/切歌，主动把这条记录去掉，人数立刻下降而不是等 45 秒。
func (l *Listeners) Touch(trackID, clientID string, stop bool) (count, total int) {
	trackID = strings.TrimSpace(trackID)
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		clientID = "anon"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.pruneLocked(now)

	if trackID != "" {
		m := l.byTrack[trackID]
		if stop {
			if m != nil {
				delete(m, clientID)
				if len(m) == 0 {
					delete(l.byTrack, trackID)
				}
			}
		} else {
			if m == nil {
				m = map[string]int64{}
				l.byTrack[trackID] = m
			}
			m[clientID] = now.UnixNano()
			l.clients[clientID] = now.UnixNano()
		}
	}
	return len(l.byTrack[trackID]), len(l.clients)
}

// Counts 返回所有「有人听」的歌及其人数。
func (l *Listeners) Counts() map[string]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(l.now())
	out := make(map[string]int, len(l.byTrack))
	for id, m := range l.byTrack {
		if len(m) > 0 {
			out[id] = len(m)
		}
	}
	return out
}

// Total 返回全站在听人数。
func (l *Listeners) Total() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(l.now())
	return len(l.clients)
}

func (s *Server) handleListen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Client string `json:"cid"`
		Stop   bool   `json:"stop"`
	}
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	n, total := s.listeners.Touch(body.ID, body.Client, body.Stop)
	writeJSON(w, http.StatusOK, map[string]any{
		"id": body.ID, "count": n, "total": total, "playing": !body.Stop,
		"counts": s.listeners.Counts(),
	})
}

func (s *Server) handleListeners(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"counts": s.listeners.Counts(),
		"total":  s.listeners.Total(),
	})
}
