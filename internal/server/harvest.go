// harvest.go 是「夜间热词预热」的调度层。
//
// 每天本地时间 03:30 左右跑一次：
//  1. 调 music.HarvestKeywords 采集酷我、歌曲宝四榜（含分页）与三平台榜单；
//  2. 跳过 72 小时内已预热过的词，每晚补 420 个新词走完整搜索、过滤、写缓存；
//  3. 把有结果的关键词合并进「大家在搜」，只保留最近 5 天。
//
// 设计取舍：
//   - 任务只在后台跑，接口最多告诉前端「在跑/上次结果」，不阻塞任何请求；
//   - 一晚最多 420 个新词、同时只跑 3 个，词间留间隔，避免把音源打爆；
//     歌曲宝四榜全量一千多条，几晚分批覆盖，之后按 72 小时窗口轮换刷新；
//   - 状态落盘到缓存目录 harvest.json，重启后能补跑当天错过的任务；
//   - 失败只记录，不影响白天的正常搜索。
package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/music"
)

const (
	harvestHour        = 3
	harvestMinute      = 30
	harvestMaxKeywords = 2000
	harvestRunLimit    = 420
	harvestWorkers     = 3
	harvestKeywordWait = 250 * time.Millisecond
	harvestJobTimeout  = 45 * time.Minute
	harvestPerKeyword  = 20 * time.Second
	harvestCacheFresh  = 72 * time.Hour
)

type harvestRun struct {
	Trigger    string                `json:"trigger"` // schedule / manual
	StartedAt  int64                 `json:"startedAt"`
	EndedAt    int64                 `json:"endedAt,omitempty"`
	Collected  int                   `json:"collected"`
	Skipped    int                   `json:"skipped,omitempty"` // 已有新鲜缓存，本轮不再重复打音源
	Attempted  int                   `json:"attempted"`
	WithResult int                   `json:"withResult"`
	Errors     []string              `json:"errors,omitempty"`
	Sources    []music.HarvestSource `json:"sources,omitempty"`
}

type harvestJob struct {
	srv  *Server
	path string
	kick chan struct{}

	mu      sync.Mutex
	running bool
	pending string
	last    *harvestRun
}

func newHarvestJob(s *Server, dir string) *harvestJob {
	h := &harvestJob{srv: s, path: filepath.Join(dir, "harvest.json"), kick: make(chan struct{}, 1)}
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
	if last != nil && last.StartedAt < today.Unix() && now.After(today) {
		go func() {
			time.Sleep(2 * time.Minute)
			h.trigger("catchup")
		}()
	}
	for {
		next := nextHarvestTime(time.Now())
		t := time.NewTimer(time.Until(next))
		select {
		case <-t.C:
			h.trigger("schedule")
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
func (h *harvestJob) run(trigger string) {
	// running 已由 claimPending 置位；这里只负责执行和收尾。
	defer func() {
		h.mu.Lock()
		h.running = false
		h.mu.Unlock()
	}()

	started := time.Now()
	r := &harvestRun{Trigger: trigger, StartedAt: started.Unix()}
	log.Printf("[mplay] 夜间热词任务开始（%s）", trigger)

	ctx, cancel := context.WithTimeout(context.Background(), harvestJobTimeout)
	defer cancel()
	cands, sources := h.srv.o.Search.HarvestKeywords(ctx, harvestMaxKeywords)
	r.Sources = sources
	r.Collected = len(cands)
	for _, s := range sources {
		if s.Error != "" {
			r.Errors = append(r.Errors, s.ID+": "+s.Error)
		}
	}
	log.Printf("[mplay] 夜间热词采集：%d 个候选，%d 路来源", len(cands), len(sources))

	// 歌曲宝四个榜单全量超过一千条，一晚跑完会把音源和任务时间拖爆。
	// 已经预热过、且缓存还新鲜的词直接跳过；每晚补 420 个新词，几晚覆盖全量，
	// 之后按 72 小时窗口轮换刷新。
	runCands := make([]music.HarvestCandidate, 0, harvestRunLimit)
	for _, c := range cands {
		if age, ok := h.srv.o.Search.CacheAge(c.Text); ok && age < harvestCacheFresh {
			r.Skipped++
			continue
		}
		if len(runCands) >= harvestRunLimit {
			break
		}
		runCands = append(runCands, c)
	}
	log.Printf("[mplay] 夜间热词本轮：跳过已缓存 %d，待预热 %d", r.Skipped, len(runCands))

	sem := make(chan struct{}, harvestWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, c := range runCands {
		c := c
		select {
		case <-ctx.Done():
			break
		case sem <- struct{}{}:
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			time.Sleep(harvestKeywordWait)
			kctx, kcancel := context.WithTimeout(ctx, harvestPerKeyword)
			n, errs := h.srv.o.Search.PrewarmSearch(kctx, c.Text, music.SearchFetchLimit)
			kcancel()
			mu.Lock()
			r.Attempted++
			if n > 0 {
				r.WithResult++
				if h.srv.insights != nil {
					h.srv.insights.recordHarvest(c.Text, c.Source)
				}
			}
			if len(errs) > 0 {
				// 只留前几条，避免状态文件被几十个源的报错撑爆。
				if len(r.Errors) < 12 {
					r.Errors = append(r.Errors, c.Text+": "+errs[0])
				}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()

	r.EndedAt = time.Now().Unix()
	h.mu.Lock()
	h.last = r
	h.mu.Unlock()
	h.save(r)
	log.Printf("[mplay] 夜间热词任务结束：采集 %d，跳过缓存 %d，预热 %d，有结果 %d，耗时 %s",
		r.Collected, r.Skipped, r.Attempted, r.WithResult, time.Since(started).Round(time.Second))
}

// status 给 /api/harvest/status 用。
func (h *harvestJob) status() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]any{
		"running":  h.running,
		"schedule": "03:30",
		"next":     nextHarvestTime(time.Now()).Unix(),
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
