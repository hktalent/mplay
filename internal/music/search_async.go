// search_async.go 是聚合搜索的调度层（v3.1.0）。
//
// 三件事：
//  1. 并发扇出：每个音源一个 goroutine，各自 6 秒超时，整体 7 秒封顶；
//     慢源（比如经常超时的 Internet Archive）不会拖住整次搜索。
//  2. 单源结果缓存 + 并发单飞：同一个查询在短时间内被重复搜索时，每个音源
//     只真正请求一次；同一查询并发进来时后来者直接等前一次的结果。
//  3. 后台刷新（stale-while-revalidate）：落盘缓存命中但已经旧了，先把旧的
//     吐给前端，再在后台重新搜一遍写回缓存，下一次打开就是新的。
package music

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

const (
	// sourceTimeout 是单个音源的超时；archive 这类海外站点经常要 5 秒以上。
	sourceTimeout = 6 * time.Second
	// softBudget 是前台等待预算：到点先把已经回来的结果上屏，
	// 剩下的音源转后台继续跑（用户不用为 Internet Archive 这种慢源等 6 秒）。
	softBudget = 2500 * time.Millisecond
	// hardBudget 是后台补全的封顶时间。
	hardBudget = 8 * time.Second
	// srcCacheTTL 是单源结果的成功缓存时长；失败结果只缓存一小会儿，
	// 让下一次搜索还有机会重试。
	srcCacheTTL = 5 * time.Minute
	srcErrTTL   = 45 * time.Second
	// refreshAfter 是落盘缓存的「保鲜期」：超过就在返回旧结果的同时后台重搜。
	refreshAfter = 20 * time.Minute
)

type srcEntry struct {
	res []Result
	err string
	at  time.Time
}

type srcCall struct {
	done chan struct{}
	res  []Result
	err  string
}

type sourceJob struct {
	id   string
	name string
	fn   func(context.Context, string, int) ([]Result, error)
}

// sourceJobs 按「可播放优先」的顺序排列音源。
// 顺序同时决定去重时保留哪一条：酷我直链最稳，所以排在最前。
func (s *Searcher) sourceJobs(q string, limit int) []sourceJob {
	jobs := make([]sourceJob, 0, 8)
	if s.cfg.EnableKuwo {
		jobs = append(jobs, sourceJob{"kuwo", "酷我音乐", s.searchKuwo})
	}
	if s.cfg.EnableNeteaseSong {
		jobs = append(jobs, sourceJob{"netease", "网易云音乐", s.searchNetease})
	}
	if s.cfg.EnableKugouSearch {
		jobs = append(jobs, sourceJob{"kugou", "酷狗音乐", s.searchKugou})
	}
	if s.cfg.EnableGequbao {
		jobs = append(jobs, sourceJob{"gequbao", "歌曲宝", s.searchGequbao})
	}
	if s.cfg.EnableArchive {
		jobs = append(jobs, sourceJob{"archive", "Internet Archive", s.searchArchive})
	}
	if s.cfg.EnableITunes {
		jobs = append(jobs, sourceJob{"itunes", "Apple 试听", s.searchITunes})
	}
	if s.cfg.JamendoClientID != "" {
		jobs = append(jobs, sourceJob{"jamendo", "Jamendo", s.searchJamendo})
	}
	for _, src := range s.cfg.Sources {
		sc := src
		jobs = append(jobs, sourceJob{sc.ID, sc.Name, func(c context.Context, q string, limit int) ([]Result, error) {
			return s.searchCustom(c, sc, q, limit)
		}})
	}
	return jobs
}

type searchPart struct {
	idx  int
	name string
	res  []Result
	err  string
}

// runSources 并发跑所有音源，合并、去重、排序后返回。
// wait 之内能收多少收多少；返回 complete=false 表示还有源在跑。
func (s *Searcher) runSources(ctx context.Context, q string, limit int, wait time.Duration) ([]Result, []string, bool) {
	jobs := s.sourceJobs(q, limit)
	if len(jobs) == 0 {
		return nil, []string{"没有启用任何音源"}, true
	}
	overall, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	ch := make(chan searchPart, len(jobs))
	for i, job := range jobs {
		i, job := i, job
		go func() {
			res, err := s.runSource(overall, job, q, limit)
			ch <- searchPart{idx: i, name: job.name, res: res, err: err}
		}()
	}

	parts := make([]searchPart, 0, len(jobs))
	timeout := false
collect:
	for len(parts) < len(jobs) {
		select {
		case p := <-ch:
			parts = append(parts, p)
		case <-overall.Done():
			timeout = true
			break collect
		}
	}
	// 到点还没回来的源：能再收几个算几个（已经写进缓冲 channel 的）。
	if timeout {
		for len(parts) < len(jobs) {
			select {
			case p := <-ch:
				parts = append(parts, p)
			default:
				goto merged
			}
		}
	}

merged:
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].idx < parts[j].idx })
	results := make([]Result, 0, limit*2)
	errs := make([]string, 0, len(jobs))
	for _, p := range parts {
		results = append(results, p.res...)
		if p.err != "" {
			errs = append(errs, p.err)
		}
	}
	results = dedupe(results)
	sortResults(q, results)
	if len(results) > limit {
		results = results[:limit]
	}
	// 超时不再当成错误抛给用户：剩下的源在后台补，补完写回缓存。
	return results, errs, !timeout
}

