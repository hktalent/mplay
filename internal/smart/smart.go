// Package smart 是「智能播放列表」：把一组规则存下来，每次打开时现算。
//
// 和 playlists 包的区别：那边存的是「哪几首歌」的快照，这边存的是「什么样的歌」。
// 曲库新增/删除了歌，智能列表自动跟着变——这也是它唯一的价值所在。
//
// 设计上刻意保持无状态：Store 只负责读写 JSON，匹配与排序是纯函数，
// 因此规则引擎可以单测，也不会把 media 包拖进来（server 层做字段映射）。
package smart

import (
	"crypto/rand"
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

// ErrNotFound 表示列表不存在（或不属于当前账号）。
var ErrNotFound = errors.New("智能列表不存在")

// Rule 是一条条件。
type Rule struct {
	// Field 取值：title/artist/album/albumArtist/year/ext/duration/size/added/
	// plays/lastPlayed/favorite/hasLyric/path
	Field string `json:"field"`
	// Op 取值：is/isNot/contains/notContains/gt/gte/lt/lte/between/in
	Op     string   `json:"op"`
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
	Min    float64  `json:"min,omitempty"`
	Max    float64  `json:"max,omitempty"`
}

// List 是一张智能列表。
type List struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Owner string `json:"owner,omitempty"`
	// Match：all（全部满足，默认）/ any（任一满足）
	Match string `json:"match,omitempty"`
	Rules []Rule `json:"rules"`
	// Sort 取值：title/artist/album/year/duration/size/added/plays/random/recent
	Sort  string `json:"sort,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Reverse 让排序反向（例如「最久没听的」）。
	Reverse   bool  `json:"reverse,omitempty"`
	CreatedAt int64 `json:"createdAt"`
	UpdatedAt int64 `json:"updatedAt"`
}

// Track 是参与匹配的一条歌（由 server 层从 media.Entry 映射而来）。
type Track struct {
	ID          string
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	Year        string
	Ext         string
	Path        string
	Duration    float64
	Size        int64
	Added       int64
	Plays       int
	LastPlayed  int64
	Favorite    bool
	HasLyric    bool
}

type fileShape struct {
	Lists []List `json:"lists"`
}

// Store 是列表集合。零值不可用，请用 New。
type Store struct {
	mu   sync.RWMutex
	path string
	list []List
}

// New 打开（或初始化）dir/smartlists.json。
func New(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "smartlists.json")}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Path() string { return s.path }

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var f fileShape
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("smartlists.json 解析失败: %w", err)
	}
	s.list = f.Lists
	return nil
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(fileShape{Lists: s.list}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ListFor 返回某个账号的列表（owner 为空表示单人模式）。
func (s *Store) ListFor(owner string) []List {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]List, 0, len(s.list))
	for _, l := range s.list {
		if l.Owner == owner {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out
}

// Get 取一张列表（校验归属）。
func (s *Store) Get(owner, id string) (List, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, l := range s.list {
		if l.ID == id && l.Owner == owner {
			return l, true
		}
	}
	return List{}, false
}

// Create 新建一张列表并返回它。
func (s *Store) Create(owner string, l List) (List, error) {
	l.Name = strings.TrimSpace(l.Name)
	if l.Name == "" {
		return List{}, errors.New("列表名不能为空")
	}
	if len(l.Rules) > 32 {
		return List{}, errors.New("条件最多 32 条")
	}
	now := time.Now().Unix()
	l.ID = newID()
	l.Owner = owner
	l.CreatedAt = now
	l.UpdatedAt = now
	normalize(&l)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, l)
	if err := s.saveLocked(); err != nil {
		return List{}, err
	}
	return l, nil
}

// Update 覆盖一张列表的规则（名字也一起）。
func (s *Store) Update(owner, id string, in List) (List, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID != id || s.list[i].Owner != owner {
			continue
		}
		in.ID = id
		in.Owner = owner
		in.CreatedAt = s.list[i].CreatedAt
		in.UpdatedAt = time.Now().Unix()
		if strings.TrimSpace(in.Name) == "" {
			in.Name = s.list[i].Name
		}
		normalize(&in)
		s.list[i] = in
		if err := s.saveLocked(); err != nil {
			return List{}, err
		}
		return in, nil
	}
	return List{}, ErrNotFound
}

// Delete 删除一张列表。
func (s *Store) Delete(owner, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].ID == id && s.list[i].Owner == owner {
			s.list = append(s.list[:i], s.list[i+1:]...)
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	const hexdig = "0123456789abcdef"
	out := make([]byte, 0, 14)
	out = append(out, 's', 'm', '-')
	for _, c := range b {
		out = append(out, hexdig[c>>4], hexdig[c&0xf])
	}
	return string(out)
}

func normalize(l *List) {
	l.Match = strings.ToLower(strings.TrimSpace(l.Match))
	if l.Match != "any" {
		l.Match = "all"
	}
	if l.Sort == "" {
		l.Sort = "title"
	}
	if l.Limit < 0 {
		l.Limit = 0
	}
	if l.Limit > 5000 {
		l.Limit = 5000
	}
	for i := range l.Rules {
		l.Rules[i].Field = strings.ToLower(strings.TrimSpace(l.Rules[i].Field))
		l.Rules[i].Op = strings.ToLower(strings.TrimSpace(l.Rules[i].Op))
		if l.Rules[i].Op == "" {
			l.Rules[i].Op = "is"
		}
	}
}

// Matches 判断一首歌是否满足整张列表的条件。
func (l List) Matches(t Track) bool {
	if len(l.Rules) == 0 {
		return true
	}
	any := strings.EqualFold(l.Match, "any")
	for _, r := range l.Rules {
		ok := r.match(t)
		if any && ok {
			return true
		}
		if !any && !ok {
			return false
		}
	}
	return !any
}

func (r Rule) match(t Track) bool {
	str, num, isNum := r.fieldOf(t)
	switch r.Op {
	case "is", "eq":
		if isNum {
			if want, err := parseNum(r.Value); err == nil {
				return num == want
			}
			// 布尔字段常写成 true/false（不是数字），落到字符串比较上。
		}
		return strings.EqualFold(strings.TrimSpace(str), strings.TrimSpace(r.Value))
	case "isNot", "ne":
		if isNum {
			if want, err := parseNum(r.Value); err == nil {
				return num != want
			}
		}
		return !strings.EqualFold(strings.TrimSpace(str), strings.TrimSpace(r.Value))
	case "contains":
		return strings.Contains(strings.ToLower(str), strings.ToLower(strings.TrimSpace(r.Value)))
	case "notContains":
		return !strings.Contains(strings.ToLower(str), strings.ToLower(strings.TrimSpace(r.Value)))
	case "gt", "gte", "lt", "lte", "between":
		if !isNum {
			return false
		}
		switch r.Op {
		case "gt":
			return num > r.Min
		case "gte":
			return num >= r.Min
		case "lt":
			return num < r.Min
		case "lte":
			return num <= r.Min
		default:
			return num >= r.Min && num <= r.Max
		}
	case "in":
		for _, v := range r.Values {
			if strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(str)) {
				return true
			}
		}
		return false
	}
	return false
}

// fieldOf 返回字段的字符串值、数值、以及这个字段是不是数值型。
func (r Rule) fieldOf(t Track) (string, float64, bool) {
	switch r.Field {
	case "title":
		return t.Title, 0, false
	case "artist":
		return t.Artist, 0, false
	case "album":
		return t.Album, 0, false
	case "albumartist", "album_artist":
		return t.AlbumArtist, 0, false
	case "year":
		return t.Year, float64(atoi(t.Year)), true
	case "ext", "suffix":
		return t.Ext, 0, false
	case "path":
		return t.Path, 0, false
	case "duration":
		return "", t.Duration, true
	case "size":
		return "", float64(t.Size), true
	case "added":
		return "", float64(t.Added), true
	case "plays":
		return "", float64(t.Plays), true
	case "lastplayed", "last_played":
		return "", float64(t.LastPlayed), true
	case "favorite", "starred":
		if t.Favorite {
			return "true", 1, true
		}
		return "false", 0, true
	case "haslyric", "lyric":
		if t.HasLyric {
			return "true", 1, true
		}
		return "false", 0, true
	}
	return "", 0, false
}

func atoi(s string) int {
	n := 0
	for _, c := range strings.TrimSpace(s) {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func parseNum(s string) (float64, error) {
	var f float64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%g", &f)
	return f, err
}

// Apply 过滤 + 排序 + 截断，返回结果。
func (l List) Apply(all []Track) []Track {
	out := make([]Track, 0, len(all))
	for _, t := range all {
		if l.Matches(t) {
			out = append(out, t)
		}
	}
	less := func(i, j int) bool { return false }
	switch l.Sort {
	case "artist":
		less = func(i, j int) bool { return strings.ToLower(out[i].Artist) < strings.ToLower(out[j].Artist) }
	case "album":
		less = func(i, j int) bool { return strings.ToLower(out[i].Album) < strings.ToLower(out[j].Album) }
	case "year":
		less = func(i, j int) bool { return atoi(out[i].Year) < atoi(out[j].Year) }
	case "duration":
		less = func(i, j int) bool { return out[i].Duration < out[j].Duration }
	case "size":
		less = func(i, j int) bool { return out[i].Size < out[j].Size }
	case "added":
		less = func(i, j int) bool { return out[i].Added < out[j].Added }
	case "plays":
		less = func(i, j int) bool { return out[i].Plays < out[j].Plays }
	case "recent":
		less = func(i, j int) bool { return out[i].LastPlayed < out[j].LastPlayed }
	case "random":
		seed := uint64(time.Now().UnixNano())
		for i := len(out) - 1; i > 0; i-- {
			seed = seed*6364136223846793005 + 1442695040888963407
			j := int(seed >> 33 % uint64(i+1))
			out[i], out[j] = out[j], out[i]
		}
		if l.Limit > 0 && len(out) > l.Limit {
			out = out[:l.Limit]
		}
		return out
	default:
		less = func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) }
	}
	sort.SliceStable(out, func(i, j int) bool {
		if l.Reverse {
			return less(j, i)
		}
		return less(i, j)
	})
	if l.Limit > 0 && len(out) > l.Limit {
		out = out[:l.Limit]
	}
	return out
}
