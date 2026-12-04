// download.go 处理「把在线歌曲存进曲库」（v2.0.0）。
//
// 三个必须守住的点：
//  1. SSRF：只允许 http/https 的公网地址（netguard.CheckURL），也不接受 file://；
//  2. 完整性：先写临时文件、确认是音频、补好 ID3 标签，最后 rename；失败一律清理；
//  3. 可见性：落盘后立刻 media.Library.AddFile 进索引，别的实例下一次快照就能看到，
//     不需要等全量扫描。
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/music"
	"github.com/hktalent/mplay/internal/netguard"
	"github.com/hktalent/mplay/internal/peer"
)

const (
	maxDownloadBytes = 400 << 20 // 400MB：足以容纳无损单曲，也防被打爆磁盘
	maxCoverBytes    = 4 << 20
	downloadTimeout  = 5 * time.Minute
)

var downloadClient = &http.Client{
	Timeout: downloadTimeout,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	},
	// 跳转目标也要过 netguard：只检查第一跳的话，一个公网地址 302 到
	// http://127.0.0.1/ 就能绕过 SSRF 防线。每一跳都验。
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("跳转次数过多")
		}
		return netguard.CheckURL(req.Context(), req.URL.String())
	},
}

type downloadReq struct {
	Kind     string  `json:"kind"` // kuwo | url | library
	Key      string  `json:"key"`  // 搜索结果缓存 key（如 kuwo:228908），换源时用
	ID       string  `json:"id"`   // library：曲库媒体 ID
	RID      string  `json:"rid"`
	URL      string  `json:"url"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Cover    string  `json:"cover"`
	Source   string  `json:"source"`
	Duration float64 `json:"duration"`
}

// handleDownload 把一个在线地址落成本地文件，并立刻编进曲库。
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	var req downloadReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误: " + err.Error()})
		return
	}
	out, err := s.downloadOne(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	// 直连和 P2P 都没取到：任务已经在服务器后台排队，202 让前端把话说明白，
	// 而不是假装成功、也不是抛一个用户无法处理的失败。
	if out.Queued {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":     true,
			"queued": true,
			"jobId":  out.JobID,
			"note":   out.Note,
		})
		return
	}
	note := "已入库，所有同令牌实例刷新曲库即可看到"
	if out.Note != "" {
		note = out.Note + "；已入库"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"entry":    out.Entry,
		"size":     out.Size,
		"path":     redactPath(out.Path, isLocal(r)),
		"library":  true,
		"existing": out.Existing,
		"note":     note,
	})
}

// handleDownloadPrepare 是浏览器「另存为」的统一入口：
// 先跑完全部取源（本地曲库 / 各音源 / P2P），拿到一份已经校验可播放的本地文件，
// 再把媒体 ID 和一次性下载地址交给前端。前端用 File System Access API 直接流式写入
// 用户选好的文件，浏览器不支持时退回带 Content-Disposition: attachment 的地址。
func (s *Server) handleDownloadPrepare(w http.ResponseWriter, r *http.Request) {
	var req downloadReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误: " + err.Error()})
		return
	}
	out, err := s.downloadOne(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	if out.Queued {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok": true, "queued": true, "jobId": out.JobID, "note": out.Note,
		})
		return
	}
	e := out.Entry
	if e.ID == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "已取到文件但没有可下载的媒体 ID"})
		return
	}
	name := e.Name
	if name == "" {
		name = suggestName(req.Title, req.Artist, e.Ext)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"id":       e.ID,
		"url":      "/media/" + url.PathEscape(e.ID) + "?download=1",
		"name":     name,
		"ext":      e.Ext,
		"size":     out.Size,
		"existing": out.Existing,
		"note":     out.Note,
	})
}

// proxyStreamPrefix 把「本机代理流」前缀映射到音源名。
var proxyStreamPrefix = []struct{ prefix, source string }{
	{"/api/kuwo/stream/", "kuwo"},
	{"/api/kugou/stream/", "kugou"},
	{"/api/netease/stream/", "netease"},
	{"/api/gequbao/stream/", "gequbao"},
}

// proxyStreamInfo 是代理流解析结果：真实直链对应的音源与需要告知用户的说明。
type proxyStreamInfo struct{ source, note, key string }

// dlCandidate 是一份可尝试的音频地址：真实直链 + 需要告诉用户的换源说明。
type dlCandidate struct {
	url  string
	note string
	peer *peerHit
}

// resolveProxyStream 识别 /api/<source>/stream/<id> 这种本机代理地址，解析成真实直链。
// 相对路径、以及指向本机/任意实例的同型路径都接受：路径里前缀后面的那段就是音源 ID，
// 与播放时走的是同一套解析器，所以下载和播放不会出现「能播不能存」。
func (s *Server) resolveProxyStream(ctx context.Context, raw string) (string, proxyStreamInfo, bool, error) {
	if s.o.Search == nil {
		return "", proxyStreamInfo{}, false, nil
	}
	path := raw
	if i := strings.Index(path, "://"); i >= 0 {
		if u, err := url.Parse(path); err == nil {
			path = u.EscapedPath()
		}
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	for _, p := range proxyStreamPrefix {
		if !strings.HasPrefix(path, p.prefix) {
			continue
		}
		id := strings.TrimPrefix(path, p.prefix)
		if id == "" || strings.Contains(id, "/") {
			return "", proxyStreamInfo{}, false, fmt.Errorf("无效的下载地址: %s", raw)
		}
		if !s.o.Cfg.EnableKuwo && p.source == "kuwo" {
			return "", proxyStreamInfo{}, false, errors.New("酷我音源已在设置里关闭")
		}
		rctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		direct, note, err := s.resolveSourceWithFallback(rctx, p.source, id)
		if err != nil {
			return "", proxyStreamInfo{}, false, fmt.Errorf("解析%s直链失败: %w", p.source, err)
		}
		return direct, proxyStreamInfo{source: p.source, note: note, key: p.source + ":" + id}, true, nil
	}
	return "", proxyStreamInfo{}, false, nil
}

// sourceLabel 把内部音源 id 换成用户看得懂的名字（提示语里用）。
func sourceLabel(source string) string {
	switch source {
	case "kuwo":
		return "酷我"
	case "kugou":
		return "酷狗"
	case "netease":
		return "网易云"
	case "gequbao":
		return "歌曲宝"
	}
	return source
}

// resolveSourceWithFallback 解析某个音源的直链；如果这首只给客户端提示音/拿不到地址，
// 就用同曲的其它音源兜底——和播放时 serveOnlineAudio 的换源逻辑保持一致，
// 这样「能播就能下」，不会出现播放换了源、下载却直接报错。
func (s *Server) resolveSourceWithFallback(ctx context.Context, source, id string) (string, string, error) {
	if s.o.Search == nil {
		return "", "", errors.New("搜索服务未启用")
	}
	var (
		link string
		err  error
	)
	switch source {
	case "kuwo":
		link, err = s.o.Search.ResolveKuwo(ctx, id)
	case "kugou":
		link, err = s.o.Search.ResolveKugou(ctx, id)
	case "netease":
		link, err = s.o.Search.ResolveNetease(ctx, id)
	case "gequbao":
		link, err = s.o.Search.ResolveGequbao(ctx, id)
	default:
		return "", "", fmt.Errorf("不支持的音源: %s", source)
	}
	if err == nil && link != "" {
		return link, "", nil
	}
	fb, ferr := s.o.Search.FallbackStream(ctx, source+":"+id)
	if ferr != nil || fb.Link == "" {
		if err != nil {
			return "", "", err
		}
		return "", "", errors.New("没有可用的音频地址")
	}
	return fb.Link, "这首在" + sourceLabel(source) + "只给客户端提示音，已改用" + fb.Source + "的版本", nil
}

// downloadOutcome 是一次单曲落盘的结果，HTTP 与后台队列共用。
type downloadOutcome struct {
	Entry    media.Entry
	Path     string
	Size     int64
	Existing bool
	Queued   bool   // 直连和 P2P 都取不到，已交给后台队列重试
	JobID    string // Queued 时对应的后台任务
	Note     string // 换源/P2P/排队等需要告知用户的说明
}

// downloadOne 是「解析 → 下载 → 补标签 → 入库」的单一实现。
// 同步 /api/download 和后台批量队列都走这里，保证文件名、复用和校验一致。
func (s *Server) downloadOne(ctx context.Context, req downloadReq) (downloadOutcome, error) {
	return s.downloadOneOpts(ctx, req, true)
}

// downloadOneNoQueue 给后台队列用：失败就如实失败，绝不再入队，否则任务会自己复制自己。
func (s *Server) downloadOneNoQueue(ctx context.Context, req downloadReq) (downloadOutcome, error) {
	return s.downloadOneOpts(ctx, req, false)
}

// downloadOneOpts 的取源顺序，对应「当前模式取不到就别硬失败」这件事：
//  1. 曲库里已有同曲（按 ID，或同标题+歌手）→ 直接复用，不重复落盘；
//  2. 三路并行：当前音源/直链、其它音源候选、在线对端共享曲库；
//  3. 三路都取不到 → 交给后台队列排队重试，前端立刻看到「已排队」而不是一句生硬的失败。
func (s *Server) downloadOneOpts(ctx context.Context, req downloadReq, allowQueue bool) (downloadOutcome, error) {
	if s.o.Lib == nil {
		return downloadOutcome{}, errors.New("当前实例没有曲库，无法下载入库")
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "url"
	}

	// 本地曲库是第一优先级：按 ID 命中时不用解析、不用联网，直接拿现有文件。
	if id := strings.TrimSpace(req.ID); id != "" {
		if e, ok := s.o.Lib.Get(id); ok {
			if st, err := os.Stat(e.Path); err == nil && !st.IsDir() {
				s.insights.recordDownload(e.Title, e.Artist, req.Source)
				return downloadOutcome{Entry: e, Path: e.Path, Size: e.Size, Existing: true, Note: "曲库里已有这份文件，直接复用"}, nil
			}
		}
	}
	// 已经下过同一首（同标题+同歌手且文件还在）就直接复用：
	// 在线搜索是「永久共享」的，没必要每次搜索都多存一份。
	if req.Title != "" {
		if e, ok := s.findExistingDownload(req.Title, req.Artist); ok {
			s.insights.recordDownload(req.Title, req.Artist, req.Source)
			return downloadOutcome{Entry: e, Path: e.Path, Size: e.Size, Existing: true, Note: "曲库里已有这份文件，直接复用"}, nil
		}
	}

	dir := s.downloadDir()
	if dir == "" {
		return downloadOutcome{}, errors.New("没有可写的下载目录（在设置里指定媒体目录或下载目录）")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return downloadOutcome{}, fmt.Errorf("创建下载目录失败: %w", err)
	}
	// 服务器上已经落地过、但还没进索引的文件也直接复用：扫描延迟、实例重启、
	// 手工放进下载目录都会出现「文件在盘上，曲库还没有」的情况。
	if req.Title != "" {
		if e, ok := s.findLandedDownload(dir, req.Title, req.Artist); ok {
			s.insights.recordDownload(req.Title, req.Artist, req.Source)
			return downloadOutcome{Entry: e, Path: e.Path, Size: e.Size, Existing: true, Note: "服务器上已有这份文件，直接复用"}, nil
		}
	}

	var (
		first  func(context.Context) (dlCandidate, bool)
		srcKey string
	)
	switch kind {
	case "kuwo":
		if !s.o.Cfg.EnableKuwo {
			return downloadOutcome{}, errors.New("酷我音源已在设置里关闭")
		}
		rid, ok := music.KuwoRID(req.RID)
		if !ok {
			return downloadOutcome{}, errors.New("无效的酷我歌曲 ID")
		}
		srcKey = "kuwo:" + rid
		if req.Source == "" {
			req.Source = "kuwo"
		}
		first = func(rctx context.Context) (dlCandidate, bool) {
			c, cancel := context.WithTimeout(rctx, 25*time.Second)
			defer cancel()
			u, note, err := s.resolveSourceWithFallback(c, "kuwo", rid)
			if err != nil || u == "" {
				return dlCandidate{}, false
			}
			return dlCandidate{url: u, note: note}, true
		}
	case "url":
		raw := strings.TrimSpace(req.URL)
		if raw == "" {
			return downloadOutcome{}, errors.New("缺少下载地址")
		}
		srcKey = proxyStreamKey(raw)
		if req.Key == "" {
			req.Key = srcKey
		}
		if src := strings.TrimSpace(req.Source); src == "" && srcKey != "" {
			req.Source = strings.SplitN(srcKey, ":", 2)[0]
		}
		first = func(rctx context.Context) (dlCandidate, bool) {
			// 搜索结果里的 stream 是本机代理地址（/api/kuwo/stream/<rid> 之类），
			// 播放走代理没问题，下载必须先在服务端换成签名直链。
			if direct, info, ok, err := s.resolveProxyStream(rctx, raw); err == nil && ok {
				return dlCandidate{url: direct, note: info.note}, true
			}
			if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
				return dlCandidate{url: raw}, true
			}
			return dlCandidate{}, false
		}
	case "library":
		// 本地没命中时，用标题+歌手继续走其它音源/P2P；没有标题就无从找起。
		if strings.TrimSpace(req.Title) == "" {
			return downloadOutcome{}, errors.New("曲库里没有这首歌，且缺少歌名，无法换源")
		}
	default:
		return downloadOutcome{}, fmt.Errorf("不支持的下载类型: %s", kind)
	}

	key := strings.TrimSpace(req.Key)
	if key == "" {
		key = srcKey
	}
	title, artist := req.Title, req.Artist
	fallback := func(rctx context.Context) []dlCandidate {
		return s.fallbackDownloadCandidates(rctx, key, title, artist, nil)
	}
	out, err := s.raceDownload(ctx, req, kind, dir, first, fallback, true)
	if err == nil {
		return out, nil
	}
	directErr := err

	// 后台排队：签名地址和网络都会恢复，用户不该为一次失败反复点。
	if allowQueue && s.dl != nil {
		// 同一首已经在排队/下载中就别再建一个任务，直接告诉用户在跑了。
		if jobID, ok := s.dl.hasPending(req.Title, req.Artist, req.RID); ok {
			return downloadOutcome{
				Queued: true,
				JobID:  jobID,
				Note:   "这首已经在服务器后台下载队列里，完成后会自动出现在曲库",
			}, nil
		}
		if job, err := s.dl.startBatch([]downloadReq{req}, "retry", strings.TrimSpace(req.Title), true); err == nil {
			return downloadOutcome{
				Queued: true,
				JobID:  job.ID,
				Note: "现在取不到音频（" + briefErr(directErr) + "），已交给服务器后台任务继续尝试，" +
					"稍后会自动出现在曲库",
			}, nil
		}
	}
	return downloadOutcome{}, directErr
}

// proxyStreamKey 只解析 /api/<source>/stream/<id> 的形式，不联网；
// 给换源逻辑一个稳定 key，避免在并发闭包里改 req 造成数据竞争。
func proxyStreamKey(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		if u, err := url.Parse(raw); err == nil {
			raw = u.EscapedPath()
		}
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	for _, p := range proxyStreamPrefix {
		if strings.HasPrefix(raw, p.prefix) {
			id := strings.TrimPrefix(raw, p.prefix)
			if id != "" && !strings.Contains(id, "/") {
				return p.source + ":" + id
			}
		}
	}
	return ""
}

// dlAttempt 是一路取源的结果；只有完整、可播放的音频才会进入 finishDownload。
type dlAttempt struct {
	path   string
	size   int64
	ext    string
	srcURL string
	note   string
	err    error
}

// raceDownload 同时启动三类来源：
//   - first：当前音源或用户给的直链；
//   - fallback：其它音源的同曲候选；
//   - P2P：所有在线对端里同一首的共享文件。
//
// 哪一路先拿到「完整且可播放」的文件，就用哪一路；其余请求立刻取消并删除临时文件。
// 这样不会出现「酷我解析卡 25 秒，其实对端早就有这份文件」的等待。
func (s *Server) raceDownload(ctx context.Context, req downloadReq, kind, dir string, first func(context.Context) (dlCandidate, bool), fallback func(context.Context) []dlCandidate, peers bool) (downloadOutcome, error) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan dlAttempt, 32)
	var fetchWG, planWG sync.WaitGroup
	var seenMu sync.Mutex
	seen := map[string]bool{}

	launch := func(c dlCandidate) {
		key := c.url
		if c.peer != nil {
			key = "peer:" + c.peer.node.Config.URL + ":" + c.peer.id
		}
		if key == "" {
			return
		}
		seenMu.Lock()
		if seen[key] {
			seenMu.Unlock()
			return
		}
		seen[key] = true
		seenMu.Unlock()

		fetchWG.Add(1)
		go func() {
			defer fetchWG.Done()
			if rctx.Err() != nil {
				return
			}
			var path string
			var size int64
			var ext string
			var err error
			if c.peer != nil {
				path, size, ext, err = s.fetchPeerToFile(rctx, *c.peer, dir, req.Title, req.Artist)
			} else {
				if err = netguard.CheckURL(rctx, c.url); err == nil {
					path, size, ext, err = s.fetchToFile(rctx, c.url, dir, req.Title, req.Artist)
				}
			}
			if err == nil {
				if perr := checkPlayableDownload(path, ext, req.Duration); perr != nil {
					_ = os.Remove(path)
					err = perr
				}
			}
			att := dlAttempt{path: path, size: size, ext: ext, srcURL: c.url, note: c.note, err: err}
			select {
			case ch <- att:
			case <-rctx.Done():
				if path != "" {
					_ = os.Remove(path)
				}
			}
		}()
	}

	if first != nil {
		planWG.Add(1)
		go func() {
			defer planWG.Done()
			if c, ok := first(rctx); ok {
				launch(c)
			}
		}()
	}
	if fallback != nil {
		planWG.Add(1)
		go func() {
			defer planWG.Done()
			for _, c := range fallback(rctx) {
				if rctx.Err() != nil {
					return
				}
				launch(c)
			}
		}()
	}
	if peers {
		planWG.Add(1)
		go func() {
			defer planWG.Done()
			for _, hit := range s.findPeerCopies(req.Title, req.Artist, req.Duration, 8) {
				h := hit
				launch(dlCandidate{peer: &h, note: "已从对端「" + h.peerName + "」的共享曲库取得"})
			}
		}()
	}
	go func() {
		planWG.Wait()
		fetchWG.Wait()
		close(ch)
	}()

	var last error
	for att := range ch {
		if att.err != nil {
			last = att.err
			continue
		}
		out, err := s.finishDownload(rctx, att.path, att.size, att.ext, req, kind, att.srcURL, att.note)
		if err == nil {
			cancel()
			// 已经完成但还没被消费的候选文件也要删掉，不能留在下载目录里。
			go func() {
				for x := range ch {
					if x.path != "" {
						_ = os.Remove(x.path)
					}
				}
			}()
			return out, nil
		}
		_ = os.Remove(att.path)
		last = err
	}
	if last == nil {
		last = errors.New("所有取源方式都失败")
	}
	return downloadOutcome{}, last
}

// checkPlayableDownload 是「得到能够播放的文件」的判据：
// 大小、文件头嗅探，以及在知道原曲时长时拒绝明显的试听残片。
func checkPlayableDownload(path, ext string, want float64) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() < music.MinAudioBytes {
		return fmt.Errorf("文件只有 %d KB，小于 200 KB，多半是提示音或试听残片", st.Size()/1024)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	head := make([]byte, 4096)
	n, _ := f.Read(head)
	f.Close()
	if !media.SniffAudio(head[:n]) {
		switch strings.ToLower(ext) {
		case ".mp4", ".m4v", ".mkv", ".webm", ".mov", ".avi", ".ts", ".flv", ".wmv":
			// 视频文件不要求音频嗅探通过；大小和后续 ffprobe/标签校验会兜底。
		default:
			return errors.New("下载到的内容不是可识别的音频")
		}
	}
	if want > 120 {
		if tags := media.ReadTags(path, ext); tags.Duration > 0 && tags.Duration < 60 {
			return fmt.Errorf("只返回了 %.0f 秒试听片段（完整时长约 %.0f 秒）", tags.Duration, want)
		}
	}
	return nil
}

// finishDownload 是「文件已经在磁盘上」之后的统一收尾：试听片段校验、补标签、编进曲库。
// 直连、P2P、后台任务三条路都走这里，避免某一条路忘了校验或忘了入库。
func (s *Server) finishDownload(ctx context.Context, path string, size int64, ext string, req downloadReq, kind, srcURL, note string) (downloadOutcome, error) {
	// 在线取源统一门槛：小于 200KB 的一律丢弃，避免提示音/试听残片入库。
	// 直连、P2P、后台任务最后都会走到这里，放在最前面兜底。
	if size < music.MinAudioBytes {
		_ = os.Remove(path)
		return downloadOutcome{}, fmt.Errorf("文件只有 %d KB，小于 200 KB，已丢弃", size/1024)
	}
	metaIn := media.ID3Meta{
		Title:  strings.TrimSpace(req.Title),
		Artist: strings.TrimSpace(req.Artist),
		Album:  strings.TrimSpace(req.Album),
		Extra:  map[string]string{"MPLAY_SOURCE": req.Source},
	}
	if kind == "kuwo" {
		metaIn.Extra["KUWO_RID"] = req.RID
		if srcURL != "" {
			metaIn.Extra["KUWO_URL"] = srcURL
		}
	}

	// 酷我对 VIP/付费曲目经常只给 11~30 秒的试听片段，却仍然返回 200 和
	// audio/mpeg。若不拦截，会把「11 秒的残片」当成整首歌永久入库，用户
	// 之后播放才发现不对。用搜索结果里的时长做一次粗校验：源时长明显超过
	// 一分钟，而文件不足 60 秒，就判定为试听片段并删除，让队列把这条标成
	// 可解释的失败（而不是静默存一份坏文件）。
	if req.Duration > 120 {
		if tags := media.ReadTags(path, ext); tags.Duration > 0 && tags.Duration < 60 {
			_ = os.Remove(path)
			return downloadOutcome{}, fmt.Errorf("只返回了 %.0f 秒试听片段（完整时长约 %.0f 秒），已丢弃，未入库", tags.Duration, req.Duration)
		}
	}

	// mp3 才有必要补标签；其它格式原样保留（不冒险改写容器）。
	if ext == ".mp3" {
		if cover := s.fetchCover(ctx, req.Cover); len(cover) > 0 {
			metaIn.Cover = cover
			metaIn.CoverMIME = sniffImageMIME(cover)
		}
		if metaIn.Title == "" || metaIn.Artist == "" {
			// 文件名里经常只有数字，标签里可能带真名：先读一遍再决定。
			tags := media.ReadTags(path, ext)
			if metaIn.Title == "" {
				metaIn.Title = tags.Title
			}
			if metaIn.Artist == "" {
				metaIn.Artist = tags.Artist
			}
			if metaIn.Album == "" {
				metaIn.Album = tags.Album
			}
			if metaIn.Cover == nil && len(tags.Cover) > 0 {
				metaIn.Cover = tags.Cover
				metaIn.CoverMIME = tags.CoverMIME
			}
		}
		if err := media.WriteMP3Tags(path, metaIn); err != nil {
			// 标签补不上不算致命：音频已落盘、曲库仍能识别，记一条日志即可。
			fmt.Fprintf(os.Stderr, "[mplay] 写入标签失败 %s: %v\n", path, err)
		}
	}

	entry, err := s.o.Lib.AddFile(path)
	if err != nil {
		return downloadOutcome{Path: path, Size: size}, fmt.Errorf("已下载但入库失败: %w", err)
	}
	s.insights.recordDownload(req.Title, req.Artist, req.Source)
	return downloadOutcome{Entry: entry, Path: path, Size: size, Note: note}, nil
}

// refererForURL 给各音源 CDN 带上必须的 Referer：歌曲宝给的是酷我 CDN，
// 不带 kuwo Referer 会 403；酷狗/网易云的部分地址也有同样的防盗链。
func refererForURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(host, "kuwo"):
		return "https://www.kuwo.cn/"
	case strings.Contains(host, "kugou"):
		return "https://www.kugou.com/"
	case strings.Contains(host, "163.com"), strings.Contains(host, "126.net"), strings.Contains(host, "127.net"):
		return "https://music.163.com/"
	case strings.Contains(host, "gequbao"):
		return "https://www.gequbao.com/"
	}
	return ""
}

// tryDownloadCandidates 逐个候选真下，只有完整落盘并入库才返回成功。
// 试听片段/403/断流都会删掉临时文件并继续下一个，避免「第一个候选失败=整首下载失败」。
func (s *Server) tryDownloadCandidates(ctx context.Context, cands []dlCandidate, tried map[string]bool, req downloadReq, kind, dir string) (downloadOutcome, error) {
	if tried == nil {
		tried = map[string]bool{}
	}
	var last error
	total := 0
	for _, c := range cands {
		if c.url == "" || tried[c.url] {
			continue
		}
		tried[c.url] = true
		total++
		if err := netguard.CheckURL(ctx, c.url); err != nil {
			last = fmt.Errorf("下载地址不可用: %w", err)
			continue
		}
		path, size, ext, err := s.fetchToFile(ctx, c.url, dir, req.Title, req.Artist)
		if err != nil {
			last = fmt.Errorf("直连下载失败: %w", err)
			continue
		}
		out, err := s.finishDownload(ctx, path, size, ext, req, kind, c.url, c.note)
		if err == nil {
			return out, nil
		}
		// 片段已在校验里删掉；换下一个候选，不把残片留在盘上。
		last = err
	}
	if last != nil {
		return downloadOutcome{}, last
	}
	if total == 0 {
		return downloadOutcome{}, errors.New("没有可尝试的音频地址")
	}
	return downloadOutcome{}, errors.New("候选音频都不可用")
}

// fallbackDownloadCandidates 用原曲 key 去其它音源搜同曲，返回多个可尝试的直链。
func (s *Server) fallbackDownloadCandidates(ctx context.Context, key, title, artist string, skip map[string]bool) []dlCandidate {
	key = strings.TrimSpace(key)
	if s.o.Search == nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var fbs []music.Fallback
	var err error
	if key != "" {
		fbs, err = s.o.Search.FallbackStreams(rctx, key, 6)
	}
	// 榜单/收藏/历史里的歌不在搜索结果缓存里，按歌名+歌手再找一遍。
	if len(fbs) == 0 {
		fbs, err = s.o.Search.FallbackStreamsFor(rctx, title, artist, 6)
	}
	if err != nil || len(fbs) == 0 {
		return nil
	}
	out := make([]dlCandidate, 0, len(fbs))
	for _, fb := range fbs {
		if fb.Link == "" || (skip != nil && skip[fb.Link]) {
			continue
		}
		label := fb.Source
		if label == "" {
			label = "其它音源"
		}
		out = append(out, dlCandidate{url: fb.Link, note: "原音源不可用，已改用" + label + "的版本"})
	}
	return out
}

// findLandedDownload 在下载目录里找已经落地、但可能还没进索引的同曲文件。
// 先比标签，再退化为文件名包含歌名/歌手，命中后补进曲库直接复用，不重复下载。
func (s *Server) findLandedDownload(dir, title, artist string) (media.Entry, bool) {
	nt := normName(title)
	if nt == "" || dir == "" {
		return media.Entry{}, false
	}
	na := normName(artist)
	items, err := os.ReadDir(dir)
	if err != nil {
		return media.Entry{}, false
	}
	for _, de := range items {
		if de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(de.Name()))
		switch ext {
		case ".mp3", ".m4a", ".aac", ".flac", ".ogg", ".wav", ".opus":
		default:
			continue
		}
		path := filepath.Join(dir, de.Name())
		tags := media.ReadTags(path, ext)
		byTag := normName(tags.Title) == nt && (na == "" || normName(tags.Artist) == na)
		base := normName(strings.TrimSuffix(de.Name(), ext))
		byName := strings.Contains(base, nt) && (na == "" || strings.Contains(base, na))
		if !byTag && !byName {
			continue
		}
		if e, err := s.o.Lib.AddFile(path); err == nil {
			return e, true
		}
	}
	return media.Entry{}, false
}

// briefErr 把一段可能很长的错误压成适合放进提示语的一句话。
func briefErr(err error) string {
	if err == nil {
		return "原因未知"
	}
	msg := strings.TrimSpace(err.Error())
	msg = strings.TrimPrefix(msg, "直连下载失败: ")
	msg = strings.TrimPrefix(msg, "解析酷我直链失败: ")
	for _, cut := range []string{"（", "；", "：", ": "} {
		if i := strings.Index(msg, cut); i > 0 && i < 60 {
			return strings.TrimSpace(msg[:i])
		}
	}
	if len([]rune(msg)) > 60 {
		return string([]rune(msg)[:60]) + "…"
	}
	return msg
}

// peerHit 是一次 P2P 命中：对端节点、它在对端自己的曲目 ID、以及快照里那条记录。
type peerHit struct {
	node     *peer.Node
	id       string
	peerName string
	entry    media.Entry
}

// findPeerCopies 在在线对端的共享曲库里找同一首（标题+歌手，时长相差不超过 15%），
// 返回最多 limit 份。下载会把这些候选和音源候选一起并发尝试，对端越多命中越快。
func (s *Server) findPeerCopies(title, artist string, want float64, limit int) []peerHit {
	if s.o.Peers == nil || limit <= 0 {
		return nil
	}
	nt := normName(title)
	if nt == "" {
		return nil
	}
	na := normName(artist)
	seen := map[string]bool{}
	out := make([]peerHit, 0, limit)
	for _, e := range s.o.Peers.Entries() {
		if e.PeerOnline != nil && !*e.PeerOnline {
			continue
		}
		if normName(e.Title) != nt {
			continue
		}
		if na != "" && normName(e.Artist) != na {
			continue
		}
		if want > 0 && e.Duration > 0 {
			diff := want - e.Duration
			if diff < 0 {
				diff = -diff
			}
			if diff/want > 0.15 {
				continue
			}
		}
		node, orig, ok := s.o.Peers.Lookup(e.ID)
		if !ok || !node.Online {
			continue
		}
		k := node.Config.URL + "|" + orig
		if seen[k] {
			continue
		}
		seen[k] = true
		name := node.Config.Name
		if node.Name != "" {
			name = node.Name
		}
		out = append(out, peerHit{node: node, id: orig, peerName: name, entry: e})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// findPeerCopy 保留单条命中的旧入口（其它调用/测试仍可能用）。
func (s *Server) findPeerCopy(title, artist string, want float64) (peerHit, bool) {
	hits := s.findPeerCopies(title, artist, want, 1)
	if len(hits) == 0 {
		return peerHit{}, false
	}
	return hits[0], true
}

// fetchPeerToFile 直接从对端取文件。这条链路不能过 netguard：对端常常是局域网
// 里的另一台机器（192.168.x.x / 127.0.0.1），而 netguard 的职责是拦「用户给的
// 公网 URL 指向内网」，对端地址来自本机配置，属于可信来源。令牌用请求头带，
// 不写进 URL，避免落进对端 access log。
func (s *Server) fetchPeerToFile(ctx context.Context, hit peerHit, dir, title, artist string) (string, int64, string, error) {
	target := s.o.Peers.URL(hit.node.Config.URL, "", "/media/"+url.PathEscape(hit.id))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", 0, "", err
	}
	if token := strings.TrimSpace(s.o.Cfg.AuthToken); token != "" {
		req.Header.Set(peer.TokenHeader, token)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; mplay/2.0; +https://m.51pwn.com)")
	resp, err := s.peerHTTP.Do(req)
	if err != nil {
		return "", 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, "", fmt.Errorf("对端返回 HTTP %d", resp.StatusCode)
	}
	return writeAudioBody(resp, dir, title, artist, target)
}

// findExistingDownload 在曲库里找同标题+同歌手的条目，且文件必须还在。
// 标题/歌手比较前做统一清洗（大小写、空白、全角空格、常见标点差异都不算区别）。
func (s *Server) findExistingDownload(title, artist string) (media.Entry, bool) {
	if s.o.Lib == nil {
		return media.Entry{}, false
	}
	nt := normName(title)
	na := normName(artist)
	if nt == "" {
		return media.Entry{}, false
	}
	for _, e := range s.o.Lib.List() {
		if normName(e.Title) != nt {
			continue
		}
		if na != "" && normName(e.Artist) != na {
			continue
		}
		if st, err := os.Stat(e.Path); err == nil && !st.IsDir() {
			return e, true
		}
	}
	return media.Entry{}, false
}

func normName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer("　", " ", "’", "'", "‘", "'", "“", "\"", "”", "\"", "（", "(", "）", ")", "－", "-", "—", "-").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

// downloadDir 决定落盘目录：优先 downloadDir，其次第一个媒体目录下的 mplay-downloads。
func (s *Server) downloadDir() string {
	if d := strings.TrimSpace(s.o.Cfg.DownloadDir); d != "" {
		return d
	}
	for _, root := range s.o.Cfg.MediaDirs {
		if strings.TrimSpace(root) == "" {
			continue
		}
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			return filepath.Join(root, "mplay-downloads")
		}
	}
	return ""
}

// fetchToFile 下载到临时文件，校验像音频后改名成可读文件名。
func (s *Server) fetchToFile(ctx context.Context, srcURL, dir, title, artist string) (string, int64, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srcURL, nil)
	if err != nil {
		return "", 0, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; mplay/2.0; +https://m.51pwn.com)")
	req.Header.Set("Accept", "audio/*,*/*;q=0.8")
	if ref := refererForURL(srcURL); ref != "" {
		req.Header.Set("Referer", ref)
	}

	resp, err := downloadClient.Do(req)
	if err != nil {
		return "", 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadBytes {
		return "", 0, "", fmt.Errorf("文件太大（%s），已超过 %dMB 上限", resp.Header.Get("Content-Length"), maxDownloadBytes>>20)
	}

	return writeAudioBody(resp, dir, title, artist, srcURL)
}

// writeAudioBody 把一次成功的 HTTP 响应写成临时文件、嗅探像不像音频、再改名成可读文件名。
// 公网直链和对端 P2P 共用它，两边的上限、格式判定、权限处理才不会各写一套。
func writeAudioBody(resp *http.Response, dir, title, artist, srcURL string) (string, int64, string, error) {
	if resp.ContentLength > maxDownloadBytes {
		return "", 0, "", fmt.Errorf("文件太大（%d 字节），已超过 %dMB 上限", resp.ContentLength, maxDownloadBytes>>20)
	}
	ext := pickAudioExt(resp.Header.Get("Content-Type"), srcURL)
	tmp, err := os.CreateTemp(dir, ".mplay-dl-*"+ext)
	if err != nil {
		return "", 0, "", err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxDownloadBytes+1))
	if err != nil {
		return "", 0, "", err
	}
	if n > maxDownloadBytes {
		return "", 0, "", fmt.Errorf("文件超过 %dMB 上限", maxDownloadBytes>>20)
	}
	if n < 8<<10 {
		return "", 0, "", fmt.Errorf("文件太小（%d 字节），多半不是音频", n)
	}
	if err := tmp.Close(); err != nil {
		return "", 0, "", err
	}

	// 头部嗅探：Content-Type 可能撒谎，真正的判据是字节。
	head := make([]byte, 4096)
	f, err := os.Open(tmpName)
	if err != nil {
		return "", 0, "", err
	}
	hn, _ := f.Read(head)
	f.Close()
	ctype := resp.Header.Get("Content-Type")
	if !media.SniffAudio(head[:hn]) && !strings.HasPrefix(ctype, "audio/") && !strings.HasPrefix(ctype, "video/") {
		return "", 0, "", fmt.Errorf("下载到的不是音频（Content-Type: %s）", ctype)
	}

	finalName := suggestName(title, artist, ext)
	path, err := placeFile(tmpName, dir, finalName)
	if err != nil {
		return "", 0, "", err
	}
	// CreateTemp 默认 0600：下载的歌要能被同机其它用户/实例读到，给 0644。
	_ = os.Chmod(path, 0o644)
	ok = true
	return path, n, ext, nil
}

func (s *Server) fetchCover(ctx context.Context, raw string) []byte {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if err := netguard.CheckURL(ctx, raw); err != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil
	}
	resp, err := downloadClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes))
	if err != nil || len(b) < 1024 {
		return nil
	}
	if sniffImageMIME(b) == "" {
		return nil
	}
	return b
}

func sniffImageMIME(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8:
		return "image/jpeg"
	case len(b) >= 8 && string(b[0:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// pickAudioExt 从 Content-Type 推扩展名，推不出来再看 URL 尾巴。
func pickAudioExt(ctype, rawURL string) string {
	if mt, _, err := mime.ParseMediaType(ctype); err == nil {
		switch mt {
		case "audio/mpeg", "audio/mp3", "audio/x-mpeg":
			return ".mp3"
		case "audio/mp4", "audio/x-m4a", "audio/aac":
			return ".m4a"
		case "audio/flac", "audio/x-flac":
			return ".flac"
		case "audio/ogg", "audio/opus":
			return ".ogg"
		case "audio/wav", "audio/x-wav":
			return ".wav"
		}
	}
	if u, err := url.Parse(rawURL); err == nil {
		switch strings.ToLower(filepath.Ext(u.Path)) {
		case ".mp3", ".m4a", ".aac", ".flac", ".ogg", ".wav", ".opus":
			return strings.ToLower(filepath.Ext(u.Path))
		}
	}
	return ".mp3"
}

func suggestName(title, artist, ext string) string {
	title = sanitizeName(title)
	artist = sanitizeName(artist)
	switch {
	case title != "" && artist != "":
		// 用户指定：歌名(歌手).mp3；不带空格，避免文件名排序被歌手前缀打乱。
		return title + "(" + artist + ")" + ext
	case title != "":
		return title + ext
	case artist != "":
		return artist + ext
	default:
		var b [4]byte
		_, _ = rand.Read(b[:])
		return "download-" + hex.EncodeToString(b[:]) + ext
	}
}

// sanitizeName 去掉路径分隔符与 Windows 非法字符，防止写到目录外。
func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '\x00', '\n', '\r':
			return -1
		}
		return r
	}, s)
	s = strings.Trim(strings.TrimSpace(s), ".")
	if len([]rune(s)) > 120 {
		s = string([]rune(s)[:120])
	}
	return s
}

// placeFile 把临时文件放到最终名字，绝不覆盖已有文件。
// 用 link 而不是 rename：rename 在同名目标上会直接顶掉原文件（并发下载两首
// 同名歌时就会丢一首），link 在目标已存在时返回 EEXIST，可以安全重试。
func placeFile(tmpName, dir, name string) (string, error) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	ext := filepath.Ext(name)
	var lastErr error
	for i := 1; i <= 99; i++ {
		cand := filepath.Join(dir, name)
		if i > 1 {
			cand = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		}
		err := os.Link(tmpName, cand)
		if err == nil {
			os.Remove(tmpName)
			_ = os.Chmod(cand, 0o644)
			return cand, nil
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		lastErr = err
		// 文件系统不支持硬链接（部分网络盘）：退回 rename，但先抢一个独占的目标名。
		f, oerr := os.OpenFile(cand, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if oerr != nil {
			if errors.Is(oerr, os.ErrExist) {
				continue
			}
			return "", oerr
		}
		f.Close()
		if rerr := os.Rename(tmpName, cand); rerr != nil {
			os.Remove(cand)
			return "", rerr
		}
		_ = os.Chmod(cand, 0o644)
		return cand, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", errors.New("同名文件太多")
}

// uniquePath 避免覆盖同名文件：xxx.mp3 → xxx (2).mp3。
func uniquePath(dir, name string) (string, error) {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	ext := filepath.Ext(name)
	for i := 1; i <= 99; i++ {
		cand := filepath.Join(dir, name)
		if i > 1 {
			cand = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		}
		_, err := os.Stat(cand)
		if errors.Is(err, os.ErrNotExist) {
			return cand, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("同名文件太多")
}
