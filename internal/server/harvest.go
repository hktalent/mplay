// harvest.go 是「夜间热词预热」的调度层。
//
// 每天本地时间 03:30 左右跑一次全速批次（3 路并发）；白天 08:00–23:00 期间，
// 只有连续 20 分钟没有请求、没有播放/下载、整机 CPU 占用低于 25% 时，
// 才用单线程慢速跑队列，一旦有人访问立刻收尾。
//  1. 调 music.HarvestKeywords 采集酷我、歌曲宝四榜（含分页）与三平台榜单；
//  2. 采集到的词全部进持久化队列（不再按 420 / 80 个截断），按入队顺序逐个预热；
//  3. 每处理完一个词立即落盘，服务重启后从断点继续，队列跑空为止；
//  4. 把有结果的关键词合并进「大家在搜」，只保留最近 5 天。
//
// 设计取舍：
//   - 任务只在后台跑，接口最多告诉前端「在跑/上次结果」，不阻塞任何请求；
//   - 队列全量推进、同时只跑 3 个，词间留间隔，避免把音源打爆；
//     一轮跑不完（超时 / 有人用）就留在队列里，下一轮或重启后接着跑；
//   - 状态落盘到缓存目录 harvest.json，队列落盘 harvest-queue.json；
//   - 失败只记录，不影响白天的正常搜索。
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

const (
	harvestHour        = 3
	harvestMinute      = 30
	harvestWorkers     = 3
	harvestKeywordWait = 250 * time.Millisecond
	harvestJobTimeout  = 4 * time.Hour // 每晚总预算，跑完就收，不无限跑
	// 单轮采集预算：采集很慢（数万请求），给它单独封顶；到点立刻转去预热
	// 队列里已有的词，剩下的来源下一轮从当前位置继续。
	harvestCollectTimeout     = 90 * time.Minute
	harvestIdleCollectTimeout = 15 * time.Minute
	harvestPerKeyword         = 20 * time.Second
	harvestCacheFresh         = 72 * time.Hour

	// 白天空闲补跑（v4.2.0）：只在整机真闲着时单线程跑，避免和前台抢带宽/CPU。
	harvestDayStartHour    = 8
	harvestDayEndHour      = 23
	harvestIdleTick        = 2 * time.Minute
	harvestIdleQuiet       = 20 * time.Minute
	harvestIdleStable      = 10 * time.Minute
	harvestIdleGap         = 45 * time.Minute
	harvestIdleCPUMax      = 25.0 // ps 汇总的 %cpu（8 核满载是 800）
	harvestIdleWorkers     = 1
	harvestIdleKeywordWait = 1500 * time.Millisecond
	harvestIdleTimeout     = 30 * time.Minute
)

type harvestRun struct {
	Trigger     string                `json:"trigger"` // schedule / manual
	StartedAt   int64                 `json:"startedAt"`
	EndedAt     int64                 `json:"endedAt,omitempty"`
	Collected   int                   `json:"collected"`
	Queued      int                   `json:"queued,omitempty"`   // 本轮新入队的词
	Requeued    int                   `json:"requeued,omitempty"` // 缓存过期、重新排队刷新的词
	Skipped     int                   `json:"skipped,omitempty"`  // 已有新鲜缓存，本轮不再重复打音源
	Attempted   int                   `json:"attempted"`
	WithResult  int                   `json:"withResult"`
	Errors      []string              `json:"errors,omitempty"`
	Left        int                   `json:"left,omitempty"`        // 本轮结束时还剩多少词在队列里
	CollectNext int                   `json:"collectNext,omitempty"` // 下一轮从第几个采集来源开始
	CollectDone bool                  `json:"collectDone,omitempty"` // 本轮采集是否按预算收尾
	Note        string                `json:"note,omitempty"`        // 提前收尾等原因
	Sources     []music.HarvestSource `json:"sources,omitempty"`
}

type harvestJob struct {
	srv   *Server
	path  string
	queue *harvestQueue
	kick  chan struct{}

	mu          sync.Mutex
	running     bool
	pending     string
	last        *harvestRun
	collectNext int // 跨轮采集游标：从第几个来源开始

	// 白天空闲判定：idleSince 是「连续空闲」的起点，lastIdle 是上一轮
	// 白天空闲批次的时间，两轮之间至少隔 harvestIdleGap。
	idleSince time.Time
	lastIdle  int64

	// idleProbe 仅供测试替换整机空闲判断；nil 时走 systemIdle。
	idleProbe func() bool
}

func newHarvestJob(s *Server, dir string) *harvestJob {
	h := &harvestJob{
		srv:   s,
		path:  filepath.Join(dir, "harvest.json"),
		queue: newHarvestQueue(dir),
		kick:  make(chan struct{}, 1),
	}
	h.load()
	return h
}

