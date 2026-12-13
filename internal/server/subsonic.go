package server

// OpenSubsonic / Subsonic 只读兼容层（v3.4.1）
//
// 目的很单纯：让 Symfonium、音流、DSub、play:Sub、Feishin、Sonixd 这些现成客户端
// 直接把 mplay 当成一台音乐服务器。它们只认 /rest/*.view 这一套协议，接口几十个，
// 但常用的就十几个：能列歌手 / 专辑 / 歌曲、能取流、能取封面、能列播放列表。
//
// 取舍：
//   - 只读。star / setRating / updatePlaylist 之类一律返回「不支持」，不假装成功，
//     免得客户端以为写进去了却在网页端看不到。
//   - scrobble 例外：它只写本机的播放进度（就是网页端那条「最近播放」），
//     不碰用户的曲库文件，属于「播放行为的副产品」，收下更符合预期。
//   - 认证：明文密码（p=）走 pbkdf2 校验；网页登录态（mplay_session）同样可用。
//     token 认证（t= + s=）需要服务端能算出 md5(password+salt)，而 mplay 只存
//     pbkdf2 哈希、不可逆，所以给明确错误让人改用明文密码，而不是假装通过。
//   - 多用户：按账号过滤可见曲目（共享目录 ∪ 本人私有目录），和别人私有目录互不可见。

import (
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hktalent/mplay/internal/favorites"
	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/playlists"
)

const (
	subAPIVersion = "1.16.1"
	subServerName = "mplay"
)

// ---------- 通用元素模型：一份数据同时能出 JSON 与 XML ----------

type sxAttr struct {
	k string
	v any // string / int / int64 / float64 / bool
}

type sx struct {
	name  string
	attrs []sxAttr
	kids  []*sx
	text  string
}

func el(name string) *sx { return &sx{name: name} }

func (e *sx) a(k string, v any) *sx {
	e.attrs = append(e.attrs, sxAttr{k: k, v: v})
	return e
}

func (e *sx) add(kids ...*sx) *sx {
	for _, k := range kids {
		if k != nil {
			e.kids = append(e.kids, k)
		}
	}
	return e
}

// subArrayKids 是「规范里永远是数组」的子元素名。
// Subsonic 的 JSON 形态里 song/album/playlist 这批即使只有一条也是数组，
// 客户端大多直接当数组遍历，给成对象会直接报错或显示空白。
var subArrayKids = map[string]bool{
	"song": true, "album": true, "playlist": true, "index": true,
	"entry": true, "genre": true, "shortcut": true, "video": true,
	"artist": false, // getArtist 返回的是单个对象，不能一律套数组
}

// toJSON 把元素转成 Subsonic JSON 的形状：属性变成对象字段，子元素按名字嵌套
// （同名子元素合成数组）。
func (e *sx) toJSON() map[string]any {
	m := make(map[string]any, len(e.attrs)+len(e.kids)+1)
	for _, a := range e.attrs {
		m[a.k] = a.v
	}
	if e.text != "" {
		m["value"] = e.text
	}
	kidNames := make(map[string]bool, len(e.kids))
	for _, k := range e.kids {
		kidNames[k.name] = true
		v := k.toJSON()
		if old, ok := m[k.name]; ok {
			switch list := old.(type) {
			case []any:
				m[k.name] = append(list, v)
			default:
				m[k.name] = []any{old, v}
			}
		} else {
			m[k.name] = v
		}
	}
	// 规范里的「数组元素」即使只有一条也要输出成数组：客户端普遍直接遍历。
	for name, v := range m {
		if !subArrayKids[name] || !kidNames[name] {
			continue
		}
		if _, isList := v.([]any); !isList {
			m[name] = []any{v}
		}
	}
	return m
}

