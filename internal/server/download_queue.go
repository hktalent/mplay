// download_queue.go 是 v2.4.0 的后台批量下载器。
//
// 为什么需要它：
//   - 酷我的音频直链是带签名的临时地址，不能长期存进搜索结果；
//   - 搜索结果本身仍永久缓存并通过对端共享，但音频必须在后台尽快落到本地，
//     这样重启、换网、对端离线之后，曲库里仍然有真实文件；
//   - 前端可以勾选任意多条搜索结果，提交后立刻返回 job id，下载在后台跑，
//     不阻塞搜索页。
//
// 设计取舍：
//   - 2 个 worker：比单线程快，又不至于把酷我/磁盘打满；
//   - 同一首歌（标题+歌手，或酷我 rid）加 inflight 锁，避免两个任务同时写；
//   - 已经入库的歌直接复用文件，反复搜索不会重复下载；
//   - 任务状态只在内存里，真正的持久化是落盘文件 + 曲库扫描；
//   - 不把绝对路径写进 job 快照，远程页面拿不到本机目录。
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

const (
	maxBatchItems  = 80
	batchWorkers   = 2
	batchItemDelay = 300 * time.Millisecond
)

type batchItemView struct {
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	Status  string `json:"status"` // queued | running | ok | existing | error | skipped
	Error   string `json:"error,omitempty"`
	MediaID string `json:"mediaId,omitempty"`
}

type batchJob struct {
	ID         string          `json:"id"`
	Mode       string          `json:"mode"` // batch | auto
	Query      string          `json:"query,omitempty"`
	Total      int             `json:"total"`
	Done       int             `json:"done"`
	Failed     int             `json:"failed"`
	Skipped    int             `json:"skipped"`
	Running    bool            `json:"running"`
	CreatedAt  string          `json:"createdAt"`
	UpdatedAt  string          `json:"updatedAt"`
	FinishedAt string          `json:"finishedAt,omitempty"`
	Items      []batchItemView `json:"items"`
}

type dlTask struct {
	jobID string
	idx   int
	req   downloadReq
	key   string
}

type downloadQueue struct {
	s     *Server
	mu    sync.Mutex
	tasks []dlTask
	jobs  map[string]*batchJob
	wake  chan struct{}
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup

	// inflight 是正在写的「标题|歌手」或 kuwo:<rid>；同一首歌不让两个 worker 同时写。
	inflight map[string]bool
	// autoOnce 防止同一次搜索在多个页面/轮询里反复入队。
	autoOnce map[string]time.Time
	// 最近任务上限，避免长期运行后 map 越来越大。
	jobOrder []string
}

func newDownloadQueue(s *Server) *downloadQueue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &downloadQueue{
		s:        s,
		jobs:     map[string]*batchJob{},
		wake:     make(chan struct{}, 1),
		ctx:      ctx,
		stop:     cancel,
		inflight: map[string]bool{},
		autoOnce: map[string]time.Time{},
	}
	q.wg.Add(batchWorkers)
	for i := 0; i < batchWorkers; i++ {
		go q.worker()
	}
	return q
}

func (q *downloadQueue) Close() {
	q.stop()
	q.wg.Wait()
}

