package server

import (
	"net/http"
	"strings"
)

// handleDownloadBatch 接收前端勾选的多条结果，立刻返回 job id，下载在后台跑。
func (s *Server) handleDownloadBatch(w http.ResponseWriter, r *http.Request) {
	if s.dl == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "下载队列未初始化（没有曲库）"})
		return
	}
	var in struct {
		Items []downloadReq `json:"items"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误: " + err.Error()})
		return
	}
	job, err := s.dl.startBatch(in.Items, "batch", "", true)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "jobId": job.ID, "total": job.Total})
}

func (s *Server) handleDownloadBatchStatus(w http.ResponseWriter, r *http.Request) {
	if s.dl == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "下载队列未初始化"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	job, ok := s.dl.snapshot(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "任务不存在或已过期"})
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDownloadJobs(w http.ResponseWriter, r *http.Request) {
	if s.dl == nil {
		writeJSON(w, http.StatusOK, map[string]any{"jobs": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.dl.list()})
}
