package server

// 服务端转码（v3.4.1）
//
// 为什么要它：mplay 的播放器是浏览器，能不能播取决于内核解码器——APE、多声道
// FLAC、WMA、部分 ALAC 在 Safari/WebView 里直接报「格式不支持」。桌面版能丢给
// 系统播放器，手机端没有这个退路，只能干看着。
//
// 做法很克制：系统里装了 ffmpeg 就按需转一路，没装就明确告诉用户「装 ffmpeg」，
// 绝不在二进制里塞一套解码器（那会把 8MB 的单文件变成几十 MB）。
//
// 参数：
//   format = mp3 | aac | opus（默认 mp3）
//   br     = 目标码率 kbps（默认 192，范围 32–320）
//   ss     = 起始秒（客户端拖动进度条时从中间开始转，不必从 0 转起）
//
// 输出是流式的：不落盘、不缓存，客户端断开就杀掉 ffmpeg 进程。
// 因此转码流不支持 Range（HTTP 语义上没法 seek 一条实时管道），
// 需要拖动时由客户端带新的 ss 重新请求。

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hktalent/mplay/internal/media"
)

var (
	ffmpegOnce sync.Once
	ffmpegBin  string
	// 同时最多跑几路转码：每路一个进程，不设上限几个人一起听就能把机器拖死。
	transcodeSlots = make(chan struct{}, 4)
	transcodeLive  atomic.Int64
)

func detectFFmpeg() string {
	ffmpegOnce.Do(func() {
		if p, err := exec.LookPath("ffmpeg"); err == nil {
			ffmpegBin = p
			return
		}
		// 桌面版从 Finder/启动台起来时 PATH 往往只有 /usr/bin:/bin，
		// Homebrew 装的 ffmpeg 不在里面，补几个常见位置。
		for _, p := range []string{
			"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg",
			"/opt/local/bin/ffmpeg", "/snap/bin/ffmpeg",
		} {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				ffmpegBin = p
				return
			}
		}
	})
	return ffmpegBin
}

func (s *Server) transcoderAvailable() bool { return detectFFmpeg() != "" }

// transcodeArgs 把「源文件 → 目标格式」翻成 ffmpeg 参数。
func transcodeArgs(src, format string, br int, ss float64) ([]string, string, error) {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if ss > 0 {
		// -ss 放在 -i 前面是「快速定位」（关键帧级），够用且快得多。
		args = append(args, "-ss", strconv.FormatFloat(ss, 'f', 3, 64))
	}
	args = append(args, "-i", src, "-vn", "-map_metadata", "-1")
	switch format {
	case "mp3", "":
		args = append(args, "-c:a", "libmp3lame", "-b:a", strconv.Itoa(br)+"k", "-f", "mp3", "pipe:1")
		return args, "audio/mpeg", nil
	case "aac", "m4a":
		// ADTS 裸流：浏览器/移动端都能直接播，且不需要 moov 头，适合边转边放。
		args = append(args, "-c:a", "aac", "-b:a", strconv.Itoa(br)+"k", "-f", "adts", "pipe:1")
		return args, "audio/aac", nil
	case "opus", "ogg":
		args = append(args, "-c:a", "libopus", "-b:a", strconv.Itoa(br)+"k", "-f", "ogg", "pipe:1")
		return args, "audio/ogg", nil
	}
	return nil, "", errors.New("不支持的目标格式: " + format + "（可选 mp3 / aac / opus）")
}

// serveTranscode 起一路 ffmpeg 并把 stdout 直接写给客户端。
func (s *Server) serveTranscode(w http.ResponseWriter, r *http.Request, e media.Entry, format string, br int) {
	bin := detectFFmpeg()
	if bin == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"error": "本机没有 ffmpeg，无法转码",
			"hint":  "装一个即可：macOS `brew install ffmpeg`，Debian/Ubuntu `apt install ffmpeg`，Android 端可改用 v3.4.0 的「下载到本地」",
		})
		return
	}
	if br < 32 {
		br = 32
	}
	if br > 320 {
		br = 320
	}
	ss := 0.0
	if v := r.URL.Query().Get("ss"); v != "" {
		ss, _ = strconv.ParseFloat(v, 64)
	}
	args, ctype, err := transcodeArgs(e.Path, format, br, ss)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	select {
	case transcodeSlots <- struct{}{}:
		defer func() { <-transcodeSlots }()
	case <-time.After(3 * time.Second):
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "转码并发已满（最多 4 路），稍后再试或改用原文件播放",
		})
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "启动 ffmpeg 失败: " + err.Error(),
		})
		return
	}
	transcodeLive.Add(1)
	defer transcodeLive.Add(-1)
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-MPlay-Transcode", format+"/"+strconv.Itoa(br))
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusOK)
	// 客户端一断开，r.Context() 被取消，CommandContext 会杀掉 ffmpeg；
	// 这里只需要把 stdout 抄完。
	_, _ = io.Copy(w, stdout)
}

// handleTranscode 是本机网页/App 用的入口：
//
//	GET /api/transcode/{id}?format=mp3&br=192&ss=0
func (s *Server) handleTranscode(w http.ResponseWriter, r *http.Request) {
	e, ok := s.o.Lib.Get(r.PathValue("id"))
	if !ok || !s.visibleFor(s.userID(r), e) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "曲目不存在"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	br := atoiSafe(r.URL.Query().Get("br"), 0, 1000)
	if br <= 0 {
		br = 192
	}
	if format == "" {
		format = "mp3"
	}
	s.serveTranscode(w, r, e, format, br)
}

// handleTranscodeStatus 让前端知道「这台机器能不能转码」，好在界面上决定要不要
// 给「转码播放」这个按钮。
func (s *Server) handleTranscodeStatus(w http.ResponseWriter, r *http.Request) {
	bin := detectFFmpeg()
	writeJSON(w, http.StatusOK, map[string]any{
		"available": bin != "",
		"path":      bin,
		"formats":   []string{"mp3", "aac", "opus"},
		"live":      transcodeLive.Load(),
		"maxLive":   4,
	})
}

// openMedia 打开媒体文件（转码与兼容层共用）。
func openMedia(e media.Entry) (*os.File, error) { return os.Open(e.Path) }
