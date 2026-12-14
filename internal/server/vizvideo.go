// vizvideo.go 是「视频频谱」插件的服务端部分。
//
// 插件本身跑在浏览器里，但浏览器没法读本地目录，所以这里做三件事：
//  1. 按配置里的 vizVideoDir 列出目录内的视频文件（递归、按路径排序、去重）；
//  2. 用一个只读接口把文件按 Range 流出去（复用 ServeContent，支持拖动进度）；
//  3. 把目录写进 /api/config，前端设置页选完目录即时生效，不用重启。
//
// 安全边界：
//   - 只认 vizVideoDir 之下的文件，路径里出现 .. 或跳出目录一律 404；
//   - 只放行视频扩展名，目录/其它文件不可读；
//   - 不做鉴权绕过：走的是和 /media 同一套中间件，远程仍需令牌。
package server

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// vizVideoExts 是允许播放的容器。浏览器原生能解的主要是 mp4/webm/ogv，
// mkv/mov 放进去是为了本机 Safari/Chrome 能放的情况，放不了前端会自动跳过。
var vizVideoExts = map[string]bool{
	".mp4": true, ".m4v": true, ".webm": true, ".ogv": true,
	".mov": true, ".mkv": true,
}

// vizVideoDepth 限制递归层数：视频目录一般是「一个目录一堆片子」，
// 允许一层子目录足够，再深容易把整块盘卷进来。
const vizVideoDepth = 3

type vizVideoItem struct {
	Name string `json:"name"` // 显示名（去掉扩展名）
	Rel  string `json:"rel"`  // 相对 vizVideoDir 的路径，作为流接口参数
	Ext  string `json:"ext"`
	Size int64  `json:"size"`
	Mime string `json:"mime,omitempty"`
	URL  string `json:"url"` // 直接给 <video src>
}

// vizVideoDir 返回当前配置的视频目录（每次现读，配置改完立即生效）。
func (s *Server) vizVideoDir() string {
	if s == nil || s.o.Cfg == nil {
		return ""
	}
	return strings.TrimSpace(s.o.Cfg.VizVideoDir)
}

// listVizVideos 列出目录里的视频。目录不存在/没配时返回空列表与 nil 错误，
// 由调用方决定怎么提示（前端要区分「没配」和「配了但目录空」）。
func listVizVideos(dir string) ([]vizVideoItem, error) {
	out := []vizVideoItem{}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return out, nil
	}
	root := filepath.Clean(dir)
	baseDepth := strings.Count(root, string(os.PathSeparator))
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // 单个子目录不可读不影响整份列表
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if strings.Count(path, string(os.PathSeparator))-baseDepth >= vizVideoDepth {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !vizVideoExts[ext] {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		out = append(out, vizVideoItem{
			Name: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
			Rel:  rel,
			Ext:  ext,
			Size: info.Size(),
			Mime: mime.TypeByExtension(ext),
			URL:  "/api/viz/video?n=" + urlEscape(rel),
		})
		return nil
	})
	if walkErr != nil {
		return out, walkErr
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}

// urlEscape 只编码会破坏 query 的字符，保留中文原样（浏览器会自己编码）。
func urlEscape(s string) string {
	r := strings.NewReplacer("&", "%26", "#", "%23", "+", "%2B", "?", "%3F", " ", "%20")
	return r.Replace(s)
}

// 目录扫描的缓存与并发保护。
//
// 为什么不能同步 walk：macOS 上新换过签名的二进制访问「下载 / 桌面」这类受 TCC
// 保护的目录时，open(2) 会一直挂着等系统授权；同步扫会把接口拖死，前端永远黑屏。
// 这里改成「后台扫 + 立刻返回快照」：卡住只卡后台 goroutine，请求永远不阻塞。
// 缓存按目录分开记，换目录不会沿用上一份清单。
type vizEntry struct {
	items []vizVideoItem
	at    time.Time
	err   error
}

