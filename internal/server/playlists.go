package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/playlists"
)

// ---------- 播放列表 ----------

// ensureImportedTrack 把「导入列表里、但不在扫描目录下」的本地文件补进曲库。
// v2.2.8：这些歌也要能本地播放、并且随 P2P 快照共享出去，而不是只显示
// 「不在曲库」；AddFile 会把路径固定下来，下一次全量扫描不会再删掉。
func (s *Server) ensureImportedTrack(t *playlists.Track) bool {
	if t == nil || strings.TrimSpace(t.Path) == "" || s.o.Lib == nil {
		return false
	}
	abs, err := filepath.Abs(t.Path)
	if err != nil {
		return false
	}
	abs = filepath.Clean(abs)
	if _, ok := s.o.Lib.FindByPath(abs); ok {
		return false
	}
	if media.KindForExt(filepath.Ext(abs)) == "" {
		return false
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return false
	}
	// 曲库里已经有一份同名、同歌手、同字节数的文件：不再加第二行。
	// 列表仍按歌名+歌手对回那条，播放和共享都不受影响。
	kind := media.KindForExt(filepath.Ext(abs))
	ext := strings.ToLower(filepath.Ext(abs))
	tags := media.ReadTags(abs, ext)
	title := strings.TrimSpace(tags.Title)
	artist := strings.TrimSpace(tags.Artist)
	if title == "" {
		ft, fa := media.ParseFilename(abs)
		if title = strings.TrimSpace(ft); artist == "" {
			artist = strings.TrimSpace(fa)
		}
	}
	if title != "" {
		for _, e := range s.o.Lib.List() {
			if e.Peer == "" && e.Size == st.Size() && e.Kind == kind &&
				strings.EqualFold(strings.TrimSpace(e.Title), title) &&
				strings.EqualFold(strings.TrimSpace(e.Artist), artist) {
				// 对回已有的那条，顺便把列表里的标题/歌手/ID 修正成曲库版本，
				// 这样列表详情按 ID 就能直接播放，也不会多出一行。
				t.ID, t.Title, t.Artist, t.Album = e.ID, e.Title, e.Artist, e.Album
				t.Duration = e.Duration
				return true
			}
		}
	}
	if _, err := s.o.Lib.AddFile(abs); err != nil {
		return false
	}
	t.Path = abs
	return false
}

// ensureImportedFiles 扫描所有已存列表，把能落地的本地曲目补进曲库。启动时
// 跑一遍，老版本导入的列表也能进入 P2P 快照。
func (s *Server) ensureImportedFiles() {
	if s.play == nil || s.o.Lib == nil {
		return
	}
	for _, p := range s.play.List() {
		changed := false
		for i := range p.Tracks {
			if s.ensureImportedTrack(&p.Tracks[i]) {
				changed = true
			}
		}
		if changed {
			if _, err := s.play.SetTracks(p.ID, p.Tracks); err != nil {
				fmt.Printf("修正导入列表 %s 失败: %v\n", p.ID, err)
			}
		}
	}
}

// playlistView 是给前端的列表概要：条目数 + 能否播放的条数。
func (s *Server) playlistSummary(p playlists.Playlist) map[string]any {
	playable := 0
	for i := range p.Tracks {
		if !s.linkTrack(&p.Tracks[i]).isMissing() {
			playable++
		}
	}
	return map[string]any{
		"id": p.ID, "name": p.Name, "source": p.Source,
		"count": len(p.Tracks), "playable": playable,
		"createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt,
	}
}

// linked 是「这条列表曲目在当前曲库里有没有对应的歌」的结论。
type linked struct {
	entry media.Entry
	ok    bool
}

func (l linked) isMissing() bool { return !l.ok }

