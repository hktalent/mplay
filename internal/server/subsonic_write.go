// subsonic_write.go 是 OpenSubsonic 的「写」那一半（v3.4.2）。
//
// 上一版只读，客户端点星、打分、改列表、存队列全部回 code 50，
// 用起来的感受就是「这服务端是个只放的喇叭」。这一版把它补齐：
//
//	star / unstar         → 复用 favorites（跟网页端的 ❤️ 是同一份数据）
//	setRating             → internal/ratings（1-5，0 = 取消）
//	create/update/deletePlaylist → 复用 playlists（按 owner 隔离）
//	get/savePlayQueue     → internal/playqueue（整份覆盖，每账号一份）
//
// 原则有两条：
//  1. 只改「自己的」东西 —— 写操作一律按 auth.UID 落到 owner 上，
//     别人的收藏/列表动不了（单人模式下 UID 为空，等价于本地那份）；
//  2. id 一律以曲库为准 —— 客户端传来的 id 不在当前可见曲库里就不写，
//     免得 collects 一堆幽灵条目，回头界面上显示「不在当前曲库」。
package server

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/playlists"
	"github.com/hktalent/mplay/internal/playqueue"
)

// qids 收集同名多值参数（Subsonic 的 id、songId 都是可重复的）。
func qids(r *http.Request, key string) []string {
	out := make([]string, 0, 4)
	for _, v := range r.URL.Query()[key] {
		for _, one := range strings.Split(v, ",") {
			if one = strings.TrimSpace(one); one != "" {
				out = append(out, one)
			}
		}
	}
	return out
}

// resolveIDs 把 id / albumId / artistId 统一折算成「可见曲目 id」。
// 专辑与歌手会展开成其下所有曲目 —— Subsonic 客户端习惯一次标一整张。
func (s *Server) resolveSongIDs(r *http.Request, uid string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 8)
	addEntry := func(e media.Entry) {
		if !seen[e.ID] && s.visibleFor(uid, e) {
			seen[e.ID] = true
			out = append(out, e.ID)
		}
	}
	for _, id := range qids(r, "id") {
		if e, ok := s.o.Lib.Get(id); ok {
			addEntry(e)
		}
	}
	for _, aid := range qids(r, "albumId") {
		for _, e := range s.subEntries(uid) {
			if subAlbumID(e) == aid {
				addEntry(e)
			}
		}
	}
	for _, arid := range qids(r, "artistId") {
		for _, e := range s.subEntries(uid) {
			if subArtistID(e.Artist) == arid {
				addEntry(e)
			}
		}
	}
	return out
}

// ---------- star / unstar ----------

func (s *Server) subStar(w http.ResponseWriter, r *http.Request, auth subAuthInfo, star bool) {
	if s.fav == nil {
		writeSub(w, r, nil, 0, "")
		return
	}
	ids := s.resolveSongIDs(r, auth.UID)
	for _, id := range ids {
		if star {
			e, _ := s.o.Lib.Get(id)
			_, _ = s.fav.AddFor(auth.UID, favoriteItemFromEntry(e))
		} else {
			_ = s.fav.RemoveFor(auth.UID, id)
		}
	}
	// 标星成功后顺手广播一次，网页端开着的话 ❤️ 会立刻变。
	s.events.broadcast("library", map[string]any{"reason": "star"})
	writeSub(w, r, nil, 0, "")
}

// ---------- setRating ----------

func (s *Server) subSetRating(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeSub(w, r, nil, 10, "缺少参数 id")
		return
	}
	if _, ok := s.o.Lib.Get(id); !ok {
		writeSub(w, r, nil, 70, "曲库里没有这首歌："+id)
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("rating"))
	n, err := strconv.Atoi(raw)
	if raw == "" || err != nil || n < 0 || n > 5 {
		writeSub(w, r, nil, 10, "rating 必须是 0-5 的整数")
		return
	}
	if s.rat != nil {
		if err := s.rat.Set(auth.UID, id, n); err != nil {
			writeSub(w, r, nil, 0, "")
			return
		}
	}
	writeSub(w, r, nil, 0, "")
}

// ---------- 播放列表 ----------

// trackFromEntry 把曲目折成列表里的快照（与网页端结构一致）。
func trackFromEntry(e media.Entry) playlists.Track {
	return playlists.Track{ID: e.ID, Title: e.Title, Artist: e.Artist, Album: e.Album, Duration: e.Duration, Path: e.Path}
}

func (s *Server) subCreatePlaylist(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	if s.play == nil {
		writeSub(w, r, nil, 50, "没有曲库，列表不可用")
		return
	}
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	pid := strings.TrimSpace(q.Get("playlistId"))
	var tracks []playlists.Track
	for _, id := range qids(r, "songId") {
		if e, ok := s.o.Lib.Get(id); ok && s.visibleFor(auth.UID, e) {
			tracks = append(tracks, trackFromEntry(e))
		}
	}
	// playlistId 有值 = 「更新这张列表」：Subsonic 用 createPlaylist 兼做 update。
	if pid != "" {
		if !s.play.OwnedBy(pid, auth.UID) {
			writeSub(w, r, nil, 50, "这张列表不属于当前账号")
			return
		}
		if name != "" {
			if _, err := s.play.Rename(pid, name); err != nil {
				writeSub(w, r, nil, 0, err.Error())
				return
			}
		}
		if _, err := s.play.SetTracks(pid, tracks); err != nil {
			writeSub(w, r, nil, 0, err.Error())
			return
		}
		s.subPlaylistWritten(w, r, auth, pid)
		return
	}
	if name == "" {
		writeSub(w, r, nil, 10, "缺少参数 name")
		return
	}
	pl, err := s.play.CreateFor(auth.UID, name)
	if err != nil {
		writeSub(w, r, nil, 0, err.Error())
		return
	}
	if len(tracks) > 0 {
		if _, _, err := s.play.AddTracks(pl.ID, tracks); err != nil {
			writeSub(w, r, nil, 0, err.Error())
			return
		}
	}
	s.subPlaylistWritten(w, r, auth, pl.ID)
}

