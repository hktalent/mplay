// favorites.go 是 ❤️ 收藏 + 「这首歌在哪些列表里」的 HTTP 层（v2.0.0）。
//
// 收藏只存引用（曲库 ID 或 kuwo:<rid>），响应时再补成「现在能不能放」：
//   - 曲库里的歌：给 /media/<id>（对端条目走同一套 peer 重定向）；
//   - 酷我的歌：给 /api/kuwo/stream/<rid>，播放时现解析签名直链。
package server

import (
	"net/http"
	"strings"

	"github.com/hktalent/mplay/internal/favorites"
	"github.com/hktalent/mplay/internal/music"
)

type favoriteReq struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Duration float64 `json:"duration"`
	Cover    string  `json:"cover"`
	Source   string  `json:"source"`
	Stream   string  `json:"stream"`
	Page     string  `json:"page"`
}

// handleFavorites 返回全部收藏（已补齐播放地址）。
func (s *Server) handleFavorites(w http.ResponseWriter, r *http.Request) {
	if s.fav == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "count": 0})
		return
	}
	uid := s.userID(r)
	if s.needsLogin(r) {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "count": 0, "loginRequired": true})
		return
	}
	items := s.fav.ListFor(uid)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		m := map[string]any{
			"id": it.ID, "title": it.Title, "artist": it.Artist, "album": it.Album,
			"duration": it.Duration, "cover": it.Cover, "source": it.Source,
			"addedAt": it.AddedAt, "kind": "audio", "mode": "remote",
		}
		if src, ok := favoriteSource(it.ID); ok {
			m["source"] = src
		}
		switch {
		case strings.HasPrefix(it.ID, "kuwo:"):
			rid := strings.TrimPrefix(it.ID, "kuwo:")
			m["stream"] = music.KuwoStreamURL(rid)
			m["page"] = music.KuwoPageURL(rid)
			m["mode"] = "remote"
			m["online"] = true
			m["sourceName"] = "酷我音乐"
		default:
			if e, ok := s.o.Lib.Get(it.ID); ok {
				m["mode"] = "library"
				m["stream"] = "/media/" + it.ID
				m["cover"] = "/cover/" + it.ID
				m["inLibrary"] = true
				online := true
				if e.PeerOnline != nil {
					online = *e.PeerOnline
				}
				m["online"] = online
				m["peer"] = e.Peer
				if e.Title != "" {
					m["title"] = e.Title
				}
				if e.Artist != "" {
					m["artist"] = e.Artist
				}
				m["duration"] = e.Duration
				m["kind"] = e.Kind
			} else if it.Path != "" {
				// 曲库重扫后 ID 变了，但文件还在：仍可播放（按路径找回）。
				if e, ok := s.o.Lib.FindByPath(it.Path); ok {
					m["stream"] = "/media/" + e.ID
					m["mode"] = "library"
					m["inLibrary"] = true
					m["id"] = it.ID
				}
			}
		}
		// 曲库/酷我之外还有网易云、酷狗、歌曲宝、iTunes、自定义音源……
		// 以前这些收藏只回 id 不回 stream，刷新或换设备后就「有歌没地址」放不出来。
		if _, has := m["stream"]; !has {
			if stream, sourceName, ok := remoteStream(it.ID, it.Stream); ok {
				m["stream"] = stream
				m["mode"] = "remote"
				if sourceName != "" {
					m["sourceName"] = sourceName
				}
			}
		}
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "count": len(out)})
}

// clip 按「字符」截断，避免把 UTF-8 从中间切断。
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 || len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func favoriteSource(id string) (string, bool) {
	if i := strings.IndexByte(id, ':'); i > 0 {
		return id[:i], true
	}
	return "", false
}

