// accounts.go 是 v3.4.0 的「简单注册 + 多用户」HTTP 层。
//
// 设计原则（和 auth 中间件配合）：
//   - 没有账号时是单人模式：行为与 v3.3.0 完全一致，不需要登录；
//   - 注册了第一个账号后进入多用户模式：听歌、浏览曲库仍然开放（同一个屋檐
//     下不用登录也能放歌），但收藏 / 列表 / 续播 / 私有目录按账号隔离，
//     写操作要求登录会话（或本机直连，或访问令牌）。
//   - 会话用 HttpOnly Cookie 传递，前端不需要知道 token 长什么样。
package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/hktalent/mplay/internal/media"
	"github.com/hktalent/mplay/internal/progress"
	"github.com/hktalent/mplay/internal/users"
)

const (
	sessionCookie = "mplay_session"
	// 会话 Cookie 的有效期与 users.SessionTTL 对齐（45 天）。
	sessionMaxAge = 45 * 24 * 60 * 60
)

type ctxKeyUser struct{}

// identify 把 Cookie/Header 里的会话解析成账号放进 context。
// 不做拦截：没有会话就是匿名（guest）请求，由各 handler 自己决定要不要账号。
func (s *Server) identify(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.users != nil && s.users.Enabled() {
			if tok := sessionToken(r); tok != "" {
				if u, ok := s.users.SessionUser(tok); ok {
					next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyUser{}, u)))
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		return c.Value
	}
	if v := r.Header.Get("X-Mplay-Session"); v != "" {
		return v
	}
	if v := r.URL.Query().Get("session"); v != "" {
		return v
	}
	return ""
}

func setSessionCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		// 不设 Secure：家庭部署常见 http://nas:8737，设了 Secure 反而登不上。
	})
}

func clearSessionCookie(w http.ResponseWriter) { setSessionCookie(w, "", -1) }

// userFrom 返回当前账号；匿名时为 nil。
func (s *Server) userFrom(r *http.Request) *users.User {
	if v, ok := r.Context().Value(ctxKeyUser{}).(users.User); ok {
		u := v
		return &u
	}
	return nil
}

// userID 返回当前账号 id；匿名时为空串（单人模式也返回空串）。
func (s *Server) userID(r *http.Request) string {
	if u := s.userFrom(r); u != nil {
		return u.ID
	}
	return ""
}

// multiUser 表示是否已经进入多用户模式。
func (s *Server) multiUser() bool { return s.users != nil && s.users.Enabled() }

// needsLogin 表示「多用户模式 + 当前匿名」：个人数据接口要回 401 引导登录。
func (s *Server) needsLogin(r *http.Request) bool {
	return s.multiUser() && s.userFrom(r) == nil
}

// requireUser 取当前账号；不符合时写 401 并返回 false。
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (users.User, bool) {
	if u := s.userFrom(r); u != nil {
		return *u, true
	}
	if !s.multiUser() {
		// 单人模式：所有个人数据都属于「本机」，用一个空 id 的伪账号。
		return users.User{}, true
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{
		"error": "这个功能需要先登录", "loginRequired": true,
	})
	return users.User{}, false
}

// ── 登录状态 ────────────────────────────────────────

// handleAuthStatus 是前端启动时问的第一句：「要不要弹登录框？」
func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	u := s.userFrom(r)
	body := map[string]any{
		"ok":            true,
		"multiUser":     s.multiUser(),
		"userCount":     0,
		"allowRegister": true,
		"loginRequired": false,
	}
	if s.users != nil {
		body["userCount"] = s.users.Count()
	}
	if u != nil {
		body["user"] = u.View()
	} else if s.multiUser() {
		body["loginRequired"] = true
	}
	writeJSON(w, http.StatusOK, body)
}

