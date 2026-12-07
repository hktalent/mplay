// vizpreview.go 是「频谱插件缩略图」的服务端部分。
//
// 出厂只有一部分插件带了预览图（web/viz/previews/<id>.jpg 打进二进制），
// 新插件（比如 vizvideo）没有图，设置页里就是一个灰框。这里让前端趁插件
// 正在渲染时截一帧回传，落到缓存目录；静态路由优先读这份运行时图。
//
// 安全边界：
//   - 只接受 <id>.jpg 形式的 id（小写字母数字下划线，1–32 位），写死扩展名；
//   - 只接受 data:image/jpeg;base64 且解码后是真 JPEG、尺寸在 32–4096 之间、体积 < 900KB；
//   - 写入用临时文件 + rename，读接口永远拿到完整文件；
//   - 只写缓存目录，不碰仓库里的出厂图。
package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hktalent/mplay/internal/config"
)

var vizPreviewIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

const (
	vizPreviewMaxBytes = 900 << 10
	vizPreviewMinSide  = 32
	vizPreviewMaxSide  = 4096
)

func vizPreviewDir() string { return filepath.Join(config.CacheDir(), "viz-previews") }

func vizPreviewRuntimePath(id string) string { return filepath.Join(vizPreviewDir(), id+".jpg") }

// serveVizPreviewRuntime 在静态路由前面拦一层：运行时截的图优先于出厂图。
// 命中返回 true（已经写完响应）。
func (s *Server) serveVizPreviewRuntime(w http.ResponseWriter, r *http.Request, name string) bool {
	const prefix = "viz/previews/"
	if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".jpg") {
		return false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".jpg")
	if !vizPreviewIDRe.MatchString(id) {
		return false
	}
	f, err := os.Open(vizPreviewRuntimePath(id))
	if err != nil {
		return false
	}
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		f.Close()
		return false
	}
	// 图会被重新截，别让浏览器长期缓存旧帧；同一秒内的重复请求照样走协商缓存。
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, name, st.ModTime(), f)
	f.Close()
	return true
}

// handleVizPreviewSave 接收前端截的一帧：{"image":"data:image/jpeg;base64,..."}
func (s *Server) handleVizPreviewSave(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if !vizPreviewIDRe.MatchString(id) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad id"})
		return
	}
	var in struct {
		Image string `json:"image"`
	}
	body := http.MaxBytesReader(w, r.Body, 2<<20)
	if err := json.NewDecoder(body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "bad json"})
		return
	}
	data, err := decodeVizPreviewDataURL(in.Image)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := os.MkdirAll(vizPreviewDir(), 0o755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "mkdir failed"})
		return
	}
	final := vizPreviewRuntimePath(id)
	tmp, err := os.CreateTemp(vizPreviewDir(), id+"-*.tmp")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "temp failed"})
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "write failed"})
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "close failed"})
		return
	}
	if err := os.Rename(tmpName, final); err != nil {
		os.Remove(tmpName)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "rename failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"id":   id,
		"size": len(data),
		"url":  "/viz/previews/" + id + ".jpg",
	})
}

// decodeVizPreviewDataURL 校验并还原一张 JPEG。
func decodeVizPreviewDataURL(s string) ([]byte, error) {
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(s, prefix) {
		return nil, errVizPreview("只接受 data:image/jpeg;base64")
	}
	raw, err := base64.StdEncoding.DecodeString(s[len(prefix):])
	if err != nil {
		return nil, errVizPreview("base64 解不开")
	}
	if len(raw) < 1024 {
		return nil, errVizPreview("图太小")
	}
	if len(raw) > vizPreviewMaxBytes {
		return nil, errVizPreview("图太大")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, errVizPreview("不是合法 JPEG")
	}
	if cfg.Width < vizPreviewMinSide || cfg.Height < vizPreviewMinSide ||
		cfg.Width > vizPreviewMaxSide || cfg.Height > vizPreviewMaxSide {
		return nil, errVizPreview("尺寸不合适")
	}
	return raw, nil
}

type errVizPreview string

func (e errVizPreview) Error() string { return string(e) }