func (h *harvestJob) load() {
	b, err := os.ReadFile(h.path)
	if err != nil {
		return
	}
	var r harvestRun
	if json.Unmarshal(b, &r) == nil && r.StartedAt > 0 {
		h.last = &r
		h.collectNext = r.CollectNext
	}
}

func (h *harvestJob) save(r *harvestRun) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return
	}
	tmp := h.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) != nil {
		return
	}
	_ = os.Rename(tmp, h.path)
}

// start 启动调度协程。服务没有优雅退出入口，这里只保留一个常驻循环。
func (h *harvestJob) start() {
	// 首次部署不立刻扫全网：先等到下一个 03:30。已经跑过、但今天错过
	// 窗口的实例，启动后延迟 2 分钟补跑，避免重启把任务永远跳过。
	h.mu.Lock()
	last := h.last
	h.mu.Unlock()
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), harvestHour, harvestMinute, 0, 0, now.Location())
	// 白天不立刻补跑：交给空闲调度（有人用就先不动），到点仍没人再单线跑队列。
	daytime := now.Hour() >= harvestDayStartHour && now.Hour() < harvestDayEndHour
	pending := 0
	if h.queue != nil {
		pending = h.queue.pending()
	}
	missed := last != nil && last.StartedAt < today.Unix() && now.After(today)
	if !daytime && (pending > 0 || missed) {
		// 队列里还有没跑完的词，重启后优先续跑；否则补跑今天错过的夜间批次。
		what := "catchup"
		if pending > 0 {
			what = "resume"
		}
		go func() {
			time.Sleep(2 * time.Minute)
			h.trigger(what)
		}()
		log.Printf("[mplay] 启动续跑：队列待跑 %d，%s", pending, what)
	}
	ticker := time.NewTicker(harvestIdleTick)
	defer ticker.Stop()
	for {
		next := nextHarvestTime(time.Now())
		t := time.NewTimer(time.Until(next))
		select {
		case <-t.C:
			h.trigger("schedule")
		case <-ticker.C:
			h.tryIdle(time.Now())
		case <-h.kick:
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			if trigger := h.claimPending(); trigger != "" {
				h.run(trigger)
			}
		}
	}
}

// harvestParams 按触发来源选并发与节奏：夜里全速，白天空闲只跑单线程。
// 队列没有条数上限，一次能跑多少由超时和「有人用就让路」决定。
func harvestParams(trigger string) (workers int, wait, timeout time.Duration) {
	if trigger == "idle" {
		return harvestIdleWorkers, harvestIdleKeywordWait, harvestIdleTimeout
	}
	return harvestWorkers, harvestKeywordWait, harvestJobTimeout
}

// tryIdle 由 2 分钟一次的 ticker 调用：白天连续空闲够久就排一轮单线程补跑。
func (h *harvestJob) tryIdle(now time.Time) {
	if now.Hour() < harvestDayStartHour || now.Hour() >= harvestDayEndHour {
		h.idleSince = time.Time{}
		return
	}
	h.mu.Lock()
	busy := h.running || h.pending != ""
	lastIdle := h.lastIdle
	var lastStart int64
	if h.last != nil {
		lastStart = h.last.StartedAt
	}
	h.mu.Unlock()
	if busy {
		h.idleSince = time.Time{}
		return
	}
	// 和上一轮（不管夜里还是白天）至少隔 45 分钟，避免刚跑完又立刻开下一批。
	if lastStart > 0 && now.Unix()-lastStart < int64(harvestIdleGap/time.Second) {
		return
	}
	if lastIdle > 0 && now.Unix()-lastIdle < int64(harvestIdleGap/time.Second) {
		return
	}
	if !h.idleOK() {
		h.idleSince = time.Time{}
		return
	}
	if h.idleSince.IsZero() {
		h.idleSince = now
		return
	}
	if now.Sub(h.idleSince) < harvestIdleStable {
		return
	}
	h.idleSince = time.Time{}
	if h.trigger("idle") {
		log.Printf("[mplay] 白天空闲判定通过：开始排一轮单线程热词补跑")
	}
}

func (h *harvestJob) idleOK() bool {
	if h.idleProbe != nil {
		return h.idleProbe()
	}
	return h.systemIdle()
}

// systemIdle 判断整机是否真的闲着：没有在途请求/播放/下载、20 分钟没收到
// 请求、整机 CPU 汇总低于阈值。ps 比 top 快得多（top 在负载高时要十几秒）。
func (h *harvestJob) systemIdle() bool {
	if h.srv == nil {
		return false
	}
	if h.srv.busyNow() {
		return false
	}
	if h.srv.quietFor() < harvestIdleQuiet {
		return false
	}
	if cpu, ok := cpuTotalPercent(); ok && cpu > harvestIdleCPUMax {
		return false
	}
	return true
}