func (e *sx) writeXML(b *strings.Builder) {
	b.WriteByte('<')
	b.WriteString(e.name)
	for _, a := range e.attrs {
		b.WriteByte(' ')
		b.WriteString(a.k)
		b.WriteString(`="`)
		xml.EscapeText(b, []byte(fmt.Sprint(a.v)))
		b.WriteByte('"')
	}
	if len(e.kids) == 0 && e.text == "" {
		b.WriteString("/>")
		return
	}
	b.WriteByte('>')
	if e.text != "" {
		xml.EscapeText(b, []byte(e.text))
	}
	for _, k := range e.kids {
		k.writeXML(b)
	}
	b.WriteString("</")
	b.WriteString(e.name)
	b.WriteByte('>')
}

// writeSub 输出 subsonic-response 信封（JSON 或 XML）。
func writeSub(w http.ResponseWriter, r *http.Request, payload *sx, code int, msg string) {
	root := el("subsonic-response").
		a("xmlns", "http://subsonic.org/restapi").
		a("status", map[bool]string{true: "failed", false: "ok"}[code != 0]).
		a("version", subAPIVersion).
		a("type", subServerName).
		a("serverVersion", s2Version).
		a("openSubsonic", true)
	if code != 0 {
		e := el("error").a("code", code).a("message", msg)
		root.kids = append(root.kids, e)
	} else if payload != nil {
		root.kids = append(root.kids, payload)
	}
	fmt := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("f")))
	if fmt == "" {
		fmt = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	}
	if fmt == "json" || fmt == "jsonp" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(map[string]any{root.name: root.toJSON()})
		return
	}
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteByte('\n')
	root.writeXML(&b)
	b.WriteByte('\n')
	_, _ = w.Write([]byte(b.String()))
}

// s2Version 由 main 的 version 变量在启动时注入（避免两处版本号漂移）。
var s2Version = "3.4.10"

// SetSubsonicVersion 供 main 注入真实版本号。
func SetSubsonicVersion(v string) { s2Version = v }

// ---------- 认证 ----------

type subAuthInfo struct {
	UID  string
	Name string
	OK   bool
	// Code/Message 非空表示要按 Subsonic 的错误码回一个 failed。
	Code    int
	Message string
}

// subAuth 解析 u/p、t/s 或网页登录态。单人模式（没人注册）下放行任意账号，
// 因为那本来就是「开门听歌」的语义。
func (s *Server) subAuth(r *http.Request) subAuthInfo {
	q := r.URL.Query()
	if s.users == nil || !s.users.Enabled() {
		return subAuthInfo{OK: true, UID: "", Name: q.Get("u")}
	}
	// 先看网页登录态：浏览器里已经登录的人，客户端也能直接复用同一份 Cookie。
	if tok := sessionToken(r); tok != "" {
		if u, ok := s.users.SessionUser(tok); ok {
			return subAuthInfo{OK: true, UID: u.ID, Name: u.Name}
		}
	}
	name := strings.TrimSpace(q.Get("u"))
	pass := q.Get("p")
	if name == "" {
		return subAuthInfo{Code: 10, Message: "缺少参数 u（用户名）"}
	}
	// t+s 令牌认证（v3.4.2）：只对「设过 Subsonic 专用密码」的账号可用。
	// 主密码仍然是 pbkdf2 单向哈希，算不出 md5(password+salt)，这是设计上的隔离。
	if tok := strings.TrimSpace(q.Get("t")); tok != "" {
		salt := strings.TrimSpace(q.Get("s"))
		if salt == "" {
			return subAuthInfo{Code: 10, Message: "有 t（令牌）就必须带 s（盐）"}
		}
		if u, ok := s.users.VerifyToken(name, tok, salt); ok {
			return subAuthInfo{OK: true, UID: u.ID, Name: u.Name}
		}
		return subAuthInfo{Code: 40, Message: "令牌不对：这个账号还没设 Subsonic 密码，或密码与令牌不匹配（在网页端「账号 → Subsonic 密码」里设置）"}
	}
	if strings.HasPrefix(pass, "enc:") {
		raw, err := hex.DecodeString(strings.TrimPrefix(pass, "enc:"))
		if err != nil {
			return subAuthInfo{Code: 40, Message: "密码编码不合法"}
		}
		pass = string(raw)
	}
	u, ok := s.users.Verify(name, pass)
	if !ok {
		return subAuthInfo{Code: 40, Message: "用户名或密码不正确"}
	}
	return subAuthInfo{OK: true, UID: u.ID, Name: u.Name}
}