// handleFavoriteAdd 收藏一首。body 里只给 id 时，会尽量从曲库补元信息。
func (s *Server) handleFavoriteAdd(w http.ResponseWriter, r *http.Request) {
	if s.fav == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "收藏存储不可用"})
		return
	}
	var req favoriteReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误: " + err.Error()})
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	// 收藏只是一条引用，不校验的话任何超长字符串都能塞进 favorites.json。
	if len(req.ID) > 256 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 过长"})
		return
	}
	if req.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 id"})
		return
	}
	req.Title = clip(req.Title, 200)
	req.Artist = clip(req.Artist, 200)
	req.Album = clip(req.Album, 200)
	req.Cover = clip(req.Cover, 512)
	req.Stream = clip(req.Stream, 512)
	it := favorites.Item{
		ID: req.ID, Title: req.Title, Artist: req.Artist, Album: req.Album,
		Duration: req.Duration, Cover: req.Cover, Source: req.Source,
		Stream: req.Stream, Page: req.Page,
	}
	if e, ok := s.o.Lib.Get(req.ID); ok {
		if it.Title == "" {
			it.Title = e.Title
		}
		if it.Artist == "" {
			it.Artist = e.Artist
		}
		if it.Album == "" {
			it.Album = e.Album
		}
		if it.Duration == 0 {
			it.Duration = e.Duration
		}
		it.Path = e.Path
		it.Source = "library"
	}
	if it.Title == "" && strings.HasPrefix(it.ID, "kuwo:") {
		it.Title = "酷我 " + strings.TrimPrefix(it.ID, "kuwo:")
	}
	uid := s.userID(r)
	if s.needsLogin(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "收藏需要先登录", "loginRequired": true})
		return
	}
	added, err := s.fav.AddFor(uid, it)
	if err != nil {
		errJSON(w, http.StatusInternalServerError, err, "写收藏失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "added": added, "count": s.fav.CountFor(s.userID(r)),
		"note": map[bool]string{true: "已收藏", false: "已在收藏里"}[added],
	})
}

// handleFavoriteRemove 取消收藏。
func (s *Server) handleFavoriteRemove(w http.ResponseWriter, r *http.Request) {
	if s.fav == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "收藏存储不可用"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 id"})
		return
	}
	uid := s.userID(r)
	if s.needsLogin(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "取消收藏需要先登录", "loginRequired": true})
		return
	}
	err := s.fav.RemoveFor(uid, id)
	if err != nil {
		if err == favorites.ErrNotFound {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "这首不在收藏里"})
			return
		}
		errJSON(w, http.StatusInternalServerError, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": s.fav.CountFor(uid)})
}

// trackPlaylistInfo 是「这首歌所在的列表」的一行。
type trackPlaylistInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Count   int    `json:"count"`
	In      bool   `json:"in"`
	TrackID string `json:"trackId,omitempty"` // 在列表里时，移除要用这个（可能是老 ID）
}

// handleTrackPlaylists 返回「所有列表 + 这首歌是否在其中」。
// 前端据此画一张表：没在的点一下加进去，在的点一下移出来。
func (s *Server) handleTrackPlaylists(w http.ResponseWriter, r *http.Request) {
	if s.play == nil {
		writeJSON(w, http.StatusOK, map[string]any{"playlists": []any{}})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少曲目 id"})
		return
	}
	var path, title, artist string
	if e, ok := s.o.Lib.Get(id); ok {
		path, title, artist = e.Path, e.Title, e.Artist
	}

	out := make([]trackPlaylistInfo, 0, 16)
	uid := s.userID(r)
	for _, p := range s.play.ListFor(uid) {
		row := trackPlaylistInfo{ID: p.ID, Name: p.Name, Count: len(p.Tracks)}
		for _, t := range p.Tracks {
			if t.ID == id || (path != "" && t.Path == path) ||
				(title != "" && sameSongLoose(t.Title, title, t.Artist, artist)) {
				row.In = true
				row.TrackID = t.ID
				if row.TrackID == "" {
					row.TrackID = t.Path
				}
				break
			}
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": out, "count": len(out)})
}

// sameSongLoose 只在「没有 id、但有路径/标题」的老条目上兜底匹配。
func sameSongLoose(a, b, aa, ba string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) &&
		strings.EqualFold(strings.TrimSpace(aa), strings.TrimSpace(ba))
}

// favCount 只是给 stats 用的轻量统计（多用户时统计当前账号的）。
func (s *Server) favCount(r *http.Request) int {
	if s.fav == nil {
		return 0
	}
	return s.fav.CountFor(s.userID(r))
}
