package server

// 智能列表的 HTTP 层（v3.4.1）：把 media.Entry + 收藏 + 播放进度映射成
// smart.Track，交给规则引擎算，再换回曲库条目返回给前端。

import (
	"net/http"
	"strings"

	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/smart"
)

func (s *Server) smartTracks(r *http.Request, uid string) ([]media.Entry, []smart.Track) {
	items := s.o.Lib.List()
	if s.multiUser() {
		items = s.filterVisible(r, items)
	}
	fav := map[string]bool{}
	if s.fav != nil {
		for _, it := range s.fav.ListFor(uid) {
			fav[it.ID] = true
		}
	}
	rec := map[string]int{}
	recAt := map[string]int64{}
	if s.prog != nil {
		for _, r := range s.prog.Recent(progressKey(uid), 600, false) {
			rec[r.TrackID] = r.Plays
			recAt[r.TrackID] = r.At
		}
	}
	out := make([]smart.Track, 0, len(items))
	for _, e := range items {
		out = append(out, smart.Track{
			ID:          e.ID,
			Title:       fallbackStr(e.Title, e.Name),
			Artist:      e.Artist,
			Album:       e.Album,
			AlbumArtist: e.AlbumArtist,
			Year:        e.Year,
			Ext:         strings.TrimPrefix(strings.ToLower(e.Ext), "."),
			Path:        e.Path,
			Duration:    e.Duration,
			Size:        e.Size,
			Added:       e.ModTime,
			Plays:       rec[e.ID],
			LastPlayed:  recAt[e.ID],
			Favorite:    fav[e.ID],
			HasLyric:    e.LyricSource != "",
		})
	}
	return items, out
}

// smartEntryPayload 把一张列表 ＋ 命中条目打成前端要的形状。
func (s *Server) smartEntryPayload(r *http.Request, uid string, l smart.List, withItems bool) (map[string]any, []media.Entry) {
	payload := map[string]any{
		"id": l.ID, "name": l.Name, "match": l.Match, "rules": l.Rules,
		"sort": l.Sort, "limit": l.Limit, "reverse": l.Reverse,
		"createdAt": l.CreatedAt, "updatedAt": l.UpdatedAt,
	}
	if !withItems {
		return payload, nil
	}
	entries, tracks := s.smartTracks(r, uid)
	byID := make(map[string]media.Entry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	hit := l.Apply(tracks)
	out := make([]media.Entry, 0, len(hit))
	for _, t := range hit {
		if e, ok := byID[t.ID]; ok {
			out = append(out, e)
		}
	}
	payload["count"] = len(out)
	payload["total"] = len(tracks)
	return payload, out
}

func (s *Server) handleSmartList(w http.ResponseWriter, r *http.Request) {
	uid := s.userID(r)
	if s.smart == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	lists := s.smart.ListFor(uid)
	out := make([]map[string]any, 0, len(lists))
	for _, l := range lists {
		// 列表页只需要「有几首」，不需要每首的完整条目；算一次是为了显示真实数量。
		p, hits := s.smartEntryPayload(r, uid, l, true)
		p["count"] = len(hits)
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleSmartCreate(w http.ResponseWriter, r *http.Request) {
	if s.smart == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "智能列表不可用"})
		return
	}
	var body smart.List
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	l, err := s.smart.Create(s.userID(r), body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "list": l})
}

func (s *Server) handleSmartGet(w http.ResponseWriter, r *http.Request) {
	if s.smart == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "智能列表不存在"})
		return
	}
	uid := s.userID(r)
	l, ok := s.smart.Get(uid, r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "智能列表不存在"})
		return
	}
	p, items := s.smartEntryPayload(r, uid, l, true)
	writeJSON(w, http.StatusOK, map[string]any{"list": p, "items": items})
}

func (s *Server) handleSmartUpdate(w http.ResponseWriter, r *http.Request) {
	if s.smart == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "智能列表不存在"})
		return
	}
	var body smart.List
	if err := decodeBody(r, &body); err != nil {
		errJSON(w, http.StatusBadRequest, err, "请求体必须是 JSON")
		return
	}
	l, err := s.smart.Update(s.userID(r), r.PathValue("id"), body)
	if err != nil {
		status := http.StatusBadRequest
		if err == smart.ErrNotFound {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "list": l})
}

func (s *Server) handleSmartDelete(w http.ResponseWriter, r *http.Request) {
	if s.smart == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "智能列表不存在"})
		return
	}
	if err := s.smart.Delete(s.userID(r), r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
