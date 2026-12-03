// library_tools.go 是 v3.4.0 的「库管理」：批量改标签、批量重命名、
// 重复曲目检测、把重复文件移到回收站。
//
// 原则：
//   - 所有写操作都能 dryRun，先给用户一张预演清单再落盘；
//   - 只允许操作「当前账号可见」的文件（多用户模式下别人私有目录里的文件
//     不能被改名，哪怕你知道 ID）；
//   - 删除一律是「移到 <缓存>/trash/<时间戳>/」，不做物理删除，误操作可恢复。
package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hktalent/mplay/internal/media"
)

// visibleFor 判断一条曲目对当前账号是否可见：
//   - 对端共享的条目所有人可见；
//   - 配置里的 mediaDirs 是「共享曲库」，所有人可见；
//   - 账号私有目录只有本人可见。
func (s *Server) visibleFor(uid string, e media.Entry) bool {
	if e.Peer != "" {
		return true
	}
	if !s.multiUser() {
		return true
	}
	p := strings.TrimSpace(e.Path)
	if p == "" {
		return true // 没有路径的条目（在线歌）不参与目录可见性判断
	}
	for _, root := range s.mediaDirs() {
		if underDir(root, p) {
			return true
		}
	}
	if uid != "" && s.users != nil {
		for _, root := range s.users.Roots(uid) {
			if underDir(root, p) {
				return true
			}
		}
	}
	return false
}

// underDir 判断 path 是否在 dir 之内（按路径分隔符比较，避免 /a/b 命中 /a/bc）。
func underDir(dir, path string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	d, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	p, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	if strings.EqualFold(d, p) {
		return true
	}
	sep := string(os.PathSeparator)
	dd := strings.TrimSuffix(d, sep) + sep
	return strings.HasPrefix(strings.ToLower(p), strings.ToLower(dd))
}

// ── 批量标签 ────────────────────────────────────────

type tagPatchReq struct {
	// 用指针区分「没传」和「传了空串（清空）」
	Title       *string `json:"title"`
	Artist      *string `json:"artist"`
	Album       *string `json:"album"`
	AlbumArtist *string `json:"albumArtist"`
	Year        *string `json:"year"`
	Genre       *string `json:"genre"`
	Comment     *string `json:"comment"`
}

type batchTagsReq struct {
	IDs       []string    `json:"ids"`
	Patch     tagPatchReq `json:"patch"`
	OnlyEmpty bool        `json:"onlyEmpty"` // 只补空字段，不覆盖已有值
	DryRun    bool        `json:"dryRun"`
}