// runSource 带单源缓存与单飞：同词同源在 TTL 内只打一次外网。
func (s *Searcher) runSource(ctx context.Context, job sourceJob, q string, limit int) ([]Result, string) {
	key := job.id + "|" + normalizeQuery(q)
	now := time.Now()

	s.srcMu.Lock()
	if e, ok := s.srcCache[key]; ok {
		ttl := srcCacheTTL
		if e.err != "" {
			ttl = srcErrTTL
		}
		if now.Sub(e.at) < ttl {
			res, err := e.res, e.err
			s.srcMu.Unlock()
			return trimResults(res, limit), err
		}
	}
	if c, ok := s.srcCalls[key]; ok {
		s.srcMu.Unlock()
		select {
		case <-c.done:
			return trimResults(c.res, limit), c.err
		case <-ctx.Done():
			return nil, fmt.Sprintf("%s: 等待超时", job.name)
		}
	}
	call := &srcCall{done: make(chan struct{})}
	s.srcCalls[key] = call
	s.srcMu.Unlock()

	c, cancel := context.WithTimeout(ctx, sourceTimeout)
	res, err := job.fn(c, q, limit)
	cancel()
	msg := ""
	if err != nil {
		msg = fmt.Sprintf("%s: %v", job.name, err)
	}

	s.srcMu.Lock()
	call.res, call.err = res, msg
	// 上下文被前台预算掐断不算「这个源坏了」：不写缓存，
	// 否则后台补全会直接读到一条假失败，45 秒内都不再重试。
	if err == nil || (!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)) {
		s.srcCache[key] = srcEntry{res: res, err: msg, at: time.Now()}
	}
	delete(s.srcCalls, key)
	s.pruneSrcLocked()
	s.srcMu.Unlock()
	close(call.done)

	return trimResults(res, limit), msg
}

// pruneSrcLocked 限制单源缓存体积（调用方必须持锁）。
func (s *Searcher) pruneSrcLocked() {
	if len(s.srcCache) <= 600 {
		return
	}
	cutoff := time.Now().Add(-srcCacheTTL)
	for k, v := range s.srcCache {
		if v.at.Before(cutoff) {
			delete(s.srcCache, k)
		}
	}
	if len(s.srcCache) > 600 {
		s.srcCache = map[string]srcEntry{}
	}
}

// RefreshAsync 在后台重搜一个词并写回缓存；同一个词同时只刷新一次。
func (s *Searcher) RefreshAsync(q string, limit int) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	if limit < SearchFetchLimit {
		limit = SearchFetchLimit
	}
	key := normalizeQuery(q)
	s.refreshMu.Lock()
	if s.refreshing[key] {
		s.refreshMu.Unlock()
		return
	}
	s.refreshing[key] = true
	s.refreshMu.Unlock()

	go func() {
		defer func() {
			s.refreshMu.Lock()
			delete(s.refreshing, key)
			s.refreshMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		start := time.Now()
		res, errs, complete := s.liveSearch(ctx, q, limit)
		log.Printf("[mplay] 后台刷新搜索 %q：%d 条，%d 个源报错，complete=%v，耗时 %s",
			q, len(res), len(errs), complete, time.Since(start).Round(time.Millisecond))
	}()
}

// Refreshing 返回某个词是否正在后台刷新（接口里给前端提示用）。
func (s *Searcher) Refreshing(q string) bool {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	return s.refreshing[normalizeQuery(q)]
}

func trimResults(in []Result, limit int) []Result {
	if limit <= 0 || len(in) <= limit {
		return in
	}
	return in[:limit]
}

// sortResults 按「和搜索词的相关度 → 能不能完整播放」排序：
// 搜“晴天”时歌名正好是“晴天”的排前面，试听排在完整曲目后面。
func sortResults(q string, in []Result) {
	nq := strings.ToLower(strings.TrimSpace(q))
	rank := func(r Result) int {
		t := strings.ToLower(strings.TrimSpace(r.Title))
		a := strings.ToLower(strings.TrimSpace(r.Artist))
		switch {
		case t == nq:
			return 0
		case strings.HasPrefix(t, nq):
			return 1
		case strings.Contains(t, nq):
			return 2
		case strings.Contains(a, nq):
			return 3
		default:
			return 4
		}
	}
	sort.SliceStable(in, func(i, j int) bool {
		ri, rj := rank(in[i]), rank(in[j])
		if ri != rj {
			return ri < rj
		}
		if in[i].Preview != in[j].Preview {
			return !in[i].Preview
		}
		return false
	})
}
