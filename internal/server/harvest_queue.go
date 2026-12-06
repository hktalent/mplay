// harvest_queue.go 是热词预热的持久化队列。
//
// 采集到的词全部入队，不再按「一轮 420 / 80 个」截断；每个词处理完立即把
// 进度写回 harvest-queue.json（临时文件 + rename，进程被 kill 也不会写坏），
// 服务重启后从第一个未完成的词继续跑。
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
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

const harvestQueueDoneKeep = 30 * 24 * time.Hour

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

type harvestQueue struct {
	mu      sync.Mutex
	path    string
	items   []harvestItem
	index   map[string]int
	lastRaw int64
}

func newHarvestQueue(dir string) *harvestQueue {
	q := &harvestQueue{path: filepath.Join(dir, "harvest-queue.json"), index: map[string]int{}}
	q.load()
	return q
}

func (q *harvestQueue) load() {
	b, err := os.ReadFile(q.path)
	if err != nil {
		return
	}
	var f harvestQueueFile
	if json.Unmarshal(b, &f) != nil {
		return
	}
	now := time.Now()
	keepAfter := now.Add(-harvestQueueDoneKeep).Unix()
	items := make([]harvestItem, 0, len(f.Items))
	idx := make(map[string]int, len(f.Items))
	for _, it := range f.Items {
		it.Text = string([]rune(it.Text))
		if it.Text == "" {
			continue
		}
		if it.DoneAt > 0 && it.DoneAt < keepAfter {
			continue // 太旧的完成记录，丢掉，下次采集到再入队
		}
		if _, dup := idx[it.Text]; dup {
			continue
		}
		idx[it.Text] = len(items)
		items = append(items, it)
	}
	q.items = items
	q.index = idx
	q.lastRaw = f.UpdatedAt
}

func (q *harvestQueue) saveLocked() {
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
	}
}

// enqueue 把采集到的词合并进队列：新词追加到队尾；已完成但缓存已过期的词
// 重新置为待跑。返回新增数与重新入队数。
func (q *harvestQueue) enqueue(cands []music.HarvestCandidate, now time.Time) (added, requeued int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	ts := now.Unix()
	staleAfter := now.Add(-harvestCacheFresh).Unix()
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
			}
			continue
		}
		q.index[c.Text] = len(q.items)
		q.items = append(q.items, harvestItem{Text: c.Text, Source: c.Source, AddedAt: ts})
		added++
	}
	if added > 0 || requeued > 0 {
		q.saveLocked()
	}
	return added, requeued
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

// markDone 记录一个词的完成状态并立刻落盘，用于断点续跑。
func (q *harvestQueue) markDone(text string, withResult int, note string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i, ok := q.index[text]
	if !ok {
		return
	}
	it := &q.items[i]
	it.DoneAt = time.Now().Unix()
	it.WithResult = withResult
	it.Note = note
	q.saveLocked()
}

// prFresh 在入队时顺便清掉超过保留期的完成记录，避免文件无限增长。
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
	q.saveLocked()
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