type batchItemResult struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Path    string `json:"path,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	OK      bool   `json:"ok"`
	Skipped string `json:"skipped,omitempty"`
	Error   string `json:"error,omitempty"`
}

var tokenRe = regexp.MustCompile(`\{([a-zA-Z]+)\}`)

// expand 把 {title}/{artist}/{album}/{albumArtist}/{year}/{ext}/{dir} 换成条目里的值。
func expand(pattern string, e media.Entry, extra map[string]string) string {
	out := tokenRe.ReplaceAllStringFunc(pattern, func(m string) string {
		key := strings.ToLower(m[1 : len(m)-1])
		switch key {
		case "title", "name":
			if v := firstNonEmpty(extra["title"], e.Title, e.Name); v != "" {
				return v
			}
			return "未知标题"
		case "artist":
			if v := firstNonEmpty(extra["artist"], e.Artist); v != "" {
				return v
			}
			return "未知歌手"
		case "album":
			if v := firstNonEmpty(extra["album"], e.Album); v != "" {
				return v
			}
			return "未分类"
		case "albumartist":
			if v := firstNonEmpty(extra["albumArtist"], e.AlbumArtist); v != "" {
				return v
			}
			return "未知歌手"
		case "year":
			if v := firstNonEmpty(extra["year"], e.Year); v != "" {
				return v
			}
			return "未知年份"
		case "ext":
			return strings.TrimPrefix(strings.ToLower(e.Ext), ".")
		case "dir":
			return filepath.Base(e.Dir)
		}
		return m
	})
	return out
}

func firstNonEmpty(list ...string) string {
	for _, v := range list {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// handleBatchTags 批量改标签。支持模板变量：例如 album 传 "{artist} 精选"
// 就会给每首歌算出「各自歌手 精选」。
func (s *Server) handleBatchTags(w http.ResponseWriter, r *http.Request) {
	uid := s.userID(r)
	if s.needsLogin(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "批量改标签需要登录", "loginRequired": true})
		return
	}
	var req batchTagsReq
	if err := decodeBodyLimit(r, &req, 4<<20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	if s.o.Lib == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "曲库不可用"})
		return
	}
	if len(req.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没有选中曲目"})
		return
	}
	if len(req.IDs) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "一次最多 500 首"})
		return
	}
	if req.Patch.Title == nil && req.Patch.Artist == nil && req.Patch.Album == nil &&
		req.Patch.AlbumArtist == nil && req.Patch.Year == nil && req.Patch.Genre == nil &&
		req.Patch.Comment == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没有指定要改的字段"})
		return
	}

	results := make([]batchItemResult, 0, len(req.IDs))
	changed, failed, skipped := 0, 0, 0
	for _, id := range req.IDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		e, ok := s.o.Lib.Get(id)
		if !ok {
			results = append(results, batchItemResult{ID: id, Error: "曲库里找不到这首"})
			failed++
			continue
		}
		if !s.visibleFor(uid, e) {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Error: "这首不在你的曲库里"})
			failed++
			continue
		}
		if e.Peer != "" {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Error: "对端曲目不能改标签"})
			failed++
			continue
		}
		if e.Kind != "audio" {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Error: "只支持音频文件"})
			failed++
			continue
		}
		extra := map[string]string{}
		// 模板展开：先用「条目里现有的值」，源字段被本次修改覆盖时再叠加。
		pat := media.TagPatch{
			Title:       ptrExpand(req.Patch.Title, e, extra),
			Artist:      ptrExpand(req.Patch.Artist, e, extra),
			Album:       ptrExpand(req.Patch.Album, e, extra),
			AlbumArtist: ptrExpand(req.Patch.AlbumArtist, e, extra),
			Year:        ptrExpand(req.Patch.Year, e, extra),
			Genre:       ptrExpand(req.Patch.Genre, e, extra),
			Comment:     ptrExpand(req.Patch.Comment, e, extra),
		}
		if req.OnlyEmpty {
			if pat.Title != nil && strings.TrimSpace(e.Title) != "" && !hasToken(req.Patch.Title) {
				pat.Title = nil
			}
			if pat.Artist != nil && strings.TrimSpace(e.Artist) != "" && !hasToken(req.Patch.Artist) {
				pat.Artist = nil
			}
			if pat.Album != nil && strings.TrimSpace(e.Album) != "" && !hasToken(req.Patch.Album) {
				pat.Album = nil
			}
			if pat.AlbumArtist != nil && strings.TrimSpace(e.AlbumArtist) != "" && !hasToken(req.Patch.AlbumArtist) {
				pat.AlbumArtist = nil
			}
			if pat.Year != nil && strings.TrimSpace(e.Year) != "" && !hasToken(req.Patch.Year) {
				pat.Year = nil
			}
		}
		if pat.Empty() {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Path: e.Path, OK: true, Skipped: "字段都已有值，跳过"})
			skipped++
			continue
		}
		row := batchItemResult{ID: id, Title: e.Title, Path: e.Path}
		if req.DryRun {
			row.OK = true
			row.To = describePatch(pat)
			results = append(results, row)
			continue
		}
		if err := media.ApplyTagPatch(e.Path, e.Ext, pat); err != nil {
			if errors.Is(err, media.ErrTagWriteUnsupported) {
				row.Error = "这个格式暂不支持写标签（MP3 / FLAC 可以）"
			} else if errors.Is(err, os.ErrPermission) {
				row.Error = "文件没有写权限"
			} else {
				row.Error = err.Error()
			}
			results = append(results, row)
			failed++
			continue
		}
		nt, na, nal := e.Title, e.Artist, e.Album
		if pat.Title != nil && strings.TrimSpace(*pat.Title) != "" {
			nt = *pat.Title
		}
		if pat.Artist != nil && strings.TrimSpace(*pat.Artist) != "" {
			na = *pat.Artist
		}
		if pat.Album != nil && strings.TrimSpace(*pat.Album) != "" {
			nal = *pat.Album
		}
		s.o.Lib.UpdateMetaFrom(id, nt, na, nal, "tag")
		row.Title, row.To, row.OK = nt, describePatch(pat), true
		results = append(results, row)
		changed++
	}
	body := map[string]any{
		"ok": true, "dryRun": req.DryRun, "items": results,
		"changed": changed, "failed": failed, "skipped": skipped, "count": len(results),
	}
	if req.DryRun {
		body["note"] = "预演完成，还没有写入任何文件"
	} else {
		body["note"] = fmt.Sprintf("已写入 %d 首（失败 %d，跳过 %d）", changed, failed, skipped)
	}
	writeJSON(w, http.StatusOK, body)
}

// ptrExpand 只在值里出现模板变量时才展开，纯文本原样返回。
func ptrExpand(p *string, e media.Entry, extra map[string]string) *string {
	if p == nil {
		return nil
	}
	v := *p
	if !hasToken(p) {
		out := strings.TrimSpace(v)
		return &out
	}
	out := strings.TrimSpace(expand(v, e, extra))
	return &out
}

func hasToken(p *string) bool {
	return p != nil && tokenRe.MatchString(*p)
}

// describePatch 把本次修改写成人话，作为预演结果。
func describePatch(p media.TagPatch) string {
	parts := make([]string, 0, 6)
	add := func(name string, v *string) {
		if v == nil {
			return
		}
		if strings.TrimSpace(*v) == "" {
			parts = append(parts, name+"=清空")
			return
		}
		parts = append(parts, name+"="+*v)
	}
	add("标题", p.Title)
	add("歌手", p.Artist)
	add("专辑", p.Album)
	add("专辑歌手", p.AlbumArtist)
	add("年份", p.Year)
	add("风格", p.Genre)
	add("备注", p.Comment)
	return strings.Join(parts, " · ")
}

// ── 批量重命名 ──────────────────────────────────────

type batchRenameReq struct {
	IDs     []string `json:"ids"`
	Pattern string   `json:"pattern"` // 例如 "{artist}/{album}/{title}"，相对当前目录
	DryRun  *bool    `json:"dryRun"`
}

// 文件名里不能出现的字符（跨平台取并集，宁可多删）。
var nameBad = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]+`)
var spaceRe = regexp.MustCompile(`\s+`)

