// insights.go 是「大家在搜」与「听歌榜」的本地统计（v3.5.0）。
//
// 两个榜单都不依赖任何平台接口，全部来自本机真实行为：
//   - 大家在搜：/api/search 每次成功（或命中缓存）都记一次关键词，按 7 天窗口计数；
//   - 听歌榜：前端开始播放时 POST /api/stats/play，按曲目累计播放次数。
//
// 数据落盘在曲库缓存目录的 insights.json，重启不丢；写入用 1.5 秒防抖，
// 连点搜索不会每次都写盘。多实例不共享这两个榜——它们表达的是「这台机器/
// 这个人在听什么」，和跨实例共享的搜索结果不是一回事。
package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	insightsFile     = "insights.json"
	trendWindow      = 7 * 24 * time.Hour
	maxTrendsKept    = 800
	maxPlaysKept     = 2000
	maxDownloadsKept = 2000
	insightsSaveMs   = 1500
)

type trendEntry struct {
	Query  string `json:"query"`
	Count  int    `json:"count"`
	LastAt int64  `json:"lastAt"`
}

type playEntry struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Source string `json:"source,omitempty"`
	Count  int    `json:"count"`
	LastAt int64  `json:"lastAt"`
}

// downloadEntry 是「下载榜」的一行。
type downloadEntry struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Key    string `json:"key,omitempty"`
	Count  int    `json:"count"`
	LastAt int64  `json:"lastAt"`
}

type insightStore struct {
	mu        sync.Mutex
	path      string
	trends    map[string]*trendEntry
	plays     map[string]*playEntry
	downloads map[string]*downloadEntry
	timer     *time.Timer
	dirty     bool
}

func newInsightStore(dir string) *insightStore {
	s := &insightStore{
		path:      filepath.Join(dir, insightsFile),
		trends:    map[string]*trendEntry{},
		plays:     map[string]*playEntry{},
		downloads: map[string]*downloadEntry{},
	}
	s.load()
	return s
}

func (s *insightStore) load() {
	if s == nil {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var f struct {
		Trends    []*trendEntry    `json:"trends"`
		Plays     []*playEntry     `json:"plays"`
		Downloads []*downloadEntry `json:"downloads"`
	}
	if json.Unmarshal(data, &f) != nil {
		return
	}
	for _, t := range f.Trends {
		if t != nil && t.Query != "" {
			s.trends[strings.ToLower(t.Query)] = t
		}
	}
	for _, p := range f.Plays {
		if p != nil && p.Key != "" {
			s.plays[p.Key] = p
		}
	}
	for _, d := range f.Downloads {
		if d != nil {
			if k := downloadKey(d.Title, d.Artist); k != "" {
				s.downloads[k] = d
			}
		}
	}
}

// markDirty 必须在持锁时调用。
func (s *insightStore) markDirty() {
	s.dirty = true
	if s.timer != nil {
		return
	}
	s.timer = time.AfterFunc(insightsSaveMs*time.Millisecond, s.flush)
}

func (s *insightStore) flush() {
	s.mu.Lock()
	if !s.dirty {
		s.timer = nil
		s.mu.Unlock()
		return
	}
	s.dirty = false
	s.timer = nil
	trends := make([]*trendEntry, 0, len(s.trends))
	for _, t := range s.trends {
		trends = append(trends, t)
	}
	plays := make([]*playEntry, 0, len(s.plays))
	for _, p := range s.plays {
		plays = append(plays, p)
	}
	downloads := make([]*downloadEntry, 0, len(s.downloads))
	for _, d := range s.downloads {
		downloads = append(downloads, d)
	}
	path := s.path
	s.mu.Unlock()

	body, err := json.MarshalIndent(struct {
		Trends    []*trendEntry    `json:"trends"`
		Plays     []*playEntry     `json:"plays"`
		Downloads []*downloadEntry `json:"downloads"`
	}{trends, plays, downloads}, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, body, 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// recordQuery 记一次搜索关键词。空词、超长词（多半是整段歌词）不入榜。
func (s *insightStore) recordQuery(q string) {
	if s == nil {
		return
	}
	q = strings.TrimSpace(q)
	if q == "" || len([]rune(q)) > 40 {
		return
	}
	k := strings.ToLower(q)
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.trends[k]
	if e == nil {
		e = &trendEntry{Query: q}
		s.trends[k] = e
	}
	e.Count++
	e.LastAt = now
	if len(s.trends) > maxTrendsKept {
		s.pruneTrendsLocked(now)
	}
	s.markDirty()
}

func (s *insightStore) pruneTrendsLocked(now int64) {
	cut := time.Now().Add(-trendWindow).Unix()
	for k, e := range s.trends {
		if e.LastAt < cut {
			delete(s.trends, k)
		}
	}
	// 还是太多就按「次数最少、最久没搜」淘汰到上限。
	if len(s.trends) <= maxTrendsKept {
		return
	}
	type kv struct {
		k string
		e *trendEntry
	}
	all := make([]kv, 0, len(s.trends))
	for k, e := range s.trends {
		all = append(all, kv{k, e})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].e.Count != all[j].e.Count {
			return all[i].e.Count < all[j].e.Count
		}
		return all[i].e.LastAt < all[j].e.LastAt
	})
	for i := 0; i < len(all)-maxTrendsKept; i++ {
		delete(s.trends, all[i].k)
	}
	_ = now
}

// Trends 返回最近 7 天搜索次数最多的关键词。
func (s *insightStore) Trends(limit int) []trendEntry {
	if s == nil {
		return nil
	}
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	cut := time.Now().Add(-trendWindow).Unix()
	s.mu.Lock()
	out := make([]trendEntry, 0, len(s.trends))
	for _, e := range s.trends {
		if e.LastAt >= cut && e.Count > 0 {
			out = append(out, *e)
		}
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].LastAt > out[j].LastAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// recordPlay 记一次播放。
func (s *insightStore) recordPlay(key, title, artist, source string) {
	if s == nil {
		return
	}
	key = strings.TrimSpace(key)
	title = strings.TrimSpace(title)
	if key == "" {
		if title == "" {
			return
		}
		key = "name:" + strings.ToLower(title) + "|" + strings.ToLower(artist)
	}
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.plays[key]
	if e == nil {
		if len(s.plays) >= maxPlaysKept {
			s.prunePlaysLocked()
		}
		e = &playEntry{Key: key}
		s.plays[key] = e
	}
	e.Count++
	e.LastAt = now
	// 保留第一次看到的写法（通常是干净的正式歌名），不要被后面的
	// 「(Live)」「(伴奏)」版本覆盖。
	if e.Title == "" && title != "" {
		e.Title = title
	}
	if e.Artist == "" && artist != "" {
		e.Artist = artist
	}
	if source != "" {
		e.Source = source
	}
	s.markDirty()
}

func (s *insightStore) prunePlaysLocked() {
	type kv struct {
		k string
		e *playEntry
	}
	all := make([]kv, 0, len(s.plays))
	for k, e := range s.plays {
		all = append(all, kv{k, e})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].e.Count != all[j].e.Count {
			return all[i].e.Count < all[j].e.Count
		}
		return all[i].e.LastAt < all[j].e.LastAt
	})
	for i := 0; i < len(all)-maxPlaysKept+100; i++ {
		delete(s.plays, all[i].k)
	}
}

