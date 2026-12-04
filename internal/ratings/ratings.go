// Package ratings 存「每人对每首歌的星级」（v3.4.2）。
//
// 为什么单独一个文件而不塞进 favorites：收藏是布尔值，星级是 1-5 的整数，
// Subsonic 的 setRating 还要支持 star 与 rating 各自独立（标星不等于 5 星）。
// 混进 favorites.json 会把现有结构改得很难看，所以另开一份 ratings.json，
// 同样是「跟着缓存目录走、备份只搬一个目录」的原则。
package ratings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

type file struct {
	// Owner -> 曲目 ID -> 1..5
	Scores map[string]map[string]int `json:"scores"`
}

// Store 是星级集合。零值不可用。
type Store struct {
	mu   sync.Mutex
	path string
	data file
}

// New 打开（或初始化）dir 下的 ratings.json。
func New(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "ratings.json"), data: file{Scores: map[string]map[string]int{}}}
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
	if s.data.Scores == nil {
		s.data.Scores = map[string]map[string]int{}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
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

// Set 打分：0 表示取消评分（Subsonic 的语义）。范围外的值截到 1..5。
func (s *Store) Set(owner, id string, score int) error {
	if score < 0 {
		score = 0
	}
	if score > 5 {
		score = 5
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.data.Scores[owner]
	if score == 0 {
		if m != nil {
			delete(m, id)
			if len(m) == 0 {
				delete(s.data.Scores, owner)
			}
		}
		return s.saveLocked()
	}
	if m == nil {
		m = map[string]int{}
		s.data.Scores[owner] = m
	}
	m[id] = score
	return s.saveLocked()
}

// Get 取一个人对一首歌的星级，没打过返回 0。
func (s *Store) Get(owner, id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.data.Scores[owner]; m != nil {
		return m[id]
	}
	return 0
}

// All 返回某人的全部评分（副本），给 getStarred/getAlbumList 之类按星级筛选用。
func (s *Store) All(owner string) map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for k, v := range s.data.Scores[owner] {
		out[k] = v
	}
	return out
}
