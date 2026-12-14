// photos.go 是「照片幻灯片」频谱插件的服务端部分。
//
// 浏览器拿不到本地目录，所以由服务端按用户配置的目录列图片并回读文件：
//   - GET  /api/photos/config  读当前目录
//   - POST /api/photos/config  设置目录（写接口，走 auth：本机直连或带令牌）
//   - GET  /api/photos/list    列出目录下的图片（递归 3 层，最多 1500 张）
//   - GET  /api/photos/file?p= 相对路径回读图片
//
// 安全边界：
//   - 目录只有一个，由用户显式设置并存到缓存目录 photos.json；
//   - 回读时把相对路径 Clean 后拼到根目录，再用 filepath.Rel 校验没有 .. 逃逸；
//   - 只回读白名单扩展名、且必须是普通文件，单文件超 64MB 拒绝；
//   - 不跟随目录里的符号链接（避免被链到 /etc 之类）；
//   - 四个接口一律只认「本机 / 同一局域网直连」：经 m.51pwn.com 这类公网反代
//     （带 CF-Connecting-IP / X-Forwarded-For 等代理头）过来的请求直接 403，
//     公网访客既看不到目录名，也拿不到任何一张图。
package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hktalent/mplay/internal/config"
	"github.com/hktalent/mplay/internal/netguard"
)

var photoExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true,
	".gif": true, ".bmp": true, ".avif": true,
}

const (
	photoMaxDepth  = 3
	photoMaxFiles  = 1500
	photoMaxBytes  = 64 << 20
	photoDirMaxLen = 4096
)

type photoConfig struct {
	Dir string `json:"dir"`
}

func photoConfigPath() string { return filepath.Join(config.CacheDir(), "photos.json") }

func loadPhotoConfig() photoConfig {
	var c photoConfig
	b, err := os.ReadFile(photoConfigPath())
	if err != nil {
		return c
	}
	_ = json.Unmarshal(b, &c)
	return c
}

func savePhotoConfig(c photoConfig) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	p := photoConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// handlePhotosConfig：GET 读、POST 设。
func (s *Server) handlePhotosConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireLAN(w, r, "照片目录") {
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Dir string `json:"dir"`
		}
		if err := decodeBody(r, &body); err != nil {
			errJSON(w, http.StatusBadRequest, err, "")
			return
		}
		dir := strings.TrimSpace(body.Dir)
		if dir == "" {
			_ = savePhotoConfig(photoConfig{})
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": ""})
			return
		}
		if len(dir) > photoDirMaxLen {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "路径太长"})
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "路径无效"})
			return
		}
		st, err := os.Stat(abs)
		if err != nil || !st.IsDir() {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "目录不存在或不是文件夹"})
			return
		}
		if err := savePhotoConfig(photoConfig{Dir: abs}); err != nil {
			errJSON(w, http.StatusInternalServerError, err, "")
			return
		}
		n := countPhotos(abs)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": abs, "count": n})
		return
	}
	c := loadPhotoConfig()
	writeJSON(w, http.StatusOK, map[string]any{"dir": c.Dir})
}

func countPhotos(root string) int {
	n := 0
	_ = walkPhotos(root, func(string) bool {
		n++
		return n < photoMaxFiles
	})
	return n
}

// walkPhotos 深度优先遍历，fn 返回 false 时提前结束。
func walkPhotos(root string, fn func(string) bool) error {
	var walk func(dir string, depth int) bool
	walk = func(dir string, depth int) bool {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return true
		}
		sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
		for _, e := range ents {
			name := e.Name()
			if strings.HasPrefix(name, ".") || name == "@eaDir" || name == "node_modules" || name == "__MACOSX" {
				continue
			}
			p := filepath.Join(dir, name)
			if e.IsDir() {
				if depth < photoMaxDepth && !walk(p, depth+1) {
					return false
				}
				continue
			}
			if !e.Type().IsRegular() {
				continue
			}
			if !photoExts[strings.ToLower(filepath.Ext(name))] {
				continue
			}
			if !fn(p) {
				return false
			}
		}
		return true
	}
	walk(root, 1)
	return nil
}

