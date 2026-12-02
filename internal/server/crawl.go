package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/hktalent/mplay/internal/crawl"
)

// 后台爬虫（v2.1.1）：把酷我搜索结果攒成按 30MiB 自动滚动的 JSONL 分片库。
// 抓取完全异步，起停只走这三个接口，不阻塞任何播放请求。

func (s *Server) handleCrawlStatus(w http.ResponseWriter, r *http.Request) {
	if s.crawl == nil {
		writeJSON(w, http.StatusOK, map[string]any{"supported": false})
		return
	}
	st := s.crawl.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"supported":       true,
		"running":         st.Running,
		"query":           st.Query,
		"queryIndex":      st.QueryIndex,
		"queryTotal":      st.QueryTotal,
		"page":            st.Page,
		"pages":           st.Pages,
		"fetched":         st.Fetched,
		"saved":           st.Saved,
		"skipped":         st.Skipped,
		"errors":          st.Errors,
		"max":             st.Max,
		"startedAt":       st.StartedAt,
		"updatedAt":       st.UpdatedAt,
		"lastError":       st.LastError,
		"finishNote":      st.FinishNote,
		"source":          st.Source,
		"shardLimitBytes": st.ShardLimit,
		"store": map[string]any{
			"dir":      st.Store.Dir,
			"total":    st.Store.Total,
			"bytes":    st.Store.Bytes,
			"maxBytes": st.Store.MaxBytes,
			"shards":   st.Store.Shards,
		},
	})
}

type crawlStartReq struct {
	Queries json.RawMessage `json:"queries"`
	Pages   int             `json:"pages"`
	Max     int             `json:"max"`
	DelayMS int             `json:"delayMs"`
}

func (s *Server) handleCrawlStart(w http.ResponseWriter, r *http.Request) {
	if s.crawl == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "爬虫未启用"})
		return
	}
	var req crawlStartReq
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	}
	queries := parseQueryList(req.Queries)
	err := s.crawl.Start(crawl.Options{
		Queries: queries,
		Pages:   req.Pages,
		Max:     req.Max,
		DelayMS: req.DelayMS,
	})
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *Server) handleCrawlStop(w http.ResponseWriter, r *http.Request) {
	if s.crawl == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "爬虫未启用"})
		return
	}
	s.crawl.Stop()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// parseQueryList 同时接受字符串（按换行/逗号切）与字符串数组，
// 前端用一个 textarea 就够，不用为格式打架。
func parseQueryList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		out := make([]string, 0, len(arr))
		for _, q := range arr {
			if q = strings.TrimSpace(q); q != "" {
				out = append(out, q)
			}
		}
		return out
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		fields := strings.FieldsFunc(one, func(c rune) bool {
			return c == '\n' || c == '\r' || c == ',' || c == '，' || c == ';' || c == '；'
		})
		out := make([]string, 0, len(fields))
		for _, q := range fields {
			if q = strings.TrimSpace(q); q != "" {
				out = append(out, q)
			}
		}
		return out
	}
	return nil
}