// Top 返回播放次数最多的曲目。
func (s *insightStore) Top(limit int) []playEntry {
	if s == nil {
		return nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	s.mu.Lock()
	out := make([]playEntry, 0, len(s.plays))
	for _, e := range s.plays {
		if e.Count > 0 {
			out = append(out, *e)
		}
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].LastAt > out[j].LastAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// downloadKey 按「歌名+首位歌手」归并不同来源的同一首；括号里的
// Live/伴奏/版本说明和标点、空格不参与比较。
func downloadKey(title, artist string) string {
	t := normInsightText(title)
	if t == "" {
		return ""
	}
	a := strings.ToLower(strings.TrimSpace(artist))
	if i := strings.IndexAny(a, "/&、,，"); i > 0 {
		a = strings.TrimSpace(a[:i])
	}
	return t + "|" + normInsightText(a)
}

func normInsightText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '(', '（', '[', '【', '「':
			depth++
			continue
		case ')', '）', ']', '】', '」':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// recordDownload 记一次成功入库（含后台自动缓存），用于「下载榜」。
func (s *insightStore) recordDownload(title, artist, key string) {
	if s == nil {
		return
	}
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	k := downloadKey(title, artist)
	if k == "" {
		return
	}
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.downloads[k]
	if e == nil {
		if len(s.downloads) >= maxDownloadsKept {
			s.pruneDownloadsLocked()
		}
		e = &downloadEntry{Title: title, Artist: artist, Key: key}
		s.downloads[k] = e
	}
	e.Count++
	e.LastAt = now
	// 保留第一次看到的写法（通常是没有附加版本说明的正式歌名）。
	if e.Title == "" && title != "" {
		e.Title = title
	}
	if e.Artist == "" && artist != "" {
		e.Artist = artist
	}
	s.markDirty()
}

func (s *insightStore) pruneDownloadsLocked() {
	type kv struct {
		k string
		e *downloadEntry
	}
	all := make([]kv, 0, len(s.downloads))
	for k, e := range s.downloads {
		all = append(all, kv{k, e})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].e.Count != all[j].e.Count {
			return all[i].e.Count < all[j].e.Count
		}
		return all[i].e.LastAt < all[j].e.LastAt
	})
	for i := 0; i < len(all)-maxDownloadsKept+100; i++ {
		delete(s.downloads, all[i].k)
	}
}

// Downloads 返回入库次数最多的曲目。
func (s *insightStore) Downloads(limit int) []downloadEntry {
	if s == nil {
		return nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	s.mu.Lock()
	out := make([]downloadEntry, 0, len(s.downloads))
	for _, e := range s.downloads {
		if e.Count > 0 {
			out = append(out, *e)
		}
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].LastAt > out[j].LastAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