// ---------- 视图构建 ----------

func (s *Server) subEntries(uid string) []media.Entry {
	items := s.o.Lib.List()
	if s.multiUser() {
		out := make([]media.Entry, 0, len(items))
		for _, e := range items {
			if s.visibleFor(uid, e) {
				out = append(out, e)
			}
		}
		return out
	}
	return items
}

func subAlbumID(e media.Entry) string {
	key := e.AlbumArtist
	if key == "" {
		key = e.Artist
	}
	if e.Album == "" {
		// 没有专辑标签：每张「专辑」就是这首单曲，避免整库被塞进一个 Unknown 专辑。
		return "al-" + subHash(key+"|"+e.ID)
	}
	return "al-" + subHash(key+"|"+e.Album)
}

func subArtistID(name string) string {
	if strings.TrimSpace(name) == "" {
		return "ar-unknown"
	}
	return "ar-" + subHash(name)
}

func subHash(s string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(s))))
	return fmt.Sprintf("%016x", h.Sum64())
}

func subSuffix(e media.Entry) string {
	return strings.TrimPrefix(strings.ToLower(e.Ext), ".")
}

func subChild(e media.Entry) *sx {
	artist := e.Artist
	if artist == "" {
		artist = "未知歌手"
	}
	album := e.Album
	if album == "" {
		album = "未知专辑"
	}
	mimeType := contentTypes()[e.Ext]
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	n := el("song").
		a("id", e.ID).
		a("parent", subAlbumID(e)).
		a("isDir", false).
		a("title", fallbackStr(e.Title, e.Name)).
		a("album", album).
		a("artist", artist).
		a("isVideo", e.Kind == "video")
	if e.Year != "" {
		n.a("year", subInt(e.Year))
	}
	n.a("coverArt", e.ID).
		a("size", e.Size).
		a("contentType", mimeType).
		a("suffix", subSuffix(e)).
		a("duration", int(e.Duration+0.5)).
		a("type", "music")
	if e.Bitrate > 0 {
		n.a("bitRate", e.Bitrate)
	}
	if e.AlbumArtist != "" {
		n.a("displayAlbumArtist", e.AlbumArtist)
	}
	n.a("albumId", subAlbumID(e)).a("artistId", subArtistID(artist))
	return n
}

func subAlbumOf(id, name, artist string, items []media.Entry) *sx {
	var dur, size float64
	var created int64
	cover := ""
	for _, e := range items {
		dur += e.Duration
		size += float64(e.Size)
		if e.ModTime > created {
			created = e.ModTime
		}
		if cover == "" && e.HasCover {
			cover = e.ID
		}
	}
	if cover == "" && len(items) > 0 {
		cover = items[0].ID
	}
	a := el("album").
		a("id", id).
		a("parent", subArtistID(artist)).
		a("album", name).
		a("name", name).
		a("artist", fallbackStr(artist, "未知歌手")).
		a("artistId", subArtistID(fallbackStr(artist, "未知歌手"))).
		a("coverArt", cover).
		a("songCount", len(items)).
		a("duration", int(dur+0.5)).
		a("created", subTime(created)).
		a("playCount", 0)
	if len(items) > 0 && items[0].Year != "" {
		a.a("year", subInt(items[0].Year))
	}
	return a
}

// subTime 把曲库里的纳秒时间戳换成 Subsonic 要的 ISO8601（秒精度）。
func subTime(ns int64) string {
	if ns <= 0 {
		return "1970-01-01T00:00:00Z"
	}
	return time.Unix(0, ns).UTC().Format("2006-01-02T15:04:05Z")
}

func fallbackStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func subInt(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// groupAlbums 按专辑 id 聚合；albumOrder 保留首次出现顺序。
func groupAlbums(items []media.Entry) (map[string][]media.Entry, []string) {
	byID := map[string][]media.Entry{}
	var order []string
	for _, e := range items {
		id := subAlbumID(e)
		if _, ok := byID[id]; !ok {
			order = append(order, id)
		}
		byID[id] = append(byID[id], e)
	}
	return byID, order
}

func albumName(items []media.Entry) (name, artist string) {
	if len(items) == 0 {
		return "未知专辑", "未知歌手"
	}
	e := items[0]
	name = fallbackStr(e.Album, "未知专辑")
	artist = fallbackStr(fallbackStr(e.AlbumArtist, e.Artist), "未知歌手")
	return
}

// ---------- 入口 ----------

func (s *Server) handleSubsonic(w http.ResponseWriter, r *http.Request) {
	if s.o.Lib == nil {
		writeSub(w, r, nil, 0, "")
		return
	}
	method := r.PathValue("method")
	method = strings.TrimSuffix(method, ".view")
	method = strings.TrimSuffix(method, ".api")
	auth := s.subAuth(r)
	if !auth.OK {
		writeSub(w, r, nil, auth.Code, auth.Message)
		return
	}
	q := r.URL.Query()

	switch method {
	case "ping":
		writeSub(w, r, nil, 0, "")

	case "getLicense":
		writeSub(w, r, el("license").a("valid", true), 0, "")

	case "getMusicFolders":
		f := el("musicFolder").a("id", 1).a("name", "mplay")
		writeSub(w, r, el("musicFolders").add(f), 0, "")

	case "getIndexes":
		s.subIndexes(w, r, auth)

	case "getArtists":
		s.subArtists(w, r, auth)

	case "getArtist":
		s.subArtist(w, r, auth, q.Get("id"))

	case "getAlbum":
		s.subAlbum(w, r, auth, q.Get("id"))

	case "getAlbumList2", "getAlbumList":
		s.subAlbumList(w, r, auth, method)

	case "getSong":
		s.subSong(w, r, auth, q.Get("id"))

	case "search3", "search2", "search":
		s.subSearch(w, r, auth, method)

	case "getPlaylists":
		s.subPlaylists(w, r, auth)

	case "getPlaylist":
		s.subPlaylist(w, r, auth, q.Get("id"))

	case "getStarred2", "getStarred":
		s.subStarred(w, r, auth)

	case "stream", "download":
		s.subStream(w, r, auth, method == "download")

	case "getCoverArt":
		s.subCover(w, r, auth, q.Get("id"))

	case "scrobble":
		if id := q.Get("id"); id != "" && s.prog != nil {
			_, _ = s.prog.Played(progressKey(auth.UID), id)
		}
		writeSub(w, r, nil, 0, "")

	case "getPlayQueue":
		s.subGetPlayQueue(w, r, auth)

	// v3.4.2：写操作。mplay 从「只读兼容层」变成「能改数据的兼容层」。
	case "savePlayQueue":
		s.subSavePlayQueue(w, r, auth)

	case "star":
		s.subStar(w, r, auth, true)

	case "unstar":
		s.subStar(w, r, auth, false)

	case "setRating":
		s.subSetRating(w, r, auth)

	case "createPlaylist":
		s.subCreatePlaylist(w, r, auth)

	case "updatePlaylist":
		s.subUpdatePlaylist(w, r, auth)

	case "deletePlaylist":
		s.subDeletePlaylist(w, r, auth)

	// 仍然不做的：分享链接、建用户/改密码（账号体系走网页端）、点唱机。
	case "updateShare", "createShare", "deleteShare",
		"createUser", "updateUser", "deleteUser", "changePassword", "jukeboxControl":
		writeSub(w, r, nil, 50, "mplay 不做这个动作：分享/建账号/点唱机请在网页端操作（标星、评分、列表、续播已支持）")

	default:
		writeSub(w, r, nil, 70, "mplay 没有实现这个方法："+method)
	}
}

// progressKey 把账号映射成进度库的 key：匿名/单人模式用 local。
func progressKey(uid string) string {
	if uid == "" {
		return "local"
	}
	return uid
}

// ---------- 各方法 ----------

func (s *Server) subIndexes(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	items := s.subEntries(auth.UID)
	seen := map[string]bool{}
	var names []string
	for _, e := range items {
		a := fallbackStr(e.Artist, "未知歌手")
		if !seen[a] {
			seen[a] = true
			names = append(names, a)
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	root := el("indexes").a("lastModified", time.Now().Unix()*1000).a("ignoredArticles", "The El La Los Las Le Les")
	cur := ""
	var group *sx
	for _, name := range names {
		letter := strings.ToUpper(string([]rune(name)[0:1]))
		if group == nil || letter != cur {
			cur = letter
			group = el("index").a("name", letter)
			root.kids = append(root.kids, group)
		}
		group.kids = append(group.kids, el("artist").a("id", subArtistID(name)).a("name", name))
	}
	writeSub(w, r, root, 0, "")
}

func (s *Server) subArtists(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	items := s.subEntries(auth.UID)
	byID, order := groupAlbums(items)
	nameByID := map[string]string{}
	artistAlbums := map[string][]string{}
	for _, aid := range order {
		name, artist := albumName(byID[aid])
		nameByID[artist] = artist
		artistAlbums[artist] = append(artistAlbums[artist], aid)
		_ = name
	}
	var names []string
	for n := range artistAlbums {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	root := el("artists").a("ignoredArticles", "The El La Los Las Le Les")
	cur := ""
	var group *sx
	for _, n := range names {
		letter := strings.ToUpper(string([]rune(n)[0:1]))
		if group == nil || letter != cur {
			cur = letter
			group = el("index").a("name", letter)
			root.kids = append(root.kids, group)
		}
		group.kids = append(group.kids, el("artist").
			a("id", subArtistID(n)).
			a("name", n).
			a("albumCount", len(artistAlbums[n])).
			a("coverArt", firstCover(byID, artistAlbums[n])))
	}
	writeSub(w, r, root, 0, "")
}

func firstCover(byID map[string][]media.Entry, ids []string) string {
	for _, id := range ids {
		for _, e := range byID[id] {
			if e.HasCover {
				return e.ID
			}
		}
	}
	return ""
}

func (s *Server) subArtist(w http.ResponseWriter, r *http.Request, auth subAuthInfo, id string) {
	items := s.subEntries(auth.UID)
	byID, order := groupAlbums(items)
	name := ""
	for _, aid := range order {
		_, artist := albumName(byID[aid])
		if subArtistID(artist) == id {
			name = artist
			break
		}
	}
	if name == "" {
		writeSub(w, r, nil, 70, "歌手不存在")
		return
	}
	node := el("artist").a("id", id).a("name", name).a("albumCount", 0)
	count := 0
	for _, aid := range order {
		_, artist := albumName(byID[aid])
		if subArtistID(artist) != id {
			continue
		}
		n, _ := albumName(byID[aid])
		node.kids = append(node.kids, subAlbumOf(aid, n, name, byID[aid]))
		count++
	}
	node.a("albumCount", count)
	writeSub(w, r, node, 0, "")
}

func (s *Server) subAlbum(w http.ResponseWriter, r *http.Request, auth subAuthInfo, id string) {
	items := s.subEntries(auth.UID)
	byID, _ := groupAlbums(items)
	list, ok := byID[id]
	if !ok {
		writeSub(w, r, nil, 70, "专辑不存在")
		return
	}
	name, artist := albumName(list)
	node := subAlbumOf(id, name, artist, list)
	sort.SliceStable(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	for _, e := range list {
		node.kids = append(node.kids, subChild(e))
	}
	writeSub(w, r, node, 0, "")
}

func (s *Server) subAlbumList(w http.ResponseWriter, r *http.Request, auth subAuthInfo, method string) {
	q := r.URL.Query()
	typ := fallbackStr(q.Get("type"), "alphabeticalByName")
	size := subInt(q.Get("size"))
	if size <= 0 || size > 500 {
		size = 50
	}
	offset := subInt(q.Get("offset"))
	items := s.subEntries(auth.UID)
	byID, order := groupAlbums(items)

	// 进度信息（最近播放 / 播放次数）按账号取，用于 recent / frequent 排序。
	playAt := map[string]int64{}
	plays := map[string]int{}
	if s.prog != nil {
		for _, rec := range s.prog.Recent(progressKey(auth.UID), 600, false) {
			playAt[rec.TrackID] = rec.At
			plays[rec.TrackID] = rec.Plays
		}
	}
	albumAt := func(id string) int64 {
		var at int64
		for _, e := range byID[id] {
			if v := playAt[e.ID]; v > at {
				at = v
			}
		}
		return at
	}
	albumPlays := func(id string) int {
		var n int
		for _, e := range byID[id] {
			n += plays[e.ID]
		}
		return n
	}
	albumNewest := func(id string) int64 {
		var m int64
		for _, e := range byID[id] {
			if e.ModTime > m {
				m = e.ModTime
			}
		}
		return m
	}
	albumNameStr := func(id string) string { n, _ := albumName(byID[id]); return n }

	ids := append([]string(nil), order...)
	switch typ {
	case "newest":
		sort.SliceStable(ids, func(i, j int) bool { return albumNewest(ids[i]) > albumNewest(ids[j]) })
	case "recent":
		sort.SliceStable(ids, func(i, j int) bool { return albumAt(ids[i]) > albumAt(ids[j]) })
	case "frequent":
		sort.SliceStable(ids, func(i, j int) bool { return albumPlays(ids[i]) > albumPlays(ids[j]) })
	case "random":
		shuffleStrings(ids)
	case "byYear":
		from := subInt(q.Get("fromYear"))
		to := subInt(q.Get("toYear"))
		var keep []string
		for _, id := range ids {
			y := 0
			if len(byID[id]) > 0 {
				y = subInt(byID[id][0].Year)
			}
			if from > 0 && y < from {
				continue
			}
			if to > 0 && y > to {
				continue
			}
			keep = append(keep, id)
		}
		ids = keep
		sort.SliceStable(ids, func(i, j int) bool { return albumNameStr(ids[i]) < albumNameStr(ids[j]) })
	case "starred":
		fav := s.subFavoriteIDs(auth.UID)
		var keep []string
		for _, id := range ids {
			for _, e := range byID[id] {
				if fav[e.ID] {
					keep = append(keep, id)
					break
				}
			}
		}
		ids = keep
	default: // alphabeticalByName / alphabeticalByArtist / highest ...
		sort.SliceStable(ids, func(i, j int) bool {
			return strings.ToLower(albumNameStr(ids[i])) < strings.ToLower(albumNameStr(ids[j]))
		})
	}
	if offset > 0 {
		if offset >= len(ids) {
			ids = nil
		} else {
			ids = ids[offset:]
		}
	}
	if len(ids) > size {
		ids = ids[:size]
	}
	listNode := el("albumList2")
	if method == "getAlbumList" {
		listNode = el("albumList")
	}
	for _, id := range ids {
		name, artist := albumName(byID[id])
		listNode.kids = append(listNode.kids, subAlbumOf(id, name, artist, byID[id]))
	}
	writeSub(w, r, listNode, 0, "")
}

func shuffleStrings(list []string) {
	// 用时间做种子的 Fisher-Yates：兼容层不需要密码学随机。
	seed := uint64(time.Now().UnixNano())
	for i := len(list) - 1; i > 0; i-- {
		seed = seed*6364136223846793005 + 1442695040888963407
		j := int(seed >> 33 % uint64(i+1))
		list[i], list[j] = list[j], list[i]
	}
}

func (s *Server) subSong(w http.ResponseWriter, r *http.Request, auth subAuthInfo, id string) {
	for _, e := range s.subEntries(auth.UID) {
		if e.ID == id {
			writeSub(w, r, subChild(e), 0, "")
			return
		}
	}
	writeSub(w, r, nil, 70, "曲目不存在")
}

func (s *Server) subSearch(w http.ResponseWriter, r *http.Request, auth subAuthInfo, method string) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("query"))
	if query == "" {
		query = strings.TrimSpace(q.Get("any"))
	}
	songCount := subInt(q.Get("songCount"))
	albumCount := subInt(q.Get("albumCount"))
	artistCount := subInt(q.Get("artistCount"))
	if songCount <= 0 || songCount > 500 {
		songCount = 50
	}
	if albumCount <= 0 || albumCount > 500 {
		albumCount = 20
	}
	if artistCount <= 0 || artistCount > 500 {
		artistCount = 20
	}
	items := s.subEntries(auth.UID)
	type scored struct {
		e media.Entry
		s int
	}
	var hits []scored
	for _, e := range items {
		if sc := media.FuzzyScore(query, e.Title, e.Artist, e.Album, e.Name); sc > 0 {
			hits = append(hits, scored{e, sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].s > hits[j].s })
	if len(hits) > songCount {
		hits = hits[:songCount]
	}
	matched := make([]media.Entry, 0, len(hits))
	for _, h := range hits {
		matched = append(matched, h.e)
	}
	byID, order := groupAlbums(matched)
	var albums []string
	seenArtist := map[string]bool{}
	var artists []string
	for _, id := range order {
		if len(albums) < albumCount {
			albums = append(albums, id)
		}
		_, a := albumName(byID[id])
		if !seenArtist[a] && len(artists) < artistCount {
			seenArtist[a] = true
			artists = append(artists, a)
		}
	}

	name := "searchResult3"
	switch method {
	case "search2", "search":
		name = "searchResult2"
	}
	root := el(name)
	if method != "search3" {
		// 老版本用 <song> 平铺，不放 <artist>/<album> 结构。
		for _, e := range matched {
			root.kids = append(root.kids, subChild(e))
		}
		writeSub(w, r, root, 0, "")
		return
	}
	for _, a := range artists {
		root.kids = append(root.kids, el("artist").a("id", subArtistID(a)).a("name", a).a("albumCount", 0))
	}
	for _, id := range albums {
		n, a := albumName(byID[id])
		root.kids = append(root.kids, subAlbumOf(id, n, a, byID[id]))
	}
	for _, e := range matched {
		root.kids = append(root.kids, subChild(e))
	}
	writeSub(w, r, root, 0, "")
}

func (s *Server) subFavoriteIDs(uid string) map[string]bool {
	out := map[string]bool{}
	if s.fav == nil {
		return out
	}
	for _, it := range s.fav.ListFor(uid) {
		out[it.ID] = true
	}
	return out
}

func (s *Server) subStarred(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	fav := s.subFavoriteIDs(auth.UID)
	root := el("starred2")
	if r.URL.Path != "" && strings.Contains(r.URL.Path, "getStarred.") {
		root = el("starred")
	}
	if len(fav) == 0 {
		writeSub(w, r, root, 0, "")
		return
	}
	var items []media.Entry
	for _, e := range s.subEntries(auth.UID) {
		if fav[e.ID] {
			items = append(items, e)
		}
	}
	byID, order := groupAlbums(items)
	for _, id := range order {
		n, a := albumName(byID[id])
		root.kids = append(root.kids, subAlbumOf(id, n, a, byID[id]))
	}
	for _, e := range items {
		root.kids = append(root.kids, subChild(e))
	}
	writeSub(w, r, root, 0, "")
}

func (s *Server) subPlaylists(w http.ResponseWriter, r *http.Request, auth subAuthInfo) {
	root := el("playlists")
	if s.play == nil {
		writeSub(w, r, root, 0, "")
		return
	}
	for _, p := range s.play.ListFor(auth.UID) {
		root.kids = append(root.kids, el("playlist").
			a("id", p.ID).
			a("name", p.Name).
			a("songCount", len(p.Tracks)).
			a("created", time.Unix(p.CreatedAt, 0).UTC().Format("2006-01-02T15:04:05Z")).
			a("changed", time.Unix(p.UpdatedAt, 0).UTC().Format("2006-01-02T15:04:05Z")).
			a("owner", auth.Name))
	}
	writeSub(w, r, root, 0, "")
}

func (s *Server) subPlaylist(w http.ResponseWriter, r *http.Request, auth subAuthInfo, id string) {
	if s.play == nil {
		writeSub(w, r, nil, 70, "列表不存在")
		return
	}
	var found *playlists.Playlist
	for _, p := range s.play.ListFor(auth.UID) {
		if p.ID == id {
			cp := p
			found = &cp
			break
		}
	}
	if found == nil {
		writeSub(w, r, nil, 70, "列表不存在")
		return
	}
	byID := map[string]media.Entry{}
	for _, e := range s.subEntries(auth.UID) {
		byID[e.ID] = e
	}
	root := el("playlist").
		a("id", found.ID).
		a("name", found.Name).
		a("songCount", len(found.Tracks)).
		a("owner", auth.Name).
		a("created", time.Unix(found.CreatedAt, 0).UTC().Format("2006-01-02T15:04:05Z")).
		a("changed", time.Unix(found.UpdatedAt, 0).UTC().Format("2006-01-02T15:04:05Z"))
	var dur float64
	for _, tr := range found.Tracks {
		if e, ok := byID[tr.ID]; ok {
			dur += e.Duration
			root.kids = append(root.kids, subChild(e))
		}
	}
	root.a("duration", int(dur+0.5))
	writeSub(w, r, root, 0, "")
}

func (s *Server) subCover(w http.ResponseWriter, r *http.Request, auth subAuthInfo, id string) {
	// id 可能是曲目 id，也可能是专辑 id（客户端拿 coverArt 原样传回来）。
	var target media.Entry
	found := false
	if strings.HasPrefix(id, "al-") {
		byID, _ := groupAlbums(s.subEntries(auth.UID))
		for _, e := range byID[id] {
			if e.HasCover {
				target, found = e, true
				break
			}
		}
		if !found && len(byID[id]) > 0 {
			target, found = byID[id][0], true
		}
	} else {
		target, found = s.o.Lib.Get(id)
		if found && !s.visibleFor(auth.UID, target) {
			found = false
		}
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	data, mimeType, err := s.o.Lib.Cover(target)
	if err != nil || len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

// subStream 取流：客户端要转码（format / maxBitRate）且本机有 ffmpeg 就走转码，
// 否则原样发（Range 全支持，客户端能拖进度条）。
func (s *Server) subStream(w http.ResponseWriter, r *http.Request, auth subAuthInfo, download bool) {
	id := r.URL.Query().Get("id")
	e, ok := s.o.Lib.Get(id)
	if !ok || !s.visibleFor(auth.UID, e) {
		writeSub(w, r, nil, 70, "曲目不存在")
		return
	}
	q := r.URL.Query()
	format := strings.ToLower(strings.TrimSpace(q.Get("format")))
	maxRate := subInt(q.Get("maxBitRate"))
	wantTranscode := format != "" || maxRate > 0
	if wantTranscode && s.transcoderAvailable() {
		if format == "" {
			format = "mp3"
		}
		br := maxRate
		if br <= 0 {
			br = 192
		}
		s.serveTranscode(w, r, e, format, br)
		return
	}
	if download {
		r2 := r.Clone(r.Context())
		q2 := r2.URL.Query()
		q2.Set("download", "1")
		r2.URL.RawQuery = q2.Encode()
	}
	s.serveFile(w, r, e, download)
}

// serveFile 与 /media/{id} 相同的发送逻辑，但走 Subsonic 的参数名。
func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, e media.Entry, download bool) {
	f, err := openMedia(e)
	if err != nil {
		writeSub(w, r, nil, 70, "文件无法打开（可能已被移动）")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeSub(w, r, nil, 0, "")
		return
	}
	if ct := contentTypes()[e.Ext]; ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if download {
		w.Header().Set("Content-Disposition", "attachment; filename=\""+strings.ReplaceAll(e.Name, "\"", "")+"\"")
	}
	http.ServeContent(w, r, e.Name, st.ModTime(), f)
}

// favoriteItemFromEntry 把曲库条目包成收藏项（Subsonic 的 star 只读展示用）。
func favoriteItemFromEntry(e media.Entry) favorites.Item {
	return favorites.Item{ID: e.ID, Title: e.Title, Artist: e.Artist, Album: e.Album, Duration: e.Duration, Path: e.Path}
}