// handlePhotosList 列出图片，按修改时间倒序（新照片优先）。
func (s *Server) handlePhotosList(w http.ResponseWriter, r *http.Request) {
	if !s.requireLAN(w, r, "照片目录") {
		return
	}
	c := loadPhotoConfig()
	if c.Dir == "" {
		writeJSON(w, http.StatusOK, map[string]any{"dir": "", "items": []any{}, "count": 0, "configured": false})
		return
	}
	type item struct {
		Name string  `json:"name"`
		Rel  string  `json:"rel"`
		URL  string  `json:"url"`
		Size int64   `json:"size"`
		Mod  float64 `json:"mtime"`
	}
	items := make([]item, 0, 256)
	_ = walkPhotos(c.Dir, func(p string) bool {
		st, err := os.Stat(p)
		if err != nil || st.Size() == 0 || st.Size() > photoMaxBytes {
			return true
		}
		rel, err := filepath.Rel(c.Dir, p)
		if err != nil || strings.HasPrefix(rel, "..") {
			return true
		}
		rel = filepath.ToSlash(rel)
		items = append(items, item{
			Name: filepath.Base(p),
			Rel:  rel,
			URL:  "/api/photos/file?p=" + escapeQuery(rel),
			Size: st.Size(),
			Mod:  float64(st.ModTime().Unix()),
		})
		return len(items) < photoMaxFiles
	})
	sort.Slice(items, func(i, j int) bool {
		if items[i].Mod != items[j].Mod {
			return items[i].Mod > items[j].Mod
		}
		return items[i].Rel < items[j].Rel
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"dir": c.Dir, "items": items, "count": len(items), "configured": true,
	})
}

// handlePhotosFile 回读一张图片。
func (s *Server) handlePhotosFile(w http.ResponseWriter, r *http.Request) {
	if !s.requireLAN(w, r, "照片") {
		return
	}
	c := loadPhotoConfig()
	if c.Dir == "" {
		http.NotFound(w, r)
		return
	}
	rel := r.URL.Query().Get("p")
	if rel == "" || strings.ContainsRune(rel, 0) {
		http.NotFound(w, r)
		return
	}
	clean := filepath.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))
	full := filepath.Join(c.Dir, filepath.FromSlash(clean))
	relCheck, err := filepath.Rel(c.Dir, full)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}
	if !photoExts[strings.ToLower(filepath.Ext(full))] {
		http.NotFound(w, r)
		return
	}
	st, err := os.Lstat(full)
	if err != nil || !st.Mode().IsRegular() || st.Size() > photoMaxBytes {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Disposition", "inline")
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), f)
}

// escapeQuery 用「路径安全的百分号编码」给相对路径转义，只保留 / . - _ ~ 与字母数字。
func escapeQuery(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9',
			ch == '-', ch == '_', ch == '.', ch == '~', ch == '/':
			b.WriteByte(ch)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[ch>>4])
			b.WriteByte(hex[ch&0x0f])
		}
	}
	return b.String()
}

// requireLAN 是本地私人文件的统一门禁：只放行本机或同一局域网的直连，
// 任何经过反向代理的请求（公网 m.51pwn.com、Cloudflare 隧道、nginx 转发）一律 403。
//
// 判据用 netguard.IsLANRequest：代理头 + 对端 IP 双重确认，
// 单看 RemoteAddr 在反代后面永远是 127.0.0.1，等于没判。
func (s *Server) requireLAN(w http.ResponseWriter, r *http.Request, what string) bool {
	if netguard.IsLANRequest(r) {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error":            what + "只在本机或同一局域网内可见",
		"localNetworkOnly": true,
	})
	return false
}