type registerReq struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Display  string `json:"display"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "未启用账号功能（没有缓存目录）"})
		return
	}
	var req registerReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	first := s.users.Count() == 0
	u, sess, err := s.users.Register(req.Name, req.Password)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, users.ErrExists) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if req.Display != "" {
		if u2, err := s.users.SetDisplay(u.ID, req.Display); err == nil {
			u = u2
		}
	}
	// 第一个账号：把「上线前就存在」的收藏与列表认领过去，不让老数据变孤儿。
	if first {
		if n, err := s.fav.AssignOwnerless(u.ID); err == nil && n > 0 {
			log.Printf("把 %d 条历史收藏归属给 %s", n, u.Name)
		}
		if s.play != nil {
			if n, err := s.play.AssignOwnerless(u.ID); err == nil && n > 0 {
				log.Printf("把 %d 张历史列表归属给 %s", n, u.Name)
			}
		}
	}
	setSessionCookie(w, sess.Token, sessionMaxAge)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "user": u.View(), "first": first,
		"note": map[bool]string{true: "已创建管理员账号", false: "已注册"}[first],
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "未启用账号功能"})
		return
	}
	var req registerReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	sess, u, err := s.users.Login(req.Name, req.Password, r.UserAgent())
	if err != nil {
		status := http.StatusUnauthorized
		if errors.Is(err, users.ErrDisabled) {
			status = http.StatusForbidden
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	setSessionCookie(w, sess.Token, sessionMaxAge)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u.View()})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	tok := sessionToken(r)
	if s.users != nil && tok != "" {
		_ = s.users.Logout(tok)
	}
	clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type passwordReq struct {
	Password string `json:"password"`
	ID       string `json:"id"` // 管理员给别人改密码时用
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "未启用账号功能"})
		return
	}
	var req passwordReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	me := s.userFrom(r)
	if me == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先登录", "loginRequired": true})
		return
	}

	target := me.ID
	if req.ID != "" && req.ID != me.ID {
		if !me.Admin {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有管理员能改别人的密码"})
			return
		}
		if _, ok := s.users.Get(req.ID); !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "账号不存在"})
			return
		}
		target = req.ID
	}
	if err := s.users.SetPassword(target, req.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// 改自己的密码就把所有会话踢掉（包括当前），要求重新登录。
	if target == me.ID {
		_ = s.users.LogoutUser(target)
		clearSessionCookie(w)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "relogin": true, "note": "密码已更新，请重新登录"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": "密码已更新"})
}

// handleUsers 列出账号（管理员）。
func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	me := s.userFrom(r)
	if me == nil || !me.Admin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有管理员能查看账号列表"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.users.List(), "count": s.users.Count()})
}

type userActReq struct {
	Disabled bool `json:"disabled"`
}

func (s *Server) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "未启用账号功能"})
		return
	}
	me := s.userFrom(r)
	if me == nil || !me.Admin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有管理员能管理账号"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req userActReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	if id == me.ID && req.Disabled {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不能停用自己"})
		return
	}
	if err := s.users.SetDisabled(id, req.Disabled); err != nil {
		errJSON(w, http.StatusBadRequest, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "未启用账号功能"})
		return
	}
	me := s.userFrom(r)
	if me == nil || !me.Admin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "只有管理员能删除账号"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == me.ID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "不能删除自己"})
		return
	}
	if err := s.users.Delete(id); err != nil {
		errJSON(w, http.StatusBadRequest, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── 个人数据 ────────────────────────────────────────

// handleMe 是「我是谁 + 我有多少东西」的汇总。
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	body := map[string]any{
		"ok": true, "multiUser": s.multiUser(),
		"anon":      u.ID == "",
		"favorites": 0, "playlists": 0, "progress": 0, "roots": []string{},
	}
	if s.fav != nil {
		body["favorites"] = s.fav.CountFor(u.ID)
	}
	if s.play != nil {
		body["playlists"] = len(s.play.ListFor(u.ID))
	}
	if s.prog != nil {
		body["progress"] = s.prog.Count(u.ID)
	}
	if s.users != nil && u.ID != "" {
		body["user"] = u.View()
		body["roots"] = s.users.Roots(u.ID)
	}
	writeJSON(w, http.StatusOK, body)
}

type rootReq struct {
	Dir string `json:"dir"`
}

// handleRootsAdd 给当前账号加一个私有目录，并立刻触发扫描。
func (s *Server) handleRootsAdd(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if u.ID == "" || s.users == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "多用户模式才能添加私有目录"})
		return
	}
	var req rootReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	roots, err := s.users.AddRoot(u.ID, req.Dir)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// 新目录第一次扫描可能比较久，异步跑，前端靠 WebSocket 的 scan 事件刷新。
	if s.o.Lib != nil {
		s.o.Lib.RequestScan()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "roots": roots, "note": "已加入我的目录，正在扫描"})
}

func (s *Server) handleRootsRemove(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if u.ID == "" || s.users == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "多用户模式才能管理私有目录"})
		return
	}
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		var req rootReq
		if err := decodeBody(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 dir"})
			return
		}
		dir = req.Dir
	}
	roots, err := s.users.RemoveRoot(u.ID, dir)
	if err != nil {
		errJSON(w, http.StatusBadRequest, err, "")
		return
	}
	if s.o.Lib != nil {
		s.o.Lib.RequestScan()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "roots": roots})
}

// handleRecent 返回最近播放 / 继续收听。
func (s *Server) handleRecent(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n := atoiSafe(v, 1, 200); n > 0 {
			limit = n
		}
	}
	unfinished := r.URL.Query().Get("unfinished") == "1"
	type row struct {
		ID      string  `json:"id"`
		Title   string  `json:"title"`
		Artist  string  `json:"artist"`
		Album   string  `json:"album"`
		Pos     float64 `json:"pos"`
		Dur     float64 `json:"dur"`
		At      int64   `json:"at"`
		Plays   int     `json:"plays"`
		Done    bool    `json:"done"`
		In      bool    `json:"inLibrary"`
		Cover   string  `json:"cover,omitempty"`
		Stream  string  `json:"stream,omitempty"`
		Percent float64 `json:"percent"`
	}
	items := s.prog.Recent(u.ID, limit, unfinished)
	out := make([]row, 0, len(items))
	for _, rec := range items {
		row1 := row{ID: rec.TrackID, Pos: rec.Pos, Dur: rec.Dur, At: rec.At, Plays: rec.Plays, Done: rec.Done}
		if rec.Dur > 0 {
			row1.Percent = rec.Pos / rec.Dur * 100
			if row1.Percent > 100 {
				row1.Percent = 100
			}
		}
		if e, ok := s.o.Lib.Get(rec.TrackID); ok {
			row1.Title, row1.Artist, row1.Album = e.Title, e.Artist, e.Album
			if row1.Dur == 0 {
				row1.Dur = e.Duration
			}
			row1.In = true
			row1.Stream = "/media/" + e.ID
			row1.Cover = "/cover/" + e.ID
		}
		if row1.Title == "" {
			row1.Title = rec.TrackID
		}
		out = append(out, row1)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "count": len(out)})
}

type progressReq struct {
	ID     string  `json:"id"`
	Pos    float64 `json:"pos"`
	Dur    float64 `json:"dur"`
	Played bool    `json:"played"`
}

// handleProgressSave 记录播放位置（前端每 10 秒打一次，页面关闭时再补一次）。
func (s *Server) handleProgressSave(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req progressReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 id"})
		return
	}
	if len(req.ID) > 256 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "id 过长"})
		return
	}
	if req.Pos < 0 {
		req.Pos = 0
	}
	var rec *progress.Record
	var err error
	if req.Played {
		rec, err = s.prog.Played(u.ID, req.ID)
		if err == nil && req.Pos > 0 {
			rec, err = s.prog.Save(u.ID, req.ID, req.Pos, req.Dur)
		}
	} else {
		rec, err = s.prog.Save(u.ID, req.ID, req.Pos, req.Dur)
	}
	if err != nil {
		errJSON(w, http.StatusInternalServerError, err, "保存播放进度失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "record": rec})
}

// handleProgressGet 单曲进度（播放页打开时取一次，用于续播）。
func (s *Server) handleProgressGet(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	rec, found := s.prog.Get(u.ID, id)
	if !found {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "found": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "found": true, "record": rec})
}

func (s *Server) handleProgressClear(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.prog.Clear(u.ID, id); err != nil {
		errJSON(w, http.StatusInternalServerError, err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// atoiSafe 解析整数并夹在 [min,max]；解析失败返回 0。
func atoiSafe(s string, min, max int) int {
	n := 0
	neg := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
		if n > max*10 {
			break
		}
	}
	if neg {
		n = -n
	}
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n
}

// mediaDirs 返回配置里的共享曲库目录（拷贝一份，避免刚好被并发的配置写入改到）。
func (s *Server) mediaDirs() []string {
	if s.o.Cfg == nil {
		return nil
	}
	out := make([]string, len(s.o.Cfg.MediaDirs))
	copy(out, s.o.Cfg.MediaDirs)
	return out
}

// filterVisible 按当前账号的可见目录过滤曲库条目。
// 单人模式不做任何过滤（保持 v3.3.0 行为）。
func (s *Server) filterVisible(r *http.Request, items []media.Entry) []media.Entry {
	uid := s.userID(r)
	out := make([]media.Entry, 0, len(items))
	for _, e := range items {
		if s.visibleFor(uid, e) {
			out = append(out, e)
		}
	}
	return out
}

// ---------- Subsonic 专用密码（v3.4.2） ----------

type sonicReq struct {
	// Password 传空串 = 清除这把密码（客户端就只能用明文密码登录了）。
	Password string `json:"password"`
}

// handleSonicPassword 让用户给当前账号设一把 Subsonic 专用密码。
// 主密码是单向哈希，Subsonic 的 t+s 要求能算出 md5(password+salt)，
// 所以这把密码单独存（AES-GCM），跟主密码解耦。
func (s *Server) handleSonicPassword(w http.ResponseWriter, r *http.Request) {
	if s.users == nil || !s.users.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "未启用账号功能（单人模式下不需要密码）"})
		return
	}
	me := s.userFrom(r)
	if me == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先登录", "loginRequired": true})
		return
	}
	var req sonicReq
	if err := decodeBody(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体格式错误"})
		return
	}
	if err := s.users.SetSubsonic(me.ID, req.Password); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "hasPassword": s.users.HasSubsonic(me.ID), "username": me.Name,
		"hint": "客户端里用这个用户名 + 这把密码；开「令牌认证」也能过（t+s）",
	})
}
