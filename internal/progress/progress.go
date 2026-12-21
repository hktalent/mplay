// Package progress 记录「每个账号听每首歌听到哪了」（v3.4.0）。
//
// 为什么单独一个包：收藏是「我喜欢」，进度是「我没听完」，两者的生命周期
// 完全不同（取消收藏不该丢掉进度，清空进度也不该丢收藏）。数据量也不一样：
// 进度会随听歌次数线性增长，必须按账号做上限回收。
//
// 存储：<cache>/progress.json，结构是 user -> track -> record。单人模式
// （没有账号）用 "local" 作为伪账号，行为和以前「只有一个播放器」一致。
package progress

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// localUser 是单人模式下的伪账号 key。
const localUser = "local"

// MaxPerUser 是每个账号保留的进度条数上限，超出按最久没听的先扔。
const MaxPerUser = 600

// Record 是一首歌的收听状态。
type Record struct {
	TrackID string  `json:"id"`
	Pos     float64 `json:"pos"` // 秒
	Dur     float64 `json:"dur"` // 秒，0 表示未知
	At      int64   `json:"at"`  // 最后更新时间（Unix 秒）
	Plays   int     `json:"plays,omitempty"`
	// Done 表示已经听到尾声（>=95%），用来把「听完的」从「继续听」里排除。
	Done bool `json:"done,omitempty"`
}

type shape struct {
	Users map[string]map[string]*Record `json:"users"`
}

// Store 是进度集合。零值不可用，请用 New。
type Store struct {
	mu   sync.RWMutex
	path string
	data map[string]map[string]*Record
}

// New 打开（或初始化）dir/progress.json。
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("没有缓存目录，无法保存播放进度")
	}
	s := &Store{path: filepath.Join(dir, "progress.json"), data: map[string]map[string]*Record{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Path 返回底层文件路径。
func (s *Store) Path() string { return s.path }

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("读取播放进度失败: %w", err)
	}
	var f shape
	if err := json.Unmarshal(b, &f); err != nil {
		_ = os.Rename(s.path, s.path+".bad")
		return nil
	}
	if f.Users != nil {
		s.data = f.Users
	}
	return nil
}

func (s *Store) saveLocked() error {
	b, err := json.Marshal(shape{Users: s.data})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func key(userID string) string {
	if userID == "" {
		return localUser
	}
	return userID
}

func (s *Store) bucket(userID string) map[string]*Record {
	k := key(userID)
	m := s.data[k]
	if m == nil {
		m = map[string]*Record{}
		s.data[k] = m
	}
	return m
}

// Save 记录一条进度。pos 小于 5 秒按「刚开始」处理，不覆盖已有的进度
// （否则刚点开一首歌就把上次听到 2:30 的位置冲掉，续播就永远不生效）。
// dur 传给 0 表示本次不知道时长，沿用旧值。
func (s *Store) Save(userID, trackID string, pos, dur float64) (*Record, error) {
	trackID = trim(trackID)
	if trackID == "" {
		return nil, errors.New("缺少曲目 id")
	}
	if pos < 0 {
		pos = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.bucket(userID)
	old := m[trackID]
	r := &Record{TrackID: trackID, At: time.Now().Unix()}
	if old != nil {
		*r = *old
		r.At = time.Now().Unix()
	}
	if dur > 0 {
		r.Dur = dur
	}
	// 只有在「比旧位置前进」或「明显后退（用户拖动）」时才更新，避免
	// 播放器初始化时的 0 秒心跳把进度清零。
	switch {
	case old == nil:
		r.Pos = pos
	case pos < 5:
		// 刚开始播放：旧进度还没走完，保留旧位置（除非旧位置也在开头）。
		if old.Pos < 5 {
			r.Pos = pos
		}
	case pos > old.Pos+0.5 || pos < old.Pos-5:
		r.Pos = pos
	}
	if r.Dur > 0 {
		r.Done = r.Pos >= r.Dur*0.95
	}
	m[trackID] = r
	s.evictLocked(m)
	if err := s.saveLocked(); err != nil {
		return r, err
	}
	return r, nil
}

// Played 把「播放次数 +1」并更新时间（开始播放时调用一次）。
func (s *Store) Played(userID, trackID string) (*Record, error) {
	trackID = trim(trackID)
	if trackID == "" {
		return nil, errors.New("缺少曲目 id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.bucket(userID)
	r := m[trackID]
	if r == nil {
		r = &Record{TrackID: trackID}
		m[trackID] = r
	}
	r.Plays++
	r.At = time.Now().Unix()
	r.Done = false
	s.evictLocked(m)
	if err := s.saveLocked(); err != nil {
		return r, err
	}
	return r, nil
}

func (s *Store) evictLocked(m map[string]*Record) {
	if len(m) <= MaxPerUser {
		return
	}
	type pair struct {
		id string
		at int64
	}
	list := make([]pair, 0, len(m))
	for id, r := range m {
		list = append(list, pair{id: id, at: r.At})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].at < list[j].at })
	for i := 0; i < len(m)-MaxPerUser && i < len(list); i++ {
		delete(m, list[i].id)
	}
}

// Get 取一首的进度。
func (s *Store) Get(userID, trackID string) (Record, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.data[key(userID)]
	if m == nil {
		return Record{}, false
	}
	r, ok := m[trim(trackID)]
	if !ok || r == nil {
		return Record{}, false
	}
	return *r, true
}

// Recent 返回最近播放（按时间倒序）。
// onlyUnfinished=true 时只返回没听完、且播过一段（>5s）的，用于「继续收听」。
func (s *Store) Recent(userID string, limit int, onlyUnfinished bool) []Record {
	s.mu.RLock()
	m := s.data[key(userID)]
	out := make([]Record, 0, len(m))
	for _, r := range m {
		if r == nil {
			continue
		}
		if onlyUnfinished && (r.Done || r.Pos < 5) {
			continue
		}
		out = append(out, *r)
	}
	s.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Count 返回某账号的记录数。
// PlaysFor 批量取某账号若干曲目的播放次数，只用来排序、不参与写盘。
// 返回的 map 只包含确实有记录的曲目，缺的当 0 处理。
func (s *Store) PlaysFor(userID string, ids []string) map[string]int {
	out := make(map[string]int, len(ids))
	if userID == "" || len(ids) == 0 {
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.data[userID]
	if m == nil {
		return out
	}
	for _, id := range ids {
		if r := m[id]; r != nil && r.Plays > 0 {
			out[id] = r.Plays
		}
	}
	return out
}

func (s *Store) Count(userID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data[key(userID)])
}

// Clear 删掉某账号的一首（或全部，trackID 为空）。
func (s *Store) Clear(userID, trackID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(userID)
	m := s.data[k]
	if m == nil {
		return nil
	}
	if trackID == "" {
		delete(s.data, k)
	} else {
		delete(m, trim(trackID))
	}
	return s.saveLocked()
}

func trim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}
