// errlog.go 是「浏览器端报错上报」（v3.4.11）。
//
// 为什么需要它：老 Safari 上出了问题，用户只能看到「点了没反应」，开发者拿不到
// 任何线索。这里收一条来自页面的错误/里程碑，落到缓存目录的 client-errors.log，
// 一行一条 JSON，直接 tail 就能复盘。
//
// 这是匿名、无鉴权的接口（登录前也可能是它先坏），所以刻意做得很难被刷：
//   - body 上限 16KB，字段全部截断；
//   - 单 IP 每分钟 10 条、全局每分钟 120 条，超了直接丢（不报错，避免打点自身变成负担）；
//   - 只 append 到本地日志文件，不返回任何服务器信息。
package server

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type clientErrReq struct {
	Kind  string `json:"kind"`  // boot | error | promise | media | stage
	Msg   string `json:"msg"`   // 错误消息或里程碑名
	Stack string `json:"stack"` // 可选的调用栈（只留前 1200 字）
	URL   string `json:"url"`   // 出错时的页面地址
	Stage string `json:"stage"` // 应用自己标的状态（哪一步）
	App   string `json:"app"`   // 版本号
	UA    string `json:"ua"`
}

type rateBucket struct {
	window int64
	count  int
}

var errLogLimiter = struct {
	mu    sync.Mutex
	byIP  map[string]*rateBucket
	all   *rateBucket
	lastG int64
}{byIP: map[string]*rateBucket{}}

// allowErrLog 做一次极简令牌桶：够用且不需要后台清理协程。
func allowErrLog(ip string) bool {
	now := time.Now().Unix()
	errLogLimiter.mu.Lock()
	defer errLogLimiter.mu.Unlock()
	if errLogLimiter.all == nil || now-errLogLimiter.all.window >= 60 {
		errLogLimiter.all = &rateBucket{window: now}
	}
	if errLogLimiter.all.count >= 120 {
		return false
	}
	b := errLogLimiter.byIP[ip]
	if b == nil || now-b.window >= 60 {
		b = &rateBucket{window: now}
		errLogLimiter.byIP[ip] = b
	}
	if b.count >= 10 {
		return false
	}
	b.count++
	errLogLimiter.all.count++
	// 顺手清掉过期 IP，避免 map 无限涨
	if now-errLogLimiter.lastG > 300 {
		errLogLimiter.lastG = now
		for k, v := range errLogLimiter.byIP {
			if now-v.window > 300 {
				delete(errLogLimiter.byIP, k)
			}
		}
	}
	return true
}

func (s *Server) handleClientError(w http.ResponseWriter, r *http.Request) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if !allowErrLog(ip) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var req clientErrReq
	if err := decodeBodyLimit(r, &req, 16<<10); err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	line := map[string]any{
		"at":    time.Now().Format("2006-01-02 15:04:05"),
		"kind":  clip(req.Kind, 24),
		"msg":   clip(req.Msg, 500),
		"stack": clip(req.Stack, 1400),
		"url":   clip(req.URL, 300),
		"stage": clip(req.Stage, 200),
		"app":   clip(req.App, 40),
		"ua":    clip(req.UA, 300),
		"ip":    ip,
	}
	b, mErr := json.Marshal(line)
	if mErr == nil {
		s.writeClientErrLog(string(b) + "\n")
	}
	// 本地调试时也打一份到 stdout（prod.log 里能直接看到）
	log.Printf("[mplay] client %v: %v %v", line["kind"], line["msg"], line["stage"])
	w.WriteHeader(http.StatusNoContent)
}

// writeClientErrLog 追加写缓存目录下的 client-errors.log，超过 4MB 轮转一次。
func (s *Server) writeClientErrLog(line string) {
	if s.o.Lib == nil {
		return
	}
	p := filepath.Join(s.o.Lib.CacheDir(), "client-errors.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 4<<20 {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(strings.TrimRight(line, "\n") + "\n")
}