// subPlaylistWritten 回一整张列表（客户端拿它刷新界面）。
func (s *Server) subPlaylistWritten(w http.ResponseWriter, r *http.Request, auth subAuthInfo, id string) {
	pl, ok := s.play.Get(id)
	if !ok {
		writeSub(w, r, nil, 70, "列表不存在")
		return
	}
	node := el("playlist").a("id", pl.ID).a("name", pl.Name).a("songCount", len(pl.Tracks))
	node.a("created", subTime(pl.CreatedAt*1e9)).a("changed", subTime(pl.UpdatedAt*1e9)).a("owner", auth.Name)
	for i, t := range pl.Tracks {
		e, live := s.o.Lib.Get(t.ID)
		if !live {
			continue
		}
		node.add(subChild(e).a("track", i+1))
	}
	writeSub(w, r, node, 0, "")
}

func (s *Server) subUpdatePlaylist(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	if s.play == nil {
		writeSub(w, r, nil, 50, "没有曲库，列表不可用")
		return
	}
	pid := strings.TrimSpace(r.URL.Query().Get("playlistId"))
	if pid == "" {
		writeSub(w, r, nil, 10, "缺少参数 playlistId")
		return
	}
	if !s.play.OwnedBy(pid, auth.UID) {
		writeSub(w, r, nil, 50, "这张列表不属于当前账号")
		return
	}
	if name := strings.TrimSpace(r.URL.Query().Get("name")); name != "" {
		if _, err := s.play.Rename(pid, name); err != nil {
			writeSub(w, r, nil, 0, err.Error())
			return
		}
	}
	// 先删后加：Subsonic 规范要求先按索引删，再追加。
	if idxs := qids(r, "songIndexToRemove"); len(idxs) > 0 {
		pl, ok := s.play.Get(pid)
		if ok {
			nth := make([]int, 0, len(idxs))
			for _, raw := range idxs {
				if n, err := strconv.Atoi(raw); err == nil {
					nth = append(nth, n)
				}
			}
			sort.Sort(sort.Reverse(sort.IntSlice(nth)))
			for _, n := range nth {
				if n < 0 || n >= len(pl.Tracks) {
					continue
				}
				next, err := s.play.RemoveTrack(pid, pl.Tracks[n].ID)
				if err != nil {
					break
				}
				pl = next
			}
		}
	}
	var add []playlists.Track
	for _, id := range qids(r, "songIdToAdd") {
		if e, ok := s.o.Lib.Get(id); ok && s.visibleFor(auth.UID, e) {
			add = append(add, trackFromEntry(e))
		}
	}
	if len(add) > 0 {
		if _, _, err := s.play.AddTracks(pid, add); err != nil {
			writeSub(w, r, nil, 0, err.Error())
			return
		}
	}
	s.subPlaylistWritten(w, r, auth, pid)
}

func (s *Server) subDeletePlaylist(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	if s.play == nil {
		writeSub(w, r, nil, 50, "没有曲库，列表不可用")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeSub(w, r, nil, 10, "缺少参数 id")
		return
	}
	if !s.play.OwnedBy(id, auth.UID) {
		writeSub(w, r, nil, 50, "这张列表不属于当前账号")
		return
	}
	if err := s.play.Delete(id); err != nil {
		writeSub(w, r, nil, 0, err.Error())
		return
	}
	writeSub(w, r, nil, 0, "")
}

// ---------- 续播队列 ----------

func (s *Server) subGetPlayQueue(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	node := el("playQueue").a("current", "").a("position", 0)
	if s.pq != nil {
		if q, ok := s.pq.Get(auth.UID); ok {
			node.a("current", q.Current).a("position", q.Position)
			if q.Updated > 0 {
				node.a("changed", subTime(q.Updated*1e9))
			}
			for _, id := range q.IDs {
				if e, ok := s.o.Lib.Get(id); ok && s.visibleFor(auth.UID, e) {
					node.add(subChild(e))
				}
			}
		}
	}
	writeSub(w, r, node, 0, "")
}

func (s *Server) subSavePlayQueue(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	if s.pq == nil {
		writeSub(w, r, nil, 0, "")
		return
	}
	q := playqueue.Queue{Current: strings.TrimSpace(r.URL.Query().Get("current"))}
	if pos := strings.TrimSpace(r.URL.Query().Get("position")); pos != "" {
		if n, err := strconv.ParseInt(pos, 10, 64); err == nil && n >= 0 {
			q.Position = n
		}
	}
	for _, id := range qids(r, "id") {
		if _, ok := s.o.Lib.Get(id); ok {
			q.IDs = append(q.IDs, id)
		}
	}
	if err := s.pq.Save(auth.UID, q); err != nil {
		writeSub(w, r, nil, 0, "")
		return
	}
	writeSub(w, r, nil, 0, "")
}
