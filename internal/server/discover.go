// discover.go 是「发现页」的三个只读接口（v3.5.0）：
//
//	GET  /api/charts       热门榜单（三家官方榜融合成热歌/新歌/飙升，10 分钟缓存）
//	GET  /api/trends       大家在搜（本机近 7 天搜索词 Top N）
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
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  items,
		"seeded": seeded,
		"window": "7d",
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

func (s *Server) handleTopDownloaded(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items := s.insights.Downloads(limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