// cpuTotalPercent 用 ps 汇总各进程的 %cpu（8 核满载约 800）。
func cpuTotalPercent() (float64, bool) {
	out, err := exec.Command("ps", "-A", "-o", "%cpu=").Output()
	if err != nil {
		// GNU ps 不认 `%cpu=` 这种写法，退回带表头的格式再解析一遍。
		out, err = exec.Command("ps", "-A", "-o", "%cpu").Output()
	}
	if err != nil {
		return 0, false
	}
	var sum float64
	for _, f := range strings.Fields(string(out)) {
		v, err := strconv.ParseFloat(f, 64)
		if err == nil {
			sum += v
		}
	}
	return sum, true
}

func nextHarvestTime(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), harvestHour, harvestMinute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

// trigger 请求跑一轮；已经在跑或队列里已有一轮时返回 false。
func (h *harvestJob) trigger(trigger string) bool {
	h.mu.Lock()
	if h.running || h.pending != "" {
		h.mu.Unlock()
		return false
	}
	h.pending = trigger
	h.mu.Unlock()
	select {
	case h.kick <- struct{}{}:
		return true
	default:
		h.mu.Lock()
		h.pending = ""
		h.mu.Unlock()
		return false
	}
}

// claimPending 取出排队中的触发，并立刻占用 running，避免「取出后、run 开始前」
// 又被另一个手动触发插进来跑第二轮。
func (h *harvestJob) claimPending() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.pending
	h.pending = ""
	if t != "" {
		h.running = true
	}
	return t
}

