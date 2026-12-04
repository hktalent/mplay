// search.go 是「搜索结果永久保存 + 所有人共享」的 HTTP 层（v2.0.0）。
//
// 三层命中顺序：
//  1. 本机磁盘缓存（search-cache.json）——搜过一次就永久有效，直到搜索链路指纹变；
//  2. 同令牌对端的内存/磁盘缓存（/api/search/shared）——别人搜过的自己不用再搜；
//  3. 真去打音源（酷我 / iTunes / Archive / 自定义），结果再落盘。
//
// 「共享」是双向的：现搜出结果后除了自己落盘，还会 best-effort 推给所有在线对端，
// 让每台机器都留一份（谁离线了本地也有）；对端来取时只读缓存，绝不触发外网请求，
// 取到之后自己再存一份。
package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/music"
	"github.com/hktalent/mplay/internal/peer"
)

const (
	peerSearchTimeout = 6 * time.Second
	maxPeerSearchBody = 8 << 20
	// searchRefreshAfter 和 music.refreshAfter 对齐：缓存超过这个年龄，
	// 命中时先返回旧结果、后台再刷新一次。
	searchRefreshAfter = 20 * time.Minute
)

// handleSearch 聚合搜索：缓存 → 对端缓存 → 现搜。
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 q 参数"})
		return
	}
	if len([]rune(q)) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "搜索词过长"})
		return
	}
	// 「大家在搜」按真实请求计数：缓存命中、对端共享都算搜过。
	s.insights.recordQuery(q)
	// 后端一次抓满（各音源 1000 条）再合并过滤，前端只按页取。
	limit := music.SearchFetchLimit
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	ctx := r.Context()

	resp := map[string]any{"query": q, "cached": false, "sharedBy": "", "stamp": music.CacheStamp(s.o.Cfg)}
	var results []music.Result
	var errs []string

	force := r.URL.Query().Get("refresh") == "1"
	if !force {
		if e, ok := s.o.Search.Cached(q); ok {
			results, errs = music.TrimEntry(e, limit), e.Errors
			resp["cached"] = true
			resp["cachedAt"] = e.At
			resp["age"] = int(time.Since(time.Unix(e.At, 0)).Seconds())
			// 缓存旧了也先返回：旧结果先上屏，后台再去各音源补一遍。
			// 用户不会再盯着转圈等 Internet Archive 这种慢源。
			if s.o.Search.Age(q) > searchRefreshAfter {
				s.o.Search.RefreshAsync(q, limit)
				resp["refreshing"] = true
			}
		}
	}
	if results == nil && s.o.Peers != nil && len(s.o.Cfg.Peers) > 0 {
		var peerName string
		results, errs, peerName, _ = s.sharedSearch(ctx, q, music.SearchFetchLimit)
		if peerName != "" {
			resp["sharedBy"] = peerName
			resp["cached"] = true
			s.o.Search.SaveCached(q, limit, results, errs)
		}
	}
	if len(results) == 0 {
		if force {
			results, errs = s.o.Search.LiveSearch(ctx, q, limit)
		} else {
			results, errs = s.o.Search.Search(ctx, q, limit)
		}
		resp["cached"] = false
		// 现搜成功就广播给对端（异步、带超时、失败仅记日志），
		// 这样「搜过一次」这件事对所有实例都永久有效，而不是只有本机。
		if len(results) > 0 {
			go s.pushShared(q, music.SearchFetchLimit, s.o.Search.FilterKuwoBlocked(music.PlayableResults(results)), errs)
		}
	}
	// 旧缓存里可能还残留酷我漏转义的 "u0026"（歌手连接符），统一在响应前
	// 清洗一次；不改缓存文件，避免为了一个显示问题让所有历史搜索失效。
	for i := range results {
		if results[i].Source == "kuwo" {
			results[i].Title = music.CleanKuwoText(results[i].Title)
			results[i].Artist = music.CleanKuwoText(results[i].Artist)
			results[i].Album = music.CleanKuwoText(results[i].Album)
		}
	}
	// 合并去重后的完整结果集先过滤：没有地址、试听、会员/付费、无法直连、
	// 十几秒片段的都不送到前端，也不参与分页计数。
	all := music.PlayableResults(results)
	// 已知「酷我客户端提示音」的条目直接出局；未知的酷我条目在下面按当前页
	// 做一次真实解析确认，避免把 200 响应 + 11 秒提示音当成正常歌推给前端。
	all = s.o.Search.FilterKuwoBlocked(all)
	total := len(all)
	totalPages := (total + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	pageResults := all[start:end]
	// 只对当前页做真实解析确认：酷我返回 200 但内容是 11 秒提示音的条目
	// 在这里被剔除，前端连卡片都不会看到，更不会走到下载/播放。
	pageResults = s.o.Search.FilterKuwoClientOnly(ctx, pageResults)

	// 直链是临时签名，不写缓存、不广播；只有调用方显式 direct=1 才补。
	// 注意 withDirectLinks 会返回副本，避免把 Direct 字段写进缓存里的切片。
	if r.URL.Query().Get("direct") == "1" {
		pageResults = s.withDirectLinks(ctx, pageResults)
	}
	// 搜到结果后在后台逐首落本地（防直链过期）；不阻塞本次响应。
	// autoCache 回给前端，好让用户知道「这些已经替你在后台存了」。
	if n := s.autoSaveSearch(q, pageResults); n > 0 {
		resp["autoCache"] = n
	}
	resp["results"] = pageResults
	resp["total"] = total
	resp["page"] = page
	resp["pageSize"] = pageSize
	resp["totalPages"] = totalPages
	resp["errors"] = errs
	resp["sources"] = s.o.Search.Sources()
	resp["cacheSize"] = s.o.Search.CacheSize()
	writeJSON(w, http.StatusOK, resp)
}