func newJobID(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return prefix + time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

func taskKey(req downloadReq) string {
	if rid, ok := music.KuwoRID(req.RID); ok && strings.EqualFold(strings.TrimSpace(req.Kind), "kuwo") {
		return "kuwo:" + rid
	}
	t := normName(req.Title)
	a := normName(req.Artist)
	if t != "" {
		return "name:" + t + "|" + a
	}
	return "url:" + strings.TrimSpace(req.URL)
}

// startBatch 创建 job 并排队；priority=true 时插到队首（用户手动点下载优先于自动保存）。
func (q *downloadQueue) startBatch(items []downloadReq, mode, query string, priority bool) (*batchJob, error) {
	if q == nil {
		return nil, errors.New("下载队列未初始化")
	}
	if len(items) == 0 {
		return nil, errors.New("没有可下载的条目")
	}
	if len(items) > maxBatchItems {
		items = items[:maxBatchItems]
	}
	seen := map[string]bool{}
	clean := make([]downloadReq, 0, len(items))
	for _, it := range items {
		it.Kind = strings.ToLower(strings.TrimSpace(it.Kind))
		it.RID = strings.TrimSpace(it.RID)
		it.URL = strings.TrimSpace(it.URL)
		it.Title = strings.TrimSpace(it.Title)
		it.Artist = strings.TrimSpace(it.Artist)
		it.Album = strings.TrimSpace(it.Album)
		it.Cover = strings.TrimSpace(it.Cover)
		k := taskKey(it)
		if k == "" || seen[k] {
			continue
		}
		// 只接受两种来源：酷我 rid，或合法的公网 URL；URL 的最终校验在 downloadOne 里做。
		if it.Kind == "kuwo" {
			if _, ok := music.KuwoRID(it.RID); !ok {
				continue
			}
		} else if it.Kind == "url" {
			if !strings.HasPrefix(it.URL, "http://") && !strings.HasPrefix(it.URL, "https://") {
				continue
			}
		} else {
			continue
		}
		seen[k] = true
		clean = append(clean, it)
	}
	if len(clean) == 0 {
		return nil, errors.New("没有合法的下载条目")
	}

	now := time.Now().Format(time.RFC3339)
	id := newJobID("dl-")
	if mode == "auto" {
		id = newJobID("auto-")
	}
	job := &batchJob{ID: id, Mode: mode, Query: query, Total: len(clean), CreatedAt: now, UpdatedAt: now, Running: true}
	job.Items = make([]batchItemView, 0, len(clean))
	tasks := make([]dlTask, 0, len(clean))
	for i, it := range clean {
		job.Items = append(job.Items, batchItemView{Title: it.Title, Artist: it.Artist, Status: "queued"})
		tasks = append(tasks, dlTask{jobID: id, idx: i, req: it, key: taskKey(it)})
	}

	q.mu.Lock()
	q.jobs[id] = job
	q.jobOrder = append(q.jobOrder, id)
	if priority {
		q.tasks = append(tasks, q.tasks...)
	} else {
		q.tasks = append(q.tasks, tasks...)
	}
	// 只保留最近 40 个任务；正在跑的不删。
	for len(q.jobOrder) > 40 {
		old := q.jobOrder[0]
		q.jobOrder = q.jobOrder[1:]
		if j := q.jobs[old]; j != nil && !j.Running && old != id {
			delete(q.jobs, old)
		}
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return job, nil
}

func (q *downloadQueue) worker() {
	defer q.wg.Done()
	for {
		task, ok := q.pop()
		if !ok {
			select {
			case <-q.wake:
				continue
			case <-q.ctx.Done():
				return
			}
		}
		q.runTask(task)
		select {
		case <-time.After(batchItemDelay):
		case <-q.ctx.Done():
			// 任务已经跑完，只是退出时正在做 300ms 退避；不能把它再标成错误。
			return
		}
	}
}

func (q *downloadQueue) pop() (dlTask, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.tasks) == 0 {
		return dlTask{}, false
	}
	t := q.tasks[0]
	q.tasks = q.tasks[1:]
	return t, true
}

func (q *downloadQueue) runTask(t dlTask) {
	q.setItem(t, "running", "", "")
	q.mu.Lock()
	if q.inflight[t.key] {
		q.mu.Unlock()
		q.setItem(t, "skipped", "同一首歌已经在下载队列里", "")
		q.bumpDone(t, "skipped")
		return
	}
	q.inflight[t.key] = true
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		delete(q.inflight, t.key)
		q.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(q.ctx, 10*time.Minute)
	defer cancel()
	out, err := q.s.downloadOne(ctx, t.req)
	if err != nil {
		q.setItem(t, "error", err.Error(), "")
		q.bumpDone(t, "error")
		return
	}
	status := "ok"
	if out.Existing {
		status = "existing"
	}
	q.setItem(t, status, "", out.Entry.ID)
	q.bumpDone(t, status)
}

func (q *downloadQueue) setItem(t dlTask, status, msg, mediaID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.jobs[t.jobID]
	if j == nil || t.idx < 0 || t.idx >= len(j.Items) {
		return
	}
	j.Items[t.idx].Status = status
	j.Items[t.idx].Error = msg
	if mediaID != "" {
		j.Items[t.idx].MediaID = mediaID
	}
	j.UpdatedAt = time.Now().Format(time.RFC3339)
}

func (q *downloadQueue) bumpDone(t dlTask, status string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.jobs[t.jobID]
	if j == nil {
		return
	}
	j.Done++
	switch status {
	case "error":
		j.Failed++
	case "existing", "skipped":
		j.Skipped++
	}
	j.UpdatedAt = time.Now().Format(time.RFC3339)
	if j.Done >= j.Total {
		j.Running = false
		j.FinishedAt = j.UpdatedAt
	}
}

func (q *downloadQueue) markError(t dlTask, msg string) {
	q.setItem(t, "error", msg, "")
	q.bumpDone(t, "error")
}

func (q *downloadQueue) snapshot(id string) (batchJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.jobs[id]
	if j == nil {
		return batchJob{}, false
	}
	out := *j
	out.Items = append([]batchItemView(nil), j.Items...)
	return out, true
}

func (q *downloadQueue) list() []batchJob {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]batchJob, 0, len(q.jobs))
	for _, id := range q.jobOrder {
		if j := q.jobs[id]; j != nil {
			cp := *j
			cp.Items = append([]batchItemView(nil), j.Items...)
			out = append(out, cp)
		}
	}
	return out
}