func sanitizeFileName(s string) string {
	s = nameBad.ReplaceAllString(s, " ")
	s = strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
	s = strings.Trim(s, " .-")
	if n := len([]rune(s)); n > 120 {
		s = string([]rune(s)[:120])
	}
	return s
}

func sanitizeRel(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			continue
		}
		s := sanitizeFileName(part)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return strings.Join(out, string(os.PathSeparator))
}

func (s *Server) handleBatchRename(w http.ResponseWriter, r *http.Request) {
	uid := s.userID(r)
	if s.needsLogin(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "批量重命名需要登录", "loginRequired": true})
		return
	}
	var req batchRenameReq
	if err := decodeBodyLimit(r, &req, 4<<20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	if s.o.Lib == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "曲库不可用"})
		return
	}
	if len(req.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没有选中曲目"})
		return
	}
	if len(req.IDs) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "一次最多 500 首"})
		return
	}
	pattern := strings.TrimSpace(req.Pattern)
	if pattern == "" {
		pattern = "{artist} - {title}"
	}
	dry := req.DryRun == nil || *req.DryRun

	type plan struct {
		id     string
		from   string
		to     string
		entry  media.Entry
		errMsg string
	}
	plans := make([]plan, 0, len(req.IDs))
	targets := map[string]int{} // 目标路径 -> 规划下标，用来发现「多名撞一名」
	for _, id := range req.IDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		e, ok := s.o.Lib.Get(id)
		if !ok {
			plans = append(plans, plan{id: id, errMsg: "曲库里找不到这首"})
			continue
		}
		if !s.visibleFor(uid, e) {
			plans = append(plans, plan{id: id, from: e.Path, entry: e, errMsg: "这首不在你的曲库里"})
			continue
		}
		if e.Peer != "" {
			plans = append(plans, plan{id: id, from: e.Path, entry: e, errMsg: "对端曲目不能改名"})
			continue
		}
		rel := sanitizeRel(expand(pattern, e, nil))
		if rel == "" {
			plans = append(plans, plan{id: id, from: e.Path, entry: e, errMsg: "模板算出来是空文件名"})
			continue
		}
		ext := e.Ext
		if !strings.HasPrefix(ext, ".") && ext != "" {
			ext = "." + ext
		}
		to := filepath.Join(filepath.Dir(e.Path), rel+ext)
		if samePath(e.Path, to) {
			plans = append(plans, plan{id: id, from: e.Path, to: to, entry: e, errMsg: "名字没变，跳过"})
			continue
		}
		if st, err := os.Stat(to); err == nil && !st.IsDir() {
			plans = append(plans, plan{id: id, from: e.Path, to: to, entry: e, errMsg: "目标文件已存在，冲突"})
			continue
		}
		key := strings.ToLower(to)
		if i, dup := targets[key]; dup {
			plans[i].errMsg = "多首算到了同一个文件名，冲突"
			plans = append(plans, plan{id: id, from: e.Path, to: to, entry: e, errMsg: "多首算到了同一个文件名，冲突"})
			continue
		}
		targets[key] = len(plans)
		plans = append(plans, plan{id: id, from: e.Path, to: to, entry: e})
	}

	results := make([]batchItemResult, 0, len(plans))
	renamed, failed := 0, 0
	for _, p := range plans {
		row := batchItemResult{ID: p.id, Title: p.entry.Title, From: p.from, To: p.to}
		if p.errMsg != "" {
			row.OK = false
			row.Error = p.errMsg
			results = append(results, row)
			failed++
			continue
		}
		if dry {
			row.OK = true
			results = append(results, row)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p.to), 0o755); err != nil {
			row.Error = "创建目录失败: " + err.Error()
			results = append(results, row)
			failed++
			continue
		}
		if err := os.Rename(p.from, p.to); err != nil {
			row.Error = "改名失败: " + err.Error()
			results = append(results, row)
			failed++
			continue
		}
		// 同名歌词/字幕侧车跟着走，否则改完名歌词就丢了。
		for _, sc := range p.entry.Sidecars {
			if sc.Path == "" {
				continue
			}
			tgt := filepath.Join(filepath.Dir(p.to), strings.TrimSuffix(filepath.Base(p.to), filepath.Ext(p.to))+filepath.Ext(sc.Path))
			if samePath(sc.Path, tgt) {
				continue
			}
			_ = os.Rename(sc.Path, tgt)
		}
		row.OK = true
		results = append(results, row)
		renamed++
	}
	if !dry && renamed > 0 {
		s.o.Lib.RequestScan()
	}
	note := "预演完成，文件没有变动"
	if !dry {
		note = fmt.Sprintf("已重命名 %d 首（失败 %d）", renamed, failed)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "dryRun": dry, "items": results, "renamed": renamed,
		"failed": failed, "note": note,
	})
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}

