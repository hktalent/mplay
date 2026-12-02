// Package crawl 把酷我搜索结果落成可拆分的小数据库。
//
// 为什么不做一个大文件：
//   - 单个 JSON/SQLite 文件迟早会长到几百 MB，备份、同步、grep 都难受；
//   - 这里用 JSONL 分片（每片硬上限 30MiB），写满就换下一片，
//     文件彼此独立，删旧片不会破坏索引，按行读也方便外部脚本处理。
package crawl

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// MaxShardBytes 是单片上限：30MiB。超过就滚动到下一片，单片永远不会超过它。
const MaxShardBytes int64 = 30 << 20

// Record 是一条抓取到的音频信息（酷我搜索结果的可持久字段）。
type Record struct {
	RID      string  `json:"rid"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Cover    string  `json:"cover,omitempty"`
	Query    string  `json:"query"`
	At       string  `json:"at"`
}

// ShardInfo 是分片文件的元信息。
type ShardInfo struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Count int    `json:"count"`
	Full  bool   `json:"full"`
}

type index struct {
	Version int         `json:"version"`
	Next    int         `json:"next"`
	Count   int         `json:"count"`
	Shards  []ShardInfo `json:"shards"`
}

// Store 是分片写入器：并发安全，读状态不会阻塞写入太久。
type Store struct {
	dir string
	mu  sync.Mutex

	idx   index
	cur   *os.File
	size  int64 // 当前分片已写字节
	limit int64 // 单片上限（默认 MaxShardBytes，测试里会调小）
	seen  map[string]struct{}
	dirty int
}

// NewStore 打开（必要时创建）目录并载入索引与去重集合。
func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, seen: make(map[string]struct{}), limit: MaxShardBytes}
	raw, err := os.ReadFile(filepath.Join(dir, "_index.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &s.idx)
	}
	if s.idx.Version == 0 {
		s.idx.Version = 1
	}
	if len(s.idx.Shards) == 0 {
		// 索引丢了（或第一次运行）：从文件系统重建，文件是唯一的真相。
		s.rebuildIndex()
	}
	if s.idx.Next == 0 {
		s.idx.Next = len(s.idx.Shards) + 1
	}
	// 重启后继续写最后一片，而不是每启动一次就新开一片。
	if n := len(s.idx.Shards); n > 0 {
		last := s.idx.Shards[n-1]
		if last.Bytes < s.maxLimit() {
			f, err := os.OpenFile(filepath.Join(dir, last.Name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err == nil {
				s.cur = f
				s.size = last.Bytes
			}
		}
	}
	s.loadSeen()
	return s, nil
}

func (s *Store) rebuildIndex() {
	files, _ := filepath.Glob(filepath.Join(s.dir, "kuwo-*.jsonl"))
	sort.Strings(files)
	var shards []ShardInfo
	count := 0
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		n := countLines(f)
		shards = append(shards, ShardInfo{Name: filepath.Base(f), Bytes: st.Size(), Count: n, Full: st.Size() >= s.maxLimit()})
		count += n
	}
	s.idx.Shards = shards
	s.idx.Count = count
}

func countLines(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
	n := 0
	for sc.Scan() {
		n++
	}
	return n
}

func (s *Store) loadSeen() {
	for _, sh := range s.idx.Shards {
		f, err := os.Open(filepath.Join(s.dir, sh.Name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
		for sc.Scan() {
			var r Record
			if json.Unmarshal(sc.Bytes(), &r) == nil && r.RID != "" {
				s.seen[r.RID] = struct{}{}
			}
		}
		f.Close()
	}
}

// Has 判断 rid 是否已经落盘（跨重启去重）。
func (s *Store) Has(rid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.seen[rid]
	return ok
}

// Add 追加一条记录；已存在或写满会自行处理。返回是否真的写入。
func (s *Store) Add(r Record) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.RID == "" || r.Title == "" {
		return false, nil
	}
	if _, ok := s.seen[r.RID]; ok {
		return false, nil
	}
	line, err := json.Marshal(r)
	if err != nil {
		return false, err
	}
	line = append(line, '\n')
	limit := s.limit
	if limit <= 0 {
		limit = MaxShardBytes
	}
	if s.cur == nil || s.size+int64(len(line)) > limit {
		if err := s.rotateLocked(); err != nil {
			return false, err
		}
	}
	if _, err := s.cur.Write(line); err != nil {
		return false, err
	}
	s.size += int64(len(line))
	s.seen[r.RID] = struct{}{}
	s.idx.Count++
	sh := &s.idx.Shards[len(s.idx.Shards)-1]
	sh.Bytes = s.size
	sh.Count++
	sh.Full = s.size >= s.maxLimit()
	s.dirty++
	if s.dirty >= 200 {
		s.saveIndexLocked()
	}
	return true, nil
}

func (s *Store) maxLimit() int64 {
	if s.limit > 0 {
		return s.limit
	}
	return MaxShardBytes
}

func (s *Store) rotateLocked() error {
	if s.cur != nil {
		s.cur.Sync()
		s.cur.Close()
		s.cur = nil
	}
	next := s.idx.Next
	if next <= 0 {
		next = 1
	}
	for {
		name := fmt.Sprintf("kuwo-%04d.jsonl", next)
		path := filepath.Join(s.dir, name)
		if st, err := os.Stat(path); err == nil && st.Size() >= s.maxLimit() {
			next++
			continue
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		s.cur = f
		st, _ := f.Stat()
		s.size = st.Size()
		// 已有的半片文件（重启后继续写）也要回到索引里
		known := false
		for _, sh := range s.idx.Shards {
			if sh.Name == name {
				sh.Bytes = s.size
				known = true
				break
			}
		}
		if !known {
			s.idx.Shards = append(s.idx.Shards, ShardInfo{Name: name, Bytes: s.size})
		}
		s.idx.Next = next + 1
		s.saveIndexLocked()
		return nil
	}
}

func (s *Store) saveIndexLocked() {
	s.dirty = 0
	b, err := json.MarshalIndent(s.idx, "", "  ")
	if err != nil {
		return
	}
	tmp := filepath.Join(s.dir, "_index.json.tmp")
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, filepath.Join(s.dir, "_index.json"))
	}
}

// Close 刷盘并落索引。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil {
		s.cur.Sync()
		err := s.cur.Close()
		s.cur = nil
		s.saveIndexLocked()
		return err
	}
	s.saveIndexLocked()
	return nil
}

// StoreStatus 是分片库的快照。
type StoreStatus struct {
	Dir      string      `json:"dir"`
	Total    int         `json:"total"`
	MaxBytes int64       `json:"maxBytes"`
	Shards   []ShardInfo `json:"shards"`
	Bytes    int64       `json:"bytes"`
}

// Status 返回分片快照（不动磁盘）。
func (s *Store) Status() StoreStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := StoreStatus{Dir: s.dir, Total: s.idx.Count, MaxBytes: MaxShardBytes}
	for _, sh := range s.idx.Shards {
		st.Shards = append(st.Shards, sh)
		st.Bytes += sh.Bytes
	}
	return st
}

// All 顺序读取所有记录（供导出/自检用，不进内存常驻）。
func (s *Store) All(fn func(Record) bool) {
	s.mu.Lock()
	shards := append([]ShardInfo(nil), s.idx.Shards...)
	s.mu.Unlock()
	for _, sh := range shards {
		f, err := os.Open(filepath.Join(s.dir, sh.Name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
		for sc.Scan() {
			var r Record
			if json.Unmarshal(sc.Bytes(), &r) == nil {
				if !fn(r) {
					f.Close()
					return
				}
			}
		}
		f.Close()
	}
}

// SafeQuery 把查询串压成一行，避免多行关键词把 JSONL 搅乱。
func SafeQuery(q string) string {
	q = strings.ReplaceAll(q, "\n", " ")
	q = strings.ReplaceAll(q, "\r", " ")
	return strings.TrimSpace(q)
}