// linkTrack 把列表里存的快照对回曲库：先按 id，再按绝对路径，最后按歌名+歌手。
// 对不回来不代表数据丢了——列表里仍保留歌名，界面显示成灰色「不在曲库」。
func (s *Server) linkTrack(t *playlists.Track) linked {
	if s.o.Lib == nil {
		return linked{}
	}
	if t.ID != "" {
		if e, ok := s.o.Lib.Get(t.ID); ok {
			return linked{entry: e, ok: true}
		}
	}
	if t.Path != "" {
		if e, ok := s.o.Lib.FindByPath(t.Path); ok {
			return linked{entry: e, ok: true}
		}
	}
	title := strings.ToLower(strings.TrimSpace(t.Title))
	artist := strings.ToLower(strings.TrimSpace(t.Artist))
	if title == "" {
		return linked{}
	}
	var best media.Entry
	bestScore := 0
	for _, e := range s.o.Lib.List() {
		if e.Peer != "" {
			continue
		}
		et := strings.ToLower(strings.TrimSpace(e.Title))
		ea := strings.ToLower(strings.TrimSpace(e.Artist))
		score := 0
		if et == title {
			score = 3
		} else if strings.Contains(et, title) || strings.Contains(title, et) {
			score = 1
		}
		if score == 0 {
			continue
		}
		if artist != "" {
			if ea == artist {
				score += 3
			} else if strings.Contains(ea, artist) || strings.Contains(artist, ea) {
				score += 1
			}
		}
		if score > bestScore {
			bestScore, best = score, e
		}
	}
	if bestScore >= 3 {
		return linked{entry: best, ok: true}
	}
	return linked{}
}

// playlistDetail 输出一张列表：每条都带上 playable 与曲库里的真实元信息，
// 前端不管有没有 id 都能直接渲染。
func (s *Server) playlistDetail(p playlists.Playlist) map[string]any {
	out := make([]map[string]any, 0, len(p.Tracks))
	for i := range p.Tracks {
		t := p.Tracks[i]
		// 在线歌（酷我/网易云/酷狗/歌曲宝）：列表里只存 id，播放时由服务端
		// 现取直链（签名会过期，存下来就废了）。
		if stream, sourceName, ok := remoteStream(t.ID, ""); ok {
			row := map[string]any{
				"title": t.Title, "artist": t.Artist, "album": t.Album,
				"duration": t.Duration, "id": t.ID, "playable": true, "remote": true,
				"stream": stream, "kind": "audio",
			}
			if sourceName != "" {
				row["sourceName"] = sourceName
			}
			out = append(out, row)
			continue
		}
		l := s.linkTrack(&t)
		row := map[string]any{
			"title": t.Title, "artist": t.Artist, "album": t.Album,
			"duration": t.Duration, "path": t.Path, "playable": l.ok,
		}
		if l.ok {
			row["id"] = l.entry.ID
			row["kind"] = l.entry.Kind
			row["duration"] = l.entry.Duration
			row["title"] = l.entry.Title
			row["artist"] = l.entry.Artist
			row["album"] = l.entry.Album
			row["hasCover"] = l.entry.HasCover
			row["peer"] = l.entry.Peer
			row["peerOnline"] = l.entry.PeerOnline
			if t.ID == "" {
				row["matchedBy"] = "meta"
			}
		} else if t.ID != "" {
			row["staleId"] = t.ID
		}
		out = append(out, row)
	}
	return map[string]any{
		"id": p.ID, "name": p.Name, "source": p.Source,
		"tracks": out, "count": len(out),
		"createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt,
	}
}

func (s *Server) requirePlaylists(w http.ResponseWriter) (*playlists.Store, bool) {
	if s.play == nil {
		errJSON(w, http.StatusInternalServerError, errors.New("播放列表不可用"), "缓存目录不可写")
		return nil, false
	}
	return s.play, true
}

// playOwned 判断这张列表是否属于当前账号（单人模式永远 true）。
func (s *Server) playOwned(r *http.Request, st *playlists.Store, id string) bool {
	if id == "" {
		return true
	}
	if !s.multiUser() {
		return true
	}
	return st.OwnedBy(id, s.userID(r))
}

