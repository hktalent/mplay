// harvest_queue.go 是热词预热的持久化队列。
//
// 采集到的词全部入队，不再按「一轮 420 / 80 个」截断；每个词处理完立即把
// 进度追加到 journal（一行一个 JSON，小写入），进程被 kill 也不会丢；
// 服务重启时「快照 + journal 重放」恢复，从第一个未完成的词继续。
//
// 文件：
//   - harvest-queue.json：全量快照（items 数组），只在入队/收尾时重写；
//   - harvest-queue.journal：自上次快照以来的增量（add / done / requeue）。
//
// 字段含义：
//   - DoneAt == 0：待跑；> 0：已完成（值为完成时间）。
//   - WithResult：那次预热返回了几条结果，0 表示没搜到。
//   - Note：完成原因（空 / cached / error 等），只用于排查，不参与调度。
//
// 去重窗口：已完成的词保留 30 天，期间再被采集到不会重复入队；超过 72 小时
// 缓存新鲜期的词会重新置为待跑，用来轮换刷新。
package server

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

const (
	harvestQueueDoneKeep = 30 * 24 * time.Hour
	// journal 超过这么多行就在下一轮入队时压成快照，避免重放越来越慢。
	harvestJournalCompactLines = 20000
)

type harvestItem struct {
	Text       string `json:"text"`
	Source     string `json:"source,omitempty"`
	AddedAt    int64  `json:"addedAt,omitempty"`
	DoneAt     int64  `json:"doneAt,omitempty"`
	WithResult int    `json:"withResult,omitempty"`
	Note       string `json:"note,omitempty"`
	Claimed    bool   `json:"-"` // 运行中标记：同一词不会被两个 worker 同时拿走
}

type harvestQueueFile struct {
	UpdatedAt int64         `json:"updatedAt"`
	Items     []harvestItem `json:"items"`
}

type harvestQueueRecord struct {
	Op         string `json:"op"` // add / done / requeue
	Text       string `json:"text"`
	Source     string `json:"source,omitempty"`
	At         int64  `json:"at,omitempty"`
	WithResult int    `json:"withResult,omitempty"`
	Note       string `json:"note,omitempty"`
}

type harvestQueue struct {
	mu      sync.Mutex
	path    string
	jpath   string
	items   []harvestItem
	index   map[string]int
	lastRaw int64
	jlines  int
}

func newHarvestQueue(dir string) *harvestQueue {
	q := &harvestQueue{
		path:  filepath.Join(dir, "harvest-queue.json"),
		jpath: filepath.Join(dir, "harvest-queue.journal"),
		index: map[string]int{},
	}
	q.load()
	return q
}

func (q *harvestQueue) load() {
	now := time.Now()
	keepAfter := now.Add(-harvestQueueDoneKeep).Unix()
	items := []harvestItem{}
	idx := map[string]int{}

	if b, err := os.ReadFile(q.path); err == nil {
		var f harvestQueueFile
		if json.Unmarshal(b, &f) == nil {
			for _, it := range f.Items {
				if it.Text == "" || (it.DoneAt > 0 && it.DoneAt < keepAfter) {
					continue
				}
				if _, dup := idx[it.Text]; dup {
					continue
				}
				idx[it.Text] = len(items)
				items = append(items, it)
			}
			q.lastRaw = f.UpdatedAt
		}
	}

	// 重放 journal，把快照之后的增量和进度补回来。
	if f, err := os.Open(q.jpath); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var r harvestQueueRecord
			if json.Unmarshal([]byte(line), &r) != nil || r.Text == "" {
				continue
			}
			q.jlines++
			i, ok := idx[r.Text]
			switch r.Op {
			case "add":
				if ok {
					continue
				}
				idx[r.Text] = len(items)
				items = append(items, harvestItem{Text: r.Text, Source: r.Source, AddedAt: r.At})
			case "done":
				if !ok {
					continue
				}
				items[i].DoneAt = r.At
				items[i].WithResult = r.WithResult
				items[i].Note = r.Note
			case "requeue":
				if !ok {
					continue
				}
				items[i].DoneAt = 0
				items[i].WithResult = 0
				items[i].Note = ""
			}
		}
		f.Close()
	}

	q.items = items
	q.index = idx
}

