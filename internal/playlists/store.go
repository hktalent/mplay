// Package playlists 是 mplay 的播放列表存储：纯 JSON 文件，放在缓存目录里，
// 不碰用户的音频文件，也不依赖数据库。
//
// 设计取舍：
//   - 列表只存「条目快照」（id + 歌名/歌手/时长）。曲库重新扫描后 id 可能变，
//     快照还在，界面照样能显示一行「不在当前曲库」，而不是整首凭空消失；
//   - 写入走临时文件 + Rename，进程被杀不会留下半个坏文件；
//   - 并发由 Store 自己的互斥锁串行化，HTTP 层不需要再管。
package playlists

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

// Track 是列表里的一首歌。ID 可能因为曲库变化而失效（此时 Playable=false）。
type Track struct {
	ID       string  `json:"id,omitempty"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist,omitempty"`
	Album    string  `json:"album,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Path     string  `json:"path,omitempty"`
	// Playable 只在响应里出现：表示这个 id 现在还在曲库里，能直接播。
	Playable *bool `json:"playable,omitempty"`
}

// Playlist 是一张列表。
type Playlist struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Source    string  `json:"source,omitempty"` // manual | music | m3u | xml
	Tracks    []Track `json:"tracks"`
	CreatedAt int64   `json:"createdAt"`
	UpdatedAt int64   `json:"updatedAt"`
	// Owner 是创建者（v3.4.0）。空串表示单人模式下的「本机」。
	Owner string `json:"owner,omitempty"`
}

// ErrNotFound 表示列表不存在。
var ErrNotFound = errors.New("播放列表不存在")

type fileShape struct {
	Playlists []Playlist `json:"playlists"`
}

// Store 是列表集合。零值不可用，请用 New。
type Store struct {
	mu   sync.RWMutex
	path string
	list []Playlist
}

// New 打开（或初始化）目录 dir 下的 playlists.json。
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("没有缓存目录，无法保存播放列表")
	}
	s := &Store{path: filepath.Join(dir, "playlists.json")}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Path 返回底层文件路径（调试与测试用）。
func (s *Store) Path() string { return s.path }

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("读取播放列表失败: %w", err)
	}
	var f fileShape
	if err := json.Unmarshal(b, &f); err != nil {
		// 坏文件不阻塞启动：备份一份再当空库，用户的歌不在这里，丢了也只是列表。
		_ = os.WriteFile(s.path+".broken", b, 0o644)
		return nil
	}
	s.list = f.Playlists
	for i := range s.list {
		if s.list[i].Tracks == nil {
			s.list[i].Tracks = []Track{}
		}
	}
	return nil
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(fileShape{Playlists: s.list}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func newID() string {
	return fmt.Sprintf("pl_%d", time.Now().UnixNano())
}

// List 返回全部列表的副本（按创建时间倒序：新建的在最前面）。
func (s *Store) List() []Playlist {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Playlist, len(s.list))
	for i := range s.list {
		out[i] = clonePlaylist(s.list[i])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// ListFor 返回某账号可见的列表：自己的，以及单人模式下没有归属的历史列表。
func (s *Store) ListFor(owner string) []Playlist {
	s.mu.RLock()
	tmp := make([]Playlist, 0, len(s.list))
	for _, p := range s.list {
		if owner == "" || p.Owner == owner {
			tmp = append(tmp, p)
		}
	}
	s.mu.RUnlock()
	out := make([]Playlist, len(tmp))
	for i := range tmp {
		out[i] = clonePlaylist(tmp[i])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// OwnedBy 判断这张列表是否属于 owner（owner 为空表示单人模式，全部可见）。
func (s *Store) OwnedBy(id, owner string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.list {
		if p.ID == id {
			return owner == "" || p.Owner == owner
		}
	}
	return false
}

// CreateFor 为某个账号新建空列表。
func (s *Store) CreateFor(owner, name string) (Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "新建列表"
	}
	now := time.Now().Unix()
	p := Playlist{ID: newID(), Name: name, Source: "manual", Tracks: []Track{}, CreatedAt: now, UpdatedAt: now, Owner: owner}
	s.mu.Lock()
	s.list = append(s.list, p)
	err := s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		return Playlist{}, err
	}
	return p, nil
}

// AssignOwnerless 把历史列表划给某个账号（开启多用户时调用一次）。
func (s *Store) AssignOwnerless(owner string) (int, error) {
	if owner == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := range s.list {
		if s.list[i].Owner == "" {
			s.list[i].Owner = owner
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, s.saveLocked()
}

// Get 按 id 取一张列表。
func (s *Store) Get(id string) (Playlist, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.list {
		if s.list[i].ID == id {
			return clonePlaylist(s.list[i]), true
		}
	}
	return Playlist{}, false
}

func clonePlaylist(p Playlist) Playlist {
	cp := p
	cp.Tracks = make([]Track, len(p.Tracks))
	copy(cp.Tracks, p.Tracks)
	return cp
}

// Create 新建一张空列表。名字为空时给一个默认名。
func (s *Store) Create(name string) (Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "新建列表"
	}
	now := time.Now().Unix()
	p := Playlist{ID: newID(), Name: name, Source: "manual", Tracks: []Track{}, CreatedAt: now, UpdatedAt: now}
	s.mu.Lock()
	s.list = append(s.list, p)
	err := s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		return Playlist{}, err
	}
	return p, nil
}

// Rename 改名字。
func (s *Store) Rename(id, name string) (Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Playlist{}, errors.New("列表名不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			s.list[i].Name = name
			s.list[i].UpdatedAt = time.Now().Unix()
			if err := s.saveLocked(); err != nil {
				return Playlist{}, err
			}
			return clonePlaylist(s.list[i]), nil
		}
	}
	return Playlist{}, ErrNotFound
}

// Delete 删除一张列表。
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id {
			s.list = append(s.list[:i], s.list[i+1:]...)
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

// AddTracks 往列表尾部追加，已在列表里的（同 id，或同歌名+歌手）跳过。
// 返回实际新增条数与更新后的列表。
func (s *Store) AddTracks(id string, tracks []Track) (int, Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		pl := &s.list[i]
		added := 0
		for _, t := range tracks {
			t = normalizeTrack(t)
			if t.Title == "" {
				continue
			}
			if hasTrack(pl.Tracks, t) {
				continue
			}
			pl.Tracks = append(pl.Tracks, t)
			added++
		}
		if added > 0 {
			pl.UpdatedAt = time.Now().Unix()
			if err := s.saveLocked(); err != nil {
				return 0, Playlist{}, err
			}
		}
		return added, clonePlaylist(*pl), nil
	}
	return 0, Playlist{}, ErrNotFound
}

func normalizeTrack(t Track) Track {
	t.ID = strings.TrimSpace(t.ID)
	t.Title = strings.TrimSpace(t.Title)
	t.Artist = strings.TrimSpace(t.Artist)
	t.Album = strings.TrimSpace(t.Album)
	t.Path = strings.TrimSpace(t.Path)
	t.Playable = nil
	return t
}

func hasTrack(list []Track, t Track) bool {
	for _, x := range list {
		if t.ID != "" && x.ID == t.ID {
			return true
		}
		// 同一个 id 之外还比对「歌名+歌手」：导入来的快照没有 id，重新加同一首
		// 时不能变成两行。
		if sameSong(x, t) {
			return true
		}
	}
	return false
}

func sameSong(a, b Track) bool {
	return strings.EqualFold(strings.TrimSpace(a.Title), strings.TrimSpace(b.Title)) &&
		strings.EqualFold(strings.TrimSpace(a.Artist), strings.TrimSpace(b.Artist))
}

// RemoveTrack 从列表里去掉一首（按 id；没有 id 时按歌名+歌手）。
func (s *Store) RemoveTrack(id, trackID string) (Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		pl := &s.list[i]
		kept := pl.Tracks[:0]
		removed := false
		for _, t := range pl.Tracks {
			if t.ID == trackID {
				removed = true
				continue
			}
			kept = append(kept, t)
		}
		if !removed {
			return Playlist{}, ErrNotFound
		}
		pl.Tracks = kept
		pl.UpdatedAt = time.Now().Unix()
		if err := s.saveLocked(); err != nil {
			return Playlist{}, err
		}
		return clonePlaylist(*pl), nil
	}
	return Playlist{}, ErrNotFound
}

// Move 把一首歌在列表内上移/下移一格（dir=-1 上移，+1 下移）。
func (s *Store) Move(id, trackID string, dir int) (Playlist, error) {
	if dir == 0 {
		return Playlist{}, errors.New("dir 不能为 0")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		pl := &s.list[i]
		idx := -1
		for j := range pl.Tracks {
			if pl.Tracks[j].ID == trackID {
				idx = j
				break
			}
		}
		if idx < 0 {
			return Playlist{}, ErrNotFound
		}
		nj := idx + dir
		if nj < 0 || nj >= len(pl.Tracks) {
			return clonePlaylist(*pl), nil
		}
		pl.Tracks[idx], pl.Tracks[nj] = pl.Tracks[nj], pl.Tracks[idx]
		pl.UpdatedAt = time.Now().Unix()
		if err := s.saveLocked(); err != nil {
			return Playlist{}, err
		}
		return clonePlaylist(*pl), nil
	}
	return Playlist{}, ErrNotFound
}

// SetTracks 整体替换列表内容（导入与拖拽排序的兜底入口）。
func (s *Store) SetTracks(id string, tracks []Track) (Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id {
			continue
		}
		pl := &s.list[i]
		pl.Tracks = make([]Track, 0, len(tracks))
		for _, t := range tracks {
			t = normalizeTrack(t)
			if t.Title == "" {
				continue
			}
			pl.Tracks = append(pl.Tracks, t)
		}
		pl.UpdatedAt = time.Now().Unix()
		if err := s.saveLocked(); err != nil {
			return Playlist{}, err
		}
		return clonePlaylist(*pl), nil
	}
	return Playlist{}, ErrNotFound
}

// CreateWith 新建带曲目的列表（导入用）。同名的「导入列表」会覆盖而不是重复堆。
func (s *Store) CreateWith(name, source string, tracks []Track) (Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "导入列表"
	}
	return s.UpsertByName(name, source, tracks)
}

// UpsertByName 按名字找到就整体替换，找不到就新建。
func (s *Store) UpsertByName(name, source string, tracks []Track) (Playlist, error) {
	return s.UpsertByNameFor("", name, source, tracks)
}

// UpsertByNameFor 是带归属的 UpsertByName（v3.4.0）：导入的列表归当前账号。
// 同名判断也按「同账号」范围，两个人都有一张「周杰伦」互不覆盖。
func (s *Store) UpsertByNameFor(owner, name, source string, tracks []Track) (Playlist, error) {
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	clean := make([]Track, 0, len(tracks))
	for _, t := range tracks {
		t = normalizeTrack(t)
		if t.Title == "" {
			continue
		}
		clean = append(clean, t)
	}
	for i := range s.list {
		if s.list[i].Name == name && s.list[i].Owner == owner {
			s.list[i].Tracks = clean
			s.list[i].Source = source
			s.list[i].UpdatedAt = now
			if err := s.saveLocked(); err != nil {
				return Playlist{}, err
			}
			return clonePlaylist(s.list[i]), nil
		}
	}
	p := Playlist{ID: newID(), Name: name, Source: source, Tracks: clean, CreatedAt: now, UpdatedAt: now, Owner: owner}
	s.list = append(s.list, p)
	if err := s.saveLocked(); err != nil {
		return Playlist{}, err
	}
	return p, nil
}