// guardPlaylist 在按 id 操作的 handler 开头统一拦一道「不是你的列表」。
// 返回 false 表示已经写过 404 响应，调用方直接 return。
func (s *Server) guardPlaylist(w http.ResponseWriter, r *http.Request, st *playlists.Store) bool {
	if s.playOwned(r, st, r.PathValue("id")) {
		return true
	}
	// 不返回 403：403 等于告诉对方「这张列表存在但你没权限」，
	// 家庭共享场景下 404 更省心。
	errJSON(w, http.StatusNotFound, playlists.ErrNotFound, "这张列表不在你的账号下")
	return false
}

func (s *Server) handlePlaylists(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	list := st.ListFor(s.userID(r))
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		out = append(out, s.playlistSummary(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": out, "count": len(out)})
}

func (s *Server) handlePlaylistCreate(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	var body struct {
		Name   string            `json:"name"`
		IDs    []string          `json:"ids"`
		Tracks []playlists.Track `json:"tracks"`
	}
	if err := decodeBodyLimit(r, &body, 64<<20); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	p, err := st.CreateFor(s.userID(r), body.Name)
	if err != nil {
		errJSON(w, http.StatusInternalServerError, err, "")
		return
	}
	tracks := append(s.tracksFromIDs(body.IDs), body.Tracks...)
	if len(tracks) > 0 {
		if _, p, err = st.AddTracks(p.ID, tracks); err != nil {
			errJSON(w, http.StatusInternalServerError, err, "")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlist": s.playlistDetail(p)})
}

// tracksFromIDs 把前端传来的曲库 id 批量换成快照（一次查询，避免 N 次锁）。
func (s *Server) tracksFromIDs(ids []string) []playlists.Track {
	out := make([]playlists.Track, 0, len(ids))
	if s.o.Lib == nil {
		return out
	}
	byID := map[string]media.Entry{}
	for _, e := range s.o.Lib.List() {
		byID[e.ID] = e
	}
	for _, id := range ids {
		// 在线歌（kuwo:<rid>）没有本地条目，先按 rid 建一条快照；
		// 标题/歌手由前端在同一次请求的 tracks 里补全（见 MPList.addTracks）。
		if rid, ok := strings.CutPrefix(id, "kuwo:"); ok {
			out = append(out, playlists.Track{ID: "kuwo:" + rid, Title: "酷我 " + rid})
			continue
		}
		e, ok := byID[id]
		if !ok {
			continue
		}
		out = append(out, playlists.Track{
			ID: e.ID, Title: e.Title, Artist: e.Artist, Album: e.Album,
			Duration: e.Duration, Path: e.Path,
		})
	}
	return out
}

func (s *Server) handlePlaylistGet(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	if !s.guardPlaylist(w, r, st) {
		return
	}
	p, found := st.Get(r.PathValue("id"))
	if !found {
		errJSON(w, http.StatusNotFound, playlists.ErrNotFound, "")
		return
	}
	writeJSON(w, http.StatusOK, s.playlistDetail(p))
}

func (s *Server) handlePlaylistUpdate(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	if !s.guardPlaylist(w, r, st) {
		return
	}
	id := r.PathValue("id")
	var body struct {
		Name   string            `json:"name"`
		IDs    []string          `json:"ids"`
		Tracks []playlists.Track `json:"tracks"`
	}
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	if strings.TrimSpace(body.Name) != "" {
		if _, err := st.Rename(id, body.Name); err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, playlists.ErrNotFound) {
				status = http.StatusNotFound
			}
			errJSON(w, status, err, "")
			return
		}
	}
	if len(body.IDs) > 0 || len(body.Tracks) > 0 {
		tracks := append(s.tracksFromIDs(body.IDs), body.Tracks...)
		if _, err := st.SetTracks(id, tracks); err != nil {
			errJSON(w, http.StatusInternalServerError, err, "")
			return
		}
	}
	p, found := st.Get(id)
	if !found {
		errJSON(w, http.StatusNotFound, playlists.ErrNotFound, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlist": s.playlistDetail(p)})
}

func (s *Server) handlePlaylistDelete(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	if !s.guardPlaylist(w, r, st) {
		return
	}
	if err := st.Delete(r.PathValue("id")); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, playlists.ErrNotFound) {
			status = http.StatusNotFound
		}
		errJSON(w, status, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePlaylistAddTracks(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	var body struct {
		IDs    []string          `json:"ids"`
		Tracks []playlists.Track `json:"tracks"`
	}
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	tracks := append(s.tracksFromIDs(body.IDs), body.Tracks...)
	if len(tracks) == 0 {
		errJSON(w, http.StatusBadRequest, errors.New("没有可添加的曲目"), "ids 或 tracks 至少要有一个")
		return
	}
	if !s.guardPlaylist(w, r, st) {
		return
	}
	added, p, err := st.AddTracks(r.PathValue("id"), tracks)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, playlists.ErrNotFound) {
			status = http.StatusNotFound
		}
		errJSON(w, status, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "added": added, "playlist": s.playlistDetail(p)})
}

func (s *Server) handlePlaylistRemoveTrack(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	if !s.guardPlaylist(w, r, st) {
		return
	}
	p, err := st.RemoveTrack(r.PathValue("id"), r.PathValue("track"))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, playlists.ErrNotFound) {
			status = http.StatusNotFound
		}
		errJSON(w, status, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlist": s.playlistDetail(p)})
}

func (s *Server) handlePlaylistMove(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	var body struct {
		Track string `json:"track"`
		Dir   int    `json:"dir"`
	}
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	if !s.guardPlaylist(w, r, st) {
		return
	}
	p, err := st.Move(r.PathValue("id"), body.Track, body.Dir)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, playlists.ErrNotFound) {
			status = http.StatusNotFound
		}
		errJSON(w, status, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "playlist": s.playlistDetail(p)})
}

// handlePlaylistImport 支持三种来源：
//   - kind=music：本机 macOS「音乐」App（AppleScript 只读导出），
//   - kind=xml：用户导出的 Library.xml 文本，
//   - kind=m3u：m3u/m3u8 文本。
//
// 导入按「同名覆盖」处理：同一个「周杰伦」列表导两次不会变成两张。
func (s *Server) handlePlaylistImport(w http.ResponseWriter, r *http.Request) {
	st, ok := s.requirePlaylists(w)
	if !ok {
		return
	}
	var body struct {
		Kind    string `json:"kind"`
		Content string `json:"content"`
		// Name：单张列表的导入（m3u / 单列表 XML）用文件名当列表名，
		// 免得每张 m3u 都叫「导入的 M3U」，用户回头分不清。
		Name string `json:"name"`
	}
	if err := decodeBodyLimit(r, &body, 64<<20); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(body.Kind))
	var imported playlists.Imported
	var err error
	switch kind {
	case "", "music":
		imported, err = s.importFromMusicApp(r.Context())
	case "xml":
		if strings.TrimSpace(body.Content) == "" {
			errJSON(w, http.StatusBadRequest, errors.New("缺少 XML 内容"), "")
			return
		}
		imported, err = playlists.ParseLibraryXML([]byte(body.Content))
	case "m3u":
		if strings.TrimSpace(body.Content) == "" {
			errJSON(w, http.StatusBadRequest, errors.New("缺少 M3U 内容"), "")
			return
		}
		imported = playlists.ParseM3U(body.Content)
	default:
		errJSON(w, http.StatusBadRequest, errors.New("不认识的导入类型"), "kind 只能是 music / xml / m3u")
		return
	}
	if err != nil {
		errJSON(w, http.StatusBadGateway, err, importHint(kind))
		return
	}
	if nm := strings.TrimSpace(body.Name); nm != "" && len(imported.Playlists) == 1 {
		nm = strings.TrimSuffix(strings.TrimSuffix(nm, ".m3u8"), ".m3u")
		nm = strings.TrimSuffix(strings.TrimSuffix(nm, ".XML"), ".xml")
		if nm = strings.TrimSpace(nm); nm != "" {
			imported.Playlists[0].Name = nm
		}
	}
	if len(imported.Playlists) == 0 {
		errJSON(w, http.StatusOK, errors.New("没有导入到任何列表"), importHint(kind))
		return
	}
	names := make([]string, 0, len(imported.Playlists))
	saved := make([]map[string]any, 0, len(imported.Playlists))
	for _, p := range imported.Playlists {
		// 「音乐」自带的 Library / Downloaded 是整库聚合，导进来只会重复，
		// 只保留用户自己的命名列表。
		if kind == "" || kind == "music" {
			if p.Name == "Library" || p.Name == "Downloaded" {
				continue
			}
		}
		// 导入时顺手对齐曲库：能对上的直接带上 id，省掉前端二次匹配。
		for i := range p.Tracks {
			s.ensureImportedTrack(&p.Tracks[i])
			if l := s.linkTrack(&p.Tracks[i]); l.ok {
				p.Tracks[i].ID = l.entry.ID
			}
		}
		src := kind
		if src == "" {
			src = "music"
		}
		out, err := st.UpsertByNameFor(s.userID(r), p.Name, src, p.Tracks)
		if err != nil {
			errJSON(w, http.StatusInternalServerError, err, "")
			return
		}
		names = append(names, out.Name)
		saved = append(saved, s.playlistSummary(out))
	}
	sort.Strings(names)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "playlists": saved, "names": names,
		"skipped": imported.Skipped, "note": imported.Note,
	})
}

