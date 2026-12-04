// Package playqueue 存「客户端续播队列」（v3.4.2）。
//
// 对应 Subsonic 的 getPlayQueue / savePlayQueue：客户端（Feishan、
// substreamer、Sonixd…）退出前把当前队列整份推上来，下次启动拉回去，
// 就能接着上次的位置继续放。语义上是「每账号一份、整份覆盖」，
// 所以结构简单到极致 —— 一个 owner -> 队列 的 map。
package playqueue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Queue 是一份续播队列。
type Queue struct {
	IDs      []string `json:"ids"`
	Current  string   `json:"current,omitempty"`
	Position int64    `json:"position"` // 毫秒
	Updated  int64    `json:"updated,omitempty"`
}

type file struct {
	Queues map[string]Queue `json:"queues"`
}

// Store 是队列集合。
type Store struct {
	mu   sync.Mutex
	path string
	data file
}

// New 打开（或初始化）dir 下的 playqueue.json。
func New(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "playqueue.json"), data: file{Queues: map[string]Queue{}}}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &s.data); err != nil {
			return nil, err
		}
	}
	if s.data.Queues == nil {
		s.data.Queues = map[string]Queue{}
	}
	return s, nil
}

// Save 整份覆盖某人的队列。
func (s *Store) Save(owner string, q Queue) error {
	q.Updated = time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Queues[owner] = q
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Get 取某人的队列。
func (s *Store) Get(owner string) (Queue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.data.Queues[owner]
	return q, ok
}