// appendRecords 追加增量记录；调用方需持有锁。
func (q *harvestQueue) appendRecords(lines []string) {
	if len(lines) == 0 {
		return
	}
	f, err := os.OpenFile(q.jpath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(strings.Join(lines, "\n") + "\n")
	q.jlines += len(lines)
}

func recordLine(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// compactLocked 把内存写回快照并清空 journal；调用方需持有锁。
func (q *harvestQueue) compactLocked() {
	f := harvestQueueFile{UpdatedAt: time.Now().Unix(), Items: q.items}
	b, err := json.Marshal(f)
	if err != nil {
		return
	}
	tmp := q.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	if os.Rename(tmp, q.path) == nil {
		q.lastRaw = f.UpdatedAt
		_ = os.Remove(q.jpath)
		q.jlines = 0
	}
}

// enqueue 把采集到的词合并进队列：新词追加到队尾；已完成但缓存已过期的词
// 重新置为待跑。返回新增数与重新入队数。
func (q *harvestQueue) enqueue(cands []music.HarvestCandidate, now time.Time) (added, requeued int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	ts := now.Unix()
	staleAfter := now.Add(-harvestCacheFresh).Unix()
	var lines []string
	for _, c := range cands {
		if c.Text == "" {
			continue
		}
		if i, ok := q.index[c.Text]; ok {
			it := &q.items[i]
			if it.DoneAt > 0 && it.DoneAt <= staleAfter {
				it.DoneAt = 0
				it.WithResult = 0
				it.Note = ""
				it.AddedAt = ts
				requeued++
				lines = append(lines, recordLine(harvestQueueRecord{Op: "requeue", Text: c.Text, At: ts}))
			}
			continue
		}
		q.index[c.Text] = len(q.items)
		q.items = append(q.items, harvestItem{Text: c.Text, Source: c.Source, AddedAt: ts})
		added++
		lines = append(lines, recordLine(harvestQueueRecord{Op: "add", Text: c.Text, Source: c.Source, At: ts}))
	}
	q.appendRecords(lines)
	// 入队是一轮的起点，顺手压缩：把 journal 合并进快照并清空。
	if q.jlines >= harvestJournalCompactLines || len(lines) > 0 {
		q.compactLocked()
	}
	return added, requeued
}

// enqueueOne 单个词入队：只追加 journal，不压缩快照，供边采集边入队使用。
// 返回是否新增、是否因缓存过期而重新排队。
func (q *harvestQueue) enqueueOne(text, source string, now time.Time) (added, requeued bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return false, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	ts := now.Unix()
	staleAfter := now.Add(-harvestCacheFresh).Unix()
	if i, ok := q.index[text]; ok {
		it := &q.items[i]
		if it.DoneAt > 0 && it.DoneAt <= staleAfter {
			it.DoneAt = 0
			it.WithResult = 0
			it.Note = ""
			it.AddedAt = ts
			q.appendRecords([]string{recordLine(harvestQueueRecord{Op: "requeue", Text: text, At: ts})})
			return false, true
		}
		return false, false
	}
	q.index[text] = len(q.items)
	q.items = append(q.items, harvestItem{Text: text, Source: source, AddedAt: ts})
	q.appendRecords([]string{recordLine(harvestQueueRecord{Op: "add", Text: text, Source: source, At: ts})})
	return true, false
}

// resetClaims 清空运行占位（收尾/重启后让未完成的词重新可领取）。
func (q *harvestQueue) resetClaims() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		q.items[i].Claimed = false
	}
}

// claim 取第一个待跑的词并占位，按入队顺序（先到先跑）。占位只在内存里，
// 进程重启后所有未完成词重新可领取。
func (q *harvestQueue) claim() (harvestItem, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].DoneAt == 0 && !q.items[i].Claimed {
			q.items[i].Claimed = true
			return q.items[i], true
		}
	}
	return harvestItem{}, false
}

// markDone 记录一个词的完成状态，只追加一行 journal，规模大也不会每次重写全量。
func (q *harvestQueue) markDone(text string, withResult int, note string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i, ok := q.index[text]
	if !ok {
		return
	}
	ts := time.Now().Unix()
	it := &q.items[i]
	it.DoneAt = ts
	it.WithResult = withResult
	it.Note = note
	q.appendRecords([]string{recordLine(harvestQueueRecord{
		Op: "done", Text: text, At: ts, WithResult: withResult, Note: note,
	})})
}

// prune 清掉超过保留期的完成记录；顺手压快照。
func (q *harvestQueue) prune(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	keepAfter := now.Add(-harvestQueueDoneKeep).Unix()
	kept := q.items[:0]
	idx := make(map[string]int, len(q.items))
	for _, it := range q.items {
		if it.DoneAt > 0 && it.DoneAt < keepAfter {
			continue
		}
		idx[it.Text] = len(kept)
		kept = append(kept, it)
	}
	q.items = kept
	q.index = idx
	q.compactLocked()
}

// flush 收尾压缩：把 journal 合并进快照。
func (q *harvestQueue) flush() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.compactLocked()
}

func (q *harvestQueue) counts() (pending, done, total int, lastSave int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, it := range q.items {
		if it.DoneAt == 0 {
			pending++
		} else {
			done++
		}
	}
	return pending, done, len(q.items), q.lastRaw
}

func (q *harvestQueue) pending() int {
	p, _, _, _ := q.counts()
	return p
}