func importHint(kind string) string {
	if kind == "" || kind == "music" {
		return "macOS 需要在「系统设置 → 隐私与安全性 → 自动化」里允许 mplay 控制「音乐」；" +
			"不方便授权时，可以在「音乐 → 文件 → 资料库 → 导出资料库…」导出 XML 再导入"
	}
	return "确认文件是「音乐」导出的 Library.xml，或者是标准的 m3u/m3u8"
}

// importFromMusicApp 调 osascript 读「音乐」App。只读，不播放、不改动。
// 超时设 20 秒：库特别大时 AppleScript 会慢，但也不能把 HTTP 请求挂死。
func (s *Server) importFromMusicApp(ctx context.Context) (playlists.Imported, error) {
	if runtime.GOOS != "darwin" {
		return playlists.Imported{}, errors.New("只有 macOS 能直接读取「音乐」App，其他平台请导入 XML 或 M3U")
	}
	if _, err := exec.LookPath("osascript"); err != nil {
		return playlists.Imported{}, errors.New("找不到 osascript")
	}
	// Music 的逐首 AppleScript 取值极慢（上千首要两分钟）。官方 export 命令
	// 直接导出一份 Library.xml，通常一秒内完成，再用同一条 XML 解析路径。
	tmp, err := os.CreateTemp("", "mplay-music-*.xml")
	if err != nil {
		return playlists.Imported{}, errors.New("无法创建临时文件：" + err.Error())
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	script := fmt.Sprintf(`tell application "Music"
export source "Library" to POSIX file %s as XML
end tell`, strconv.Quote(tmpPath))
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "osascript", "-e", script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if cctx.Err() != nil {
			return playlists.Imported{}, errors.New("读取「音乐」App 超时（可能正在弹授权窗口）")
		}
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return playlists.Imported{}, errors.New("读取「音乐」App 失败：" + firstLine(msg))
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return playlists.Imported{}, errors.New("读取「音乐」导出文件失败：" + err.Error())
	}
	imp, err := playlists.ParseLibraryXML(data)
	if err == nil && len(imp.Playlists) > 0 {
		for i := range imp.Playlists {
			imp.Playlists[i].Source = "music"
		}
		return imp, nil
	}
	// 老版本 iTunes 的 XML 字段偶尔不同，退回文本 dump 解析。
	dumpCtx, dumpCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dumpCancel()
	cmd = exec.CommandContext(dumpCtx, "osascript", "-e", playlists.MusicScript)
	raw, dumpErr := cmd.Output()
	if dumpErr == nil {
		if dumpImp := playlists.ParseMusicDump(string(raw)); len(dumpImp.Playlists) > 0 {
			return dumpImp, nil
		}
	}
	if err != nil {
		return playlists.Imported{}, err
	}
	return playlists.Imported{}, errors.New("「音乐」里没有带曲目的普通播放列表")
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
