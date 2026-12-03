// Package favorites 是「❤️ 收藏」的持久化存储（v2.0.0）。
//
// 只存一份 JSON，跟着缓存目录走；条目用稳定的字符串 ID 标识：
//   - 曲库里的歌：媒体库 ID（<hash>-<数字>）
//   - 在线歌：<source>:<key>，例如 kuwo:474678847、itunes:1440806041
//
// 设计取舍：收藏是「快照 + 引用」，不是文件副本。曲库重扫后 ID 可能失效，
// 条目照样保留在列表里（界面标「不在曲库」），用户自己决定删不删。
package favorites

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Item 是一条收藏。
type Item struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist,omitempty"`
	Album    string  `json:"album,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Cover    string  `json:"cover,omitempty"`
	Path     string  `json:"path,omitempty"`
	Source   string  `json:"source,omitempty"`
	// Stream/Page：在线歌的播放地址与来源页，酷我这类签名地址会在播放时重新解析，
	// 但 iTunes 试听、自建音源的地址是稳定的，存下来才能「收藏后随时点开」。
	Stream  string `json:"stream,omitempty"`
	Page    string `json:"page,omitempty"`
	AddedAt int64  `json:"addedAt"`
	// Owner 是收藏者（v3.4.0）：空串表示单人模式下的「本机」。
	// 多用户模式下每条收藏都带账号 id，彼此看不见、删不到对方的。
	Owner string `json:"owner,omitempty"`
}

type fileShape struct {
	Items []Item `json:"items"`
}

// Store 是收藏集合。零值不可用，请用 New。
type Store struct {
	mu    sync.RWMutex
	path  string
	items []Item
}

// New 打开（或初始化）dir/favorites.json。
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("没有缓存目录，无法保存收藏")
	}
	s := &Store{path: filepath.Join(dir, "favorites.json")}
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
		return fmt.Errorf("读取收藏失败: %w", err)
	}
	var f fileShape
	if err := json.Unmarshal(b, &f); err != nil {
		// 文件坏了不该让整个服务起不来：留一份 .bad 备份，从空列表继续。
		_ = os.Rename(s.path, s.path+".bad")
		return nil
	}
	s.items = f.Items
	return nil
}

func (s *Store) saveLocked() error {
	f := fileShape{Items: s.items}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".favorites-*.tmp")
	if err != nil {
		return err
	}
	_ = tmp.Chmod(0o644)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// owns 判断某条收藏是否属于 owner。owner 为空表示单人模式：全部可见。
func owns(it Item, owner string) bool {
	return owner == "" || it.Owner == owner
}

// ListFor 返回某账号的收藏（按收藏时间倒序）。
func (s *Store) ListFor(owner string) []Item {
	s.mu.RLock()
	out := make([]Item, 0, len(s.items))
	for _, it := range s.items {
		if owns(it, owner) {
			out = append(out, it)
		}
	}
	s.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].AddedAt > out[j].AddedAt })
	return out
}

// HasFor 判断某账号是否已收藏这首。
func (s *Store) HasFor(owner, id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, it := range s.items {
		if it.ID == id && owns(it, owner) {
			return true
		}
	}
	return false
}

// AddFor 为某账号收藏一首；已存在则更新元信息（不重复插入）。返回是否为新增。
func (s *Store) AddFor(owner string, it Item) (bool, error) {
	it.ID = strings.TrimSpace(it.ID)
	if it.ID == "" {
		return false, errors.New("收藏条目缺少 id")
	}
	it.Owner = owner
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == it.ID && s.items[i].Owner == owner {
			// 保留原始收藏时间，只刷新可能变了的元信息/路径。
			it.AddedAt = s.items[i].AddedAt
			s.items[i] = merge(s.items[i], it)
			return false, s.saveLocked()
		}
	}
	if it.AddedAt == 0 {
		it.AddedAt = time.Now().Unix()
	}
	s.items = append(s.items, it)
	return true, s.saveLocked()
}

func merge(old, next Item) Item {
	if next.Title == "" {
		next.Title = old.Title
	}
	if next.Artist == "" {
		next.Artist = old.Artist
	}
	if next.Album == "" {
		next.Album = old.Album
	}
	if next.Duration == 0 {
		next.Duration = old.Duration
	}
	if next.Cover == "" {
		next.Cover = old.Cover
	}
	if next.Path == "" {
		next.Path = old.Path
	}
	if next.Source == "" {
		next.Source = old.Source
	}
	return next
}

// ErrNotFound 表示这首不在收藏里。
var ErrNotFound = errors.New("这首不在收藏里")

// RemoveFor 取消某账号的收藏；不存在时返回 ErrNotFound。
func (s *Store) RemoveFor(owner, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == id && owns(s.items[i], owner) {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

// CountFor 返回某账号的收藏数量。
func (s *Store) CountFor(owner string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, it := range s.items {
		if owns(it, owner) {
			n++
		}
	}
	return n
}

// AssignOwnerless 把「没有归属」的历史收藏划给某个账号（开启多用户时调用一次），
// 返回被认领的条数。不这样做的话，第一个注册的人会看到空收藏，老收藏就丢了。
func (s *Store) AssignOwnerless(owner string) (int, error) {
	if owner == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := range s.items {
		if s.items[i].Owner == "" {
			s.items[i].Owner = owner
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, s.saveLocked()
}

// 下面是单人模式的便捷入口（owner="")。保留它们是为了让「没有账号」的老
// 调用点和测试完全不用改，行为与 v3.3.0 一致。
func (s *Store) List() []Item              { return s.ListFor("") }
func (s *Store) Has(id string) bool        { return s.HasFor("", id) }
func (s *Store) Add(it Item) (bool, error) { return s.AddFor("", it) }
func (s *Store) Remove(id string) error    { return s.RemoveFor("", id) }
func (s *Store) Count() int                { return s.CountFor("") }
