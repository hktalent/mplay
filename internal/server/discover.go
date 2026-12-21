// discover.go 是「发现页」的三个只读接口（v3.5.0）：
//
//	GET  /api/charts       热门榜单（三家官方榜融合成热歌/新歌/飙升，10 分钟缓存）
//	GET  /api/trends       大家在搜（本机近 5 天搜索词 + 夜间任务采集的热词 Top N）
//	GET  /api/stats/top      听歌榜（本机播放次数 Top N）
//	GET  /api/stats/downloads 下载榜（本机入库次数 Top N）
//	POST /api/stats/play   前端开始播放时上报一次
//
// 榜单失败不返回 5xx：单个平台挂了就在该榜的 error 字段里说明，其余照常。
package server

import (
	"net/http"
	"strconv"
	"strings"
)

// seedTrends 是本机还没有搜索记录时的兜底热词，避免「大家在搜」一片空白。
var seedTrends = []string{
	"周杰伦", "林俊杰", "晴天", "稻香", "孤勇者", "起风了",
	"后来", "演员", "泡沫", "夜曲", "七里香", "告白气球",
}

func (s *Server) handleCharts(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 30
	}
	if limit > 60 {
		limit = 60
	}
	charts := s.o.Search.Charts(r.Context(), limit)
	// 前端只拿能直接播的：没有稳定地址、十几秒片段的榜单项直接剔除，
	// 并重排名次，避免点开才发现放不了。
	for ci := range charts {
		items := charts[ci].Items[:0]
		for _, it := range charts[ci].Items {
			if strings.TrimSpace(it.Stream) == "" {
				continue
			}
			if it.Duration > 0 && it.Duration < 45 {
				continue
			}
			it.Rank = len(items) + 1
			items = append(items, it)
		}
		charts[ci].Items = items
	}
	writeJSON(w, http.StatusOK, map[string]any{"charts": charts})
	// 页面拿到数据后再悄悄把每榜前 10 首入库；用户不需要知道「缓存」这回事。
	go s.autoSaveCharts(charts)
}

func (s *Server) handleTrends(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 30 {
		limit = 12
	}
	items := s.insights.Trends(limit)
	seeded := false
	if len(items) == 0 {
		seeded = true
		for _, q := range seedTrends {
			if len(items) >= limit {
				break
			}
			items = append(items, trendEntry{Query: q})
		}
	}
	// 只把展示需要的字段发出去：source/harvestDay 是内部统计标记，
	// 前端不关心，也没必要出现在接口里。
	type trendView struct {
		Query  string `json:"query"`
		Count  int    `json:"count"`
		LastAt int64  `json:"lastAt"`
	}
	view := make([]trendView, 0, len(items))
	for _, it := range items {
		view = append(view, trendView{Query: it.Query, Count: it.Count, LastAt: it.LastAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  view,
		"seeded": seeded,
		"window": "5d",
	})
}

func (s *Server) handlePlayStat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key    string `json:"key"`
		Title  string `json:"title"`
		Artist string `json:"artist"`
		Source string `json:"source"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Artist = strings.TrimSpace(in.Artist)
	if in.Key == "" && in.Title == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 key 或 title"})
		return
	}
	s.insights.recordPlay(in.Key, in.Title, in.Artist, in.Source)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTopPlayed(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items := s.insights.Top(limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handlePlaysBulk 给「预加载」用：一次问清楚当前列表里每首歌我听了几次。
// 只读，不写盘；没有账号（单人模式）时按 "local" 那一份算。
func (s *Server) handlePlaysBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	if len(req.IDs) > 1200 {
		req.IDs = req.IDs[:1200]
	}
	uid := s.userID(r)
	if uid == "" {
		uid = "local"
	}
	plays := map[string]int{}
	if s.prog != nil {
		plays = s.prog.PlaysFor(uid, req.IDs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"plays": plays})
}

func (s *Server) handleTopDownloaded(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items := s.insights.Downloads(limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
