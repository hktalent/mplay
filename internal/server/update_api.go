package server

import (
	"errors"
	"net/http"
	"os"
	"time"
)

// handleUpdateStatus 返回当前版本 / 最新版本 / 是否有更新。
// 桌面版第一次问会打 GitHub，之后 10 分钟内走缓存；?refresh=1 强刷。
func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if s.o.Upd == nil || !s.o.Upd.Enabled {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"current": s.o.Version,
			"reason":  "自动更新只对桌面版启用（服务端/容器版请用发布包或 git pull 升级）",
		})
		return
	}
	st, err := s.o.Upd.Check(r.Context(), r.URL.Query().Get("refresh") == "1")
	if err != nil {
		st.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, st)
}

// handleUpdateApply 下载并覆盖当前程序，然后退出让重启脚本接管。
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if s.o.Upd == nil || !s.o.Upd.Enabled {
		errJSON(w, http.StatusForbidden, errors.New("当前运行方式不支持自动更新"), "")
		return
	}
	if !s.o.Desktop || !isLocal(r) {
		errJSON(w, http.StatusForbidden, errors.New("为避免远程覆盖，自动更新只允许在桌面版本机操作"), "")
		return
	}
	st, err := s.o.Upd.Apply(r.Context())
	if err != nil {
		errJSON(w, http.StatusInternalServerError, err, "更新失败，可稍后重试或手动下载发布包")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"from":    s.o.Upd.Current,
		"to":      st.Latest,
		"message": "已写入新版本，正在重启…",
	})
	// 给响应一点时间发出去，再退出：重启脚本会等 PID 消失后拉起新程序。
	go func() {
		time.Sleep(800 * time.Millisecond)
		os.Exit(0)
	}()
}