// ── 重复检测 ────────────────────────────────────────

type dupItem struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Path     string  `json:"path"`
	Size     int64   `json:"size"`
	Duration float64 `json:"duration"`
	HasCover bool    `json:"hasCover"`
	Lyric    bool    `json:"hasLyric"`
	ModTime  int64   `json:"mtime"`
}

type dupGroup struct {
	Key      string    `json:"key"`
	Size     int64     `json:"size"`
	Duration float64   `json:"duration"`
	Items    []dupItem `json:"items"`
	// Keep 是建议保留的那一条（有封面/有歌词/更大的优先）。
	Keep string `json:"keep"`
}

// normTitle 把标点、空格、大小写、常见后缀差异抹平，用于判断「同一首歌」。
var normDrop = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func normTitle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = normDrop.ReplaceAllString(s, "")
	// 「歌名 (Live)」「歌名 live版」这类统一去掉尾巴
	for _, suf := range []string{"live", "现场版", "remastered", "重制版", "hq"} {
		s = strings.TrimSuffix(s, suf)
	}
	return s
}

// handleDuplicates 找重复曲目：大小完全一样，且（时长接近 + 标题相同）或标题高度相似。
func (s *Server) handleDuplicates(w http.ResponseWriter, r *http.Request) {
	uid := s.userID(r)
	items := s.o.Lib.List()
	bySize := make(map[int64][]media.Entry, 512)
	for _, e := range items {
		if e.Kind != "audio" || e.Size <= 0 || e.Peer != "" {
			continue
		}
		if !s.visibleFor(uid, e) {
			continue
		}
		bySize[e.Size] = append(bySize[e.Size], e)
	}
	groups := make([]dupGroup, 0, 64)
	for size, list := range bySize {
		if len(list) < 2 {
			continue
		}
		// 同一大小里再按标题聚类；同名同大小基本可以确定是同一首歌。
		buckets := map[string][]media.Entry{}
		for _, e := range list {
			k := normTitle(e.Title)
			if k == "" {
				k = normTitle(e.Name)
			}
			buckets[k] = append(buckets[k], e)
		}
		for k, bucket := range buckets {
			if len(bucket) < 2 {
				continue
			}
			g := dupGroup{Key: k, Size: size}
			for _, e := range bucket {
				g.Items = append(g.Items, dupItem{
					ID: e.ID, Title: e.Title, Artist: e.Artist, Album: e.Album,
					Path: e.Path, Size: e.Size, Duration: e.Duration,
					HasCover: e.HasCover, Lyric: e.LyricSource != "", ModTime: e.ModTime,
				})
				if e.Duration > g.Duration {
					g.Duration = e.Duration
				}
			}
			// 建议保留：有封面 + 有歌词优先，其次修改时间更新的（通常是后来整理过的）
			best := 0
			for i := range g.Items {
				if betterDup(g.Items[i], g.Items[best]) {
					best = i
				}
			}
			g.Keep = g.Items[best].ID
			groups = append(groups, g)
		}
	}
	// 按「可省下的空间」排序：每组 (n-1) 份 × 大小
	sort.SliceStable(groups, func(i, j int) bool {
		ga := groups[i].Size * int64(len(groups[i].Items)-1)
		gb := groups[j].Size * int64(len(groups[j].Items)-1)
		if ga != gb {
			return ga > gb
		}
		return groups[i].Key < groups[j].Key
	})
	var waste int64
	for _, g := range groups {
		waste += g.Size * int64(len(g.Items)-1)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": groups, "groups": len(groups), "reclaim": waste,
		"note": fmt.Sprintf("发现 %d 组重复，清理后最多省 %s", len(groups), humanBytes(waste)),
	})
}