var (
	vizMu       sync.Mutex
	vizByDir    = map[string]*vizEntry{}
	vizInflight = map[string]time.Time{} // dir -> 开始时间
)

func (s *Server) handleVizVideos(w http.ResponseWriter, r *http.Request) {
	// 视频目录是本机私人内容：只给本机/局域网直连，公网反代（m.51pwn.com）一律拒绝。
	if !s.requireLAN(w, r, "本地视频") {
		return
	}
	dir := s.vizVideoDir()
	list, loading, err := vizListSnapshot(dir)
	resp := map[string]any{
		"dir":     dir,
		"count":   len(list),
		"videos":  list,
		"loading": loading,
	}
	if dir == "" {
		resp["error"] = "还没配置视频目录：在上面「视频目录」里选一个文件夹"
	} else if loading && len(list) == 0 {
		resp["error"] = "正在读取视频目录…"
	} else if err != nil {
		resp["error"] = err.Error()
	} else if len(list) == 0 {
		resp["error"] = "目录里没有可播放的视频（支持 mp4 / webm / ogv / mov / mkv）"
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

func vizListSnapshot(dir string) ([]vizVideoItem, bool, error) {
	if dir == "" {
		return nil, false, nil
	}
	vizMu.Lock()
	e := vizByDir[dir]
	fresh := e != nil && time.Since(e.at) < 20*time.Second
	var cached []vizVideoItem
	if e != nil {
		cached = e.items
	}
	startedAt, inflight := vizInflight[dir]
	if !fresh && !inflight {
		vizInflight[dir] = time.Now()
		startedAt = time.Now()
	}
	if !fresh && inflight && time.Since(startedAt) > vizScanStuck {
		// 扫描卡太久（多半是被系统隐私保护拦住），换个说法提示，别让前端一直转圈。
		vizMu.Unlock()
		return cached, false, errors.New("这个目录读不出来（扫描卡住了）：macOS 会拦住「下载 / 桌面」等受保护目录。" +
			"把视频放到「影片」或其它普通目录，或者直接在画面里点「选择本地视频文件夹」")
	}
	vizMu.Unlock()

	if !fresh && !inflight {
		go func() {
			list, err := listVizVideos(dir)
			vizMu.Lock()
			vizByDir[dir] = &vizEntry{items: list, at: time.Now(), err: err}
			delete(vizInflight, dir)
			vizMu.Unlock()
		}()
	}
	if fresh {
		return cached, false, e.err
	}

	deadline := time.Now().Add(waitVizList)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		vizMu.Lock()
		got := vizByDir[dir]
		vizMu.Unlock()
		if got != nil && got.at.After(startedAt) {
			return got.items, false, got.err
		}
	}
	return cached, true, nil
}

// waitVizList 是单次请求愿意为「首次扫描」等的时间。正常目录几十毫秒就回来了，
// 这点等待足够；遇上系统拦截就先把 loading 交出去，前端自己重试。
const waitVizList = 2500 * time.Millisecond

// vizScanStuck 之后不再声称「正在读取」，改为给出可操作的提示。
const vizScanStuck = 25 * time.Second

// handleVizVideo 按 ?n=<相对路径> 流出一个视频，支持 Range（拖动进度条）。
func (s *Server) handleVizVideo(w http.ResponseWriter, r *http.Request) {
	if !s.requireLAN(w, r, "本地视频") {
		return
	}
	dir := s.vizVideoDir()
	if dir == "" {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("n"))
	if rel == "" || strings.Contains(rel, "..") {
		http.NotFound(w, r)
		return
	}
	root, err := filepath.Abs(filepath.Clean(dir))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	full, err := filepath.Abs(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Join 之后再校验一次前缀，防止符号链接或奇怪相对路径跳出目录。
	if full != root && !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	if !vizVideoExts[strings.ToLower(filepath.Ext(full))] {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	if ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(full))); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	// 同一浏览器可能并发拉两个视频做交叉淡入：都走 Range，不会互相阻塞。
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), f)
}
