package server

// 曲库实时事件：扫描增删文件后直接推给浏览器，不再让前端靠 400ms 轮询猜
// 「扫描结束没有」。只用一条只读 WebSocket，消息都很小（计数 + 时间戳）。

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hktalent/mplay/internal/netguard"
)

type wsClient struct {
	conn *websocket.Conn
	send chan []byte
}

type eventHub struct {
	mu      sync.RWMutex
	clients map[*wsClient]struct{}
}

func newEventHub() *eventHub {
	return &eventHub{clients: map[*wsClient]struct{}{}}
}

func (h *eventHub) add(c *wsClient) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *eventHub) remove(c *wsClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

func (h *eventHub) count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

func (h *eventHub) broadcast(typ string, payload any) {
	data, err := json.Marshal(map[string]any{"type": typ, "payload": payload})
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		select {
		case c.send <- data:
		default: // 慢客户端直接丢这一帧，不能拖住扫描
		}
	}
}

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  512,
	WriteBufferSize: 512,
	CheckOrigin: func(r *http.Request) bool {
		return netguard.SameOrigin(r)
	},
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &wsClient{conn: conn, send: make(chan []byte, 16)}
	s.events.add(c)
	defer func() {
		s.events.remove(c)
		_ = conn.Close()
	}()

	payload := map[string]any{"version": s.o.Version, "clients": s.events.count()}
	if s.o.Lib != nil {
		payload["stats"] = s.o.Lib.Stats()
		payload["scanning"] = s.o.Lib.Scanning()
	}
	if s.chat != nil {
		payload["chats"] = s.chatCounts()
	}
	hello, _ := json.Marshal(map[string]any{"type": "hello", "payload": payload})
	c.send <- hello
	go c.writePump()
	c.readPump()
}

func (c *wsClient) writePump() {
	t := time.NewTicker(25 * time.Second)
	defer t.Stop()
	for {
		select {
		case data, ok := <-c.send:
			if !ok {
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-t.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (c *wsClient) readPump() {
	c.conn.SetReadLimit(256)
	_ = c.conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	})
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}