// handleSearchShared 只回缓存里已有的结果，绝不触发新的外网请求：
// 对端来取时不会被拖成「两边一起卡 9 秒」。
func (s *Server) handleSearchShared(w http.ResponseWriter, r *http.Request) {
	// 对端把现搜结果推过来：只写本地缓存，不查外网、不改别人的结果。
	if r.Method == http.MethodPost {
		s.acceptShared(w, r)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 q 参数"})
		return
	}
	if len([]rune(q)) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "搜索词过长"})
		return
	}
	limit := music.SearchFetchLimit
	e, ok := s.o.Search.Cached(q)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"query": q, "cached": false, "results": []any{}, "stamp": music.CacheStamp(s.o.Cfg),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query": q, "cached": true, "results": s.o.Search.FilterKuwoBlocked(music.PlayableResults(music.TrimEntry(e, limit))),
		"errors": e.Errors, "at": e.At, "stamp": music.CacheStamp(s.o.Cfg),
	})
}

type sharedPush struct {
	Query   string         `json:"query"`
	Limit   int            `json:"limit"`
	Results []music.Result `json:"results"`
	Errors  []string       `json:"errors"`
}

// acceptShared 收下对端推来的结果。体积上限与超时都由 server 的全局中间件管，
// 这里只做结构校验：query 必填、结果非空、条数封顶。
func (s *Server) acceptShared(w http.ResponseWriter, r *http.Request) {
	var in sharedPush
	if err := decodeBodyLimit(r, &in, 8<<20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不合法"})
		return
	}
	in.Query = strings.TrimSpace(in.Query)
	if in.Query == "" || len(in.Results) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 query 或 results"})
		return
	}
	if len(in.Results) > music.SearchFetchLimit {
		in.Results = in.Results[:music.SearchFetchLimit]
	}
	s.o.Search.SaveCached(in.Query, in.Limit, in.Results, in.Errors)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(in.Results)})
}

// pushShared 把刚搜到的结果推给所有在线、开了共享的对端。
// 失败不影响本机响应：本机的缓存已经写好了。
func (s *Server) pushShared(q string, limit int, results []music.Result, errs []string) {
	if s.o.Peers == nil || len(results) == 0 {
		return
	}
	body, err := json.Marshal(sharedPush{Query: q, Limit: limit, Results: results, Errors: errs})
	if err != nil {
		return
	}
	token := strings.TrimSpace(s.o.Cfg.AuthToken)
	for _, n := range s.o.Peers.Nodes() {
		if n.Self || !n.Online || !n.Shared || strings.TrimSpace(n.URL) == "" {
			continue
		}
		n := n
		go func() {
			c, cancel := context.WithTimeout(context.Background(), peerSearchTimeout)
			defer cancel()
			u := s.o.Peers.URL(n.URL, token, "/api/search/shared")
			req, err := http.NewRequestWithContext(c, http.MethodPost, u, strings.NewReader(string(body)))
			if err != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			if token != "" {
				req.Header.Set(peer.TokenHeader, token)
			}
			resp, err := s.peerHTTP.Do(req)
			if err != nil {
				return
			}
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}()
	}
}

type peerSearchResp struct {
	Query    string         `json:"query"`
	Cached   bool           `json:"cached"`
	Results  []music.Result `json:"results"`
	Errors   []string       `json:"errors"`
	At       int64          `json:"at"`
	Stamp    string         `json:"stamp"`
	sharedBy string
}

// sharedSearch 并发问所有在线且共享的对端：谁有缓存，用谁的结果。
// 全都没有就返回空，让调用方去现搜（同一台机器不会重复搜两次）。
func (s *Server) sharedSearch(ctx context.Context, q string, limit int) ([]music.Result, []string, string, bool) {
	if s.o.Peers == nil {
		return nil, nil, "", false
	}
	token := strings.TrimSpace(s.o.Cfg.AuthToken)
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		best *peerSearchResp
	)
	for _, n := range s.o.Peers.Nodes() {
		if n.Self || !n.Online || !n.Shared || strings.TrimSpace(n.URL) == "" {
			continue
		}
		n := n
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, cancel := context.WithTimeout(ctx, peerSearchTimeout)
			defer cancel()
			u := s.o.Peers.URL(n.URL, token, "/api/search/shared?q="+url.QueryEscape(q)+"&limit="+strconv.Itoa(limit))
			req, err := http.NewRequestWithContext(c, http.MethodGet, u, nil)
			if err != nil {
				return
			}
			if token != "" {
				req.Header.Set(peer.TokenHeader, token)
			}
			resp, err := s.peerHTTP.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			var out peerSearchResp
			if err := json.NewDecoder(io.LimitReader(resp.Body, maxPeerSearchBody)).Decode(&out); err != nil {
				return
			}
			if !out.Cached || len(out.Results) == 0 {
				return
			}
			out.sharedBy = n.Name
			mu.Lock()
			// 谁的结果多就用谁：先到的不一定更全，但至少有内容。
			if best == nil || len(out.Results) > len(best.Results) {
				best = &out
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if best == nil {
		return nil, nil, "", false
	}
	return best.Results, best.Errors, best.sharedBy, true
}