// run 是真正执行采集 + 预热的地方，由 start 循环在收到 kick 后调用。
// 队列里的词全部推进：处理完一个立刻落盘，超时或有人用就停下，剩下的下次继续。
func (h *harvestJob) run(trigger string) {
	// running 已由 claimPending 置位；这里只负责执行和收尾。
	defer func() {
		h.mu.Lock()
		h.running = false
		h.mu.Unlock()
	}()

	started := time.Now()
	r := &harvestRun{Trigger: trigger, StartedAt: started.Unix()}
	// 白天补跑（包括重启后的 catchup/resume）一律按空闲批次处理：单线程、慢间隔。
	mode := trigger
	if (trigger == "catchup" || trigger == "resume") && started.Hour() >= harvestDayStartHour && started.Hour() < harvestDayEndHour {
		mode = "idle"
	}
	workers, keywordWait, timeout := harvestParams(mode)
	label := "夜间热词"
	if mode == "idle" {
		label = "白天空闲热词"
		h.mu.Lock()
		h.lastIdle = started.Unix()
		h.mu.Unlock()
	}
	log.Printf("[mplay] %s任务开始（%s，%d 路并发，超时 %s）", label, trigger, workers, timeout)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if h.queue != nil {
		h.queue.prune(started)
		h.queue.resetClaims()
	}

	// 采集单独封顶：数万请求跑不完，到点就停，把时间留给预热队列；
	// 下次从游标指向的来源继续（来源内从第 1 页重扫，词按去重入队）。
	collectBudget := harvestCollectTimeout
	if mode == "idle" {
		collectBudget = harvestIdleCollectTimeout
	}
	cctx, ccancel := context.WithTimeout(ctx, collectBudget)
	var collectMu sync.Mutex
	queued, requeued := 0, 0
	r.CollectNext = h.collectNext
	count, sources, next := h.srv.o.Search.HarvestKeywordsFrom(cctx, 0, h.collectNext, func(text, src string) {
		if h.queue == nil {
			return
		}
		a, rq := h.queue.enqueueOne(text, src, started)
		collectMu.Lock()
		if a {
			queued++
		}
		if rq {
			requeued++
		}
		collectMu.Unlock()
	})
	r.CollectDone = cctx.Err() != nil
	ccancel()
	h.collectNext = next
	r.CollectNext = next
	r.Collected = count
	r.Sources = sources
	for _, s := range sources {
		if s.Error != "" {
			r.Errors = append(r.Errors, s.ID+": "+s.Error)
		}
	}
	pending, done, total := 0, 0, 0
	if h.queue != nil {
		h.queue.flush() // 把边采边追加的 journal 压成快照
		pending, done, total, _ = h.queue.counts()
	}
	r.Queued = queued
	r.Requeued = requeued
	log.Printf("[mplay] %s采集：%d 个候选；新入队 %d，重新入队 %d；队列共 %d（待跑 %d，已完成 %d）；下一来源 #%d",
		label, r.Collected, queued, requeued, total, pending, done, next)
	if r.CollectDone {
		log.Printf("[mplay] %s采集预算 %s 用完，剩余来源下次从 #%d 继续", label, collectBudget, next)
	}

	if mode == "idle" {
		r.Note = "白天空闲补跑"
	}

	var stop atomic.Bool
	var mu sync.Mutex
	attempted, withResult, skipped := 0, 0, 0
	setNote := func(note string) {
		mu.Lock()
		if r.Note == "" || r.Note == "白天空闲补跑" {
			r.Note = note
		}
		mu.Unlock()
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if stop.Load() || ctx.Err() != nil {
					return
				}
				// 白天空闲批次一遇到有人听歌/请求就收尾，把带宽还给前台。
				if mode == "idle" && h.srv != nil && h.srv.busyNow() {
					setNote("有播放/请求恢复，提前收尾")
					stop.Store(true)
					return
				}
				var item harvestItem
				var ok bool
				if h.queue != nil {
					item, ok = h.queue.claim()
				}
				if !ok {
					return
				}
				// 已有新鲜缓存的词不必再打音源，直接标记完成。
				if age, cached := h.srv.o.Search.CacheAge(item.Text); cached && age < harvestCacheFresh {
					h.queue.markDone(item.Text, 0, "cached")
					mu.Lock()
					skipped++
					mu.Unlock()
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(keywordWait):
				}
				kctx, kcancel := context.WithTimeout(ctx, harvestPerKeyword)
				n, errs := h.srv.o.Search.PrewarmSearch(kctx, item.Text, music.SearchFetchLimit)
				kcancel()
				note := ""
				if len(errs) > 0 {
					note = "error"
				}
				h.queue.markDone(item.Text, n, note)
				mu.Lock()
				attempted++
				if n > 0 {
					withResult++
					if h.srv.insights != nil {
						h.srv.insights.recordHarvest(item.Text, item.Source)
					}
				}
				// 只留前几条，避免状态文件被几十个源的报错撑爆。
				if len(errs) > 0 && len(r.Errors) < 12 {
					r.Errors = append(r.Errors, item.Text+": "+errs[0])
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if h.queue != nil {
		h.queue.resetClaims()
		h.queue.flush()
	}

	left := 0
	if h.queue != nil {
		left, _, _, _ = h.queue.counts()
	}
	r.Attempted = attempted
	r.WithResult = withResult
	r.Skipped = skipped
	r.Left = left
	if left > 0 && r.Note == "" {
		if ctx.Err() != nil {
			r.Note = "本轮超时，队列剩余 " + strconv.Itoa(left) + " 个词，下次继续"
		} else {
			r.Note = "队列剩余 " + strconv.Itoa(left) + " 个词，下次继续"
		}
	}
	r.EndedAt = time.Now().Unix()
	h.mu.Lock()
	h.last = r
	h.mu.Unlock()
	h.save(r)
	log.Printf("[mplay] %s任务结束：采集 %d，新入队 %d，预热 %d，命中缓存 %d，有结果 %d，剩余 %d，耗时 %s",
		label, r.Collected, r.Queued, r.Attempted, r.Skipped, r.WithResult, r.Left, time.Since(started).Round(time.Second))
}

// status 给 /api/harvest/status 用。
func (h *harvestJob) status() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]any{
		"running":  h.running,
		"schedule": "03:30",
		"next":     nextHarvestTime(time.Now()).Unix(),
		"idle": map[string]any{
			"window":  fmt.Sprintf("%02d:00-%02d:00", harvestDayStartHour, harvestDayEndHour),
			"quiet":   harvestIdleQuiet.String(),
			"stable":  harvestIdleStable.String(),
			"workers": harvestIdleWorkers,
			"lastAt":  h.lastIdle,
		},
	}
	if h.queue != nil {
		pending, done, total, lastSave := h.queue.counts()
		out["collect"] = map[string]any{
			"next":        h.collectNext,
			"budgetNight": harvestCollectTimeout.String(),
			"budgetIdle":  harvestIdleCollectTimeout.String(),
			"totalBudget": harvestJobTimeout.String(),
		}
		out["queue"] = map[string]any{
			"pending":  pending,
			"done":     done,
			"total":    total,
			"lastSave": lastSave,
		}
	}
	if h.last != nil {
		out["last"] = h.last
	}
	return out
}

func (s *Server) handleHarvestStatus(w http.ResponseWriter, r *http.Request) {
	if s.harvest == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	out := s.harvest.status()
	out["enabled"] = true
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleHarvestRun(w http.ResponseWriter, r *http.Request) {
	if s.harvest == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "夜间热词任务未启用"})
		return
	}
	if !s.harvest.trigger("manual") {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "任务已在运行或已排队", "status": s.harvest.status()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true})
}