func betterDup(a, b dupItem) bool {
	score := func(x dupItem) int {
		n := 0
		if x.HasCover {
			n += 4
		}
		if x.Lyric {
			n += 3
		}
		if x.Size > 0 {
			n++ // 同组大小一样，这一分只为稳定
		}
		return n
	}
	if score(a) != score(b) {
		return score(a) > score(b)
	}
	return a.ModTime > b.ModTime
}

func humanBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// ── 回收站 ──────────────────────────────────────────

type trashReq struct {
	IDs []string `json:"ids"`
}

// handleTrash 把选中的文件移到 <缓存>/trash/<时间戳>/，不做物理删除。
func (s *Server) handleTrash(w http.ResponseWriter, r *http.Request) {
	uid := s.userID(r)
	if s.needsLogin(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "需要登录", "loginRequired": true})
		return
	}
	var req trashReq
	if err := decodeBodyLimit(r, &req, 1<<20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	if len(req.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "没有选中曲目"})
		return
	}
	if len(req.IDs) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "一次最多 500 首"})
		return
	}
	stamp := time.Now().Format("20060102-150405")
	dest := filepath.Join(s.o.Lib.CacheDir(), "trash", stamp)
	results := make([]batchItemResult, 0, len(req.IDs))
	moved := 0
	for _, id := range req.IDs {
		e, ok := s.o.Lib.Get(strings.TrimSpace(id))
		if !ok {
			results = append(results, batchItemResult{ID: id, Error: "曲库里找不到这首"})
			continue
		}
		if !s.visibleFor(uid, e) || e.Peer != "" {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Error: "这首不能移动"})
			continue
		}
		if !underAnyMediaRoot(s.mediaDirs(), e.Path) && (uid == "" || !underAnyUserRoot(s.users.Roots(uid), e.Path)) {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Error: "文件不在曲库目录里，拒绝移动"})
			continue
		}
		target := filepath.Join(dest, filepath.Base(e.Path))
		if _, err := os.Stat(target); err == nil {
			target = filepath.Join(dest, fmt.Sprintf("%d-%s", len(results), filepath.Base(e.Path)))
		}
		if err := os.MkdirAll(dest, 0o755); err != nil {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Error: "创建回收站目录失败"})
			continue
		}
		if err := os.Rename(e.Path, target); err != nil {
			results = append(results, batchItemResult{ID: id, Title: e.Title, Error: "移动失败: " + err.Error()})
			continue
		}
		// 侧车（同名 .lrc 等）一起进回收站，不然曲库会留下一堆孤儿歌词
		for _, sc := range e.Sidecars {
			if sc.Path == "" {
				continue
			}
			_ = os.Rename(sc.Path, filepath.Join(dest, filepath.Base(sc.Path)))
		}
		results = append(results, batchItemResult{ID: id, Title: e.Title, From: e.Path, To: target, OK: true})
		moved++
	}
	if moved > 0 {
		s.o.Lib.RequestScan()
	}
	log.Printf("[mplay] 回收站：%d 个文件移到 %s", moved, dest)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "items": results, "moved": moved, "trash": dest,
		"note": fmt.Sprintf("已把 %d 个文件移到回收站：%s", moved, dest),
	})
}

func underAnyMediaRoot(roots []string, p string) bool {
	for _, r := range roots {
		if underDir(r, p) {
			return true
		}
	}
	return false
}

func underAnyUserRoot(roots []string, p string) bool { return underAnyMediaRoot(roots, p) }

// handleMeRoots 返回当前账号的私有目录（多用户）；单人模式给出共享目录。
func (s *Server) handleMeRoots(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	roots := []string{}
	private := []string{}
	if u.ID != "" && s.users != nil {
		roots = s.users.Roots(u.ID)
		private = roots
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "roots": roots, "private": private,
		"shared":    s.mediaDirs(),
		"multiUser": s.multiUser(),
		"note":      map[bool]string{true: "共享目录 + 我的私有目录", false: "当前是单人模式，全部目录都是共享的"}[s.multiUser()],
	})
}