// autoSaveSearch 是搜索后的后台落盘：只处理酷我结果（其它源没有会过期的签名），
// 每次查询只入队一次，避免刷新搜索页就重复堆任务。
func (s *Server) autoSaveSearch(q string, results []music.Result) {
	if s.dl == nil || s.o.Lib == nil || !s.o.Cfg.EnableKuwo || !s.o.Cfg.AutoSaveKuwo {
		return
	}
	items := make([]downloadReq, 0, len(results))
	for _, r := range results {
		if r.Source != "kuwo" {
			continue
		}
		rid, ok := music.KuwoRID(r.Key)
		if !ok {
			rid, ok = music.KuwoRID(strings.TrimPrefix(r.Stream, "/api/kuwo/stream/"))
		}
		if !ok {
			continue
		}
		items = append(items, downloadReq{
			Kind: "kuwo", RID: rid, Title: r.Title, Artist: r.Artist, Album: r.Album,
			Cover: r.Cover, Source: "kuwo", Duration: r.Duration,
		})
	}
	if len(items) == 0 {
		return
	}
	key := strings.ToLower(strings.Join(strings.Fields(q), " "))
	now := time.Now()
	s.dl.mu.Lock()
	if t, ok := s.dl.autoOnce[key]; ok && now.Sub(t) < 4*time.Hour {
		s.dl.mu.Unlock()
		return
	}
	s.dl.autoOnce[key] = now
	if len(s.dl.autoOnce) > 500 {
		for k, t := range s.dl.autoOnce {
			if now.Sub(t) > 4*time.Hour {
				delete(s.dl.autoOnce, k)
			}
		}
	}
	s.dl.mu.Unlock()
	if _, err := s.dl.startBatch(items, "auto", q, false); err != nil {
		// 后台任务失败不能影响搜索；只记日志。
		fmt.Printf("[mplay] 自动保存搜索结果失败: %v\n", err)
	}
}
