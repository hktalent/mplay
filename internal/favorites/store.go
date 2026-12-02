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

// List 返回按收藏时间倒序的副本。
func (s *Store) List() []Item {
	s.mu.RLock()
	out := make([]Item, len(s.items))
	copy(out, s.items)
	s.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].AddedAt > out[j].AddedAt })
	return out
}

// Has 判断是否已收藏。
func (s *Store) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, it := range s.items {
		if it.ID == id {
			return true
		}
	}
	return false
}

// Add 收藏一首；已存在则更新元信息（不重复插入）。返回是否为新增。
func (s *Store) Add(it Item) (bool, error) {
	it.ID = strings.TrimSpace(it.ID)
	if it.ID == "" {
		return false, errors.New("收藏条目缺少 id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == it.ID {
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

// Remove 取消收藏；不存在时返回 ErrNotFound。
var ErrNotFound = errors.New("这首不在收藏里")

func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == id {
			s.items = append(s.items[:i], s.items[i+1:]...)
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

// Count 返回收藏数量。
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.items)
}
