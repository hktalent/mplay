// Package users 是「简单注册 + 多用户」的唯一数据源（v3.4.0）。
//
// 取舍：
//   - 不引第三方库、不引数据库，两个 JSON 文件跟着缓存目录走（users.json /
//     sessions.json），备份或迁移只要搬一个目录；
//   - 密码用 PBKDF2-HMAC-SHA256（stdlib 就有），只存 hash，不存明文；
//   - 会话是服务端签发的随机 token，落到 Cookie 里，重启后仍有效（不用重新登录）；
//   - **零个账号 = 单人模式**，所有既有行为（开着门听歌、本机直连可写）完全不变；
//     一旦注册了第一个账号才进入多用户模式。
//
// 多用户模式下的语义：
//   - 曲库读接口仍然开放（同一个屋檐下听歌不需要账号）；
//   - 写接口要求登录会话，或本机直连，或访问令牌（三选一，保留原来的语义）；
//   - 收藏 / 列表 / 续播 / 「我的目录」按账号隔离；
//   - 配置里的 mediaDirs 是「共享曲库」，人人可见；每个账号可以再加自己的私有目录。
package users

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	iterations = 120000
	keyBits    = 32
	// SessionTTL 是会话的最长寿命；每次使用会刷新 LastSeen，超时自动失效。
	SessionTTL = 45 * 24 * time.Hour
)

// 常见错误，HTTP 层直接映射成 400/401/409。
var (
	ErrNoUser     = errors.New("账号不存在")
	ErrBadPass    = errors.New("密码不正确")
	ErrExists     = errors.New("这个用户名已经被用了")
	ErrBadName    = errors.New("用户名需要 2-32 个字符，只能包含字母、数字、下划线、点和短横线")
	ErrBadPassLen = errors.New("密码至少 6 位")
	ErrDisabled   = errors.New("这个账号已被停用")
	ErrNoSession  = errors.New("没有有效的登录状态")
	ErrLastAdmin  = errors.New("不能删除或降级最后一个管理员")
)

// User 是一个账号。
type User struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"` // 登录名（唯一，不区分大小写）
	Display  string   `json:"display,omitempty"`
	Hash     string   `json:"hash"` // pbkdf2-sha256$iter$salt$key，绝不返回给前端
	Admin    bool     `json:"admin,omitempty"`
	Roots    []string `json:"roots,omitempty"` // 私有媒体目录，只有本人可见
	Created  int64    `json:"createdAt"`
	LastSeen int64    `json:"lastLogin,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
	// Sonic 是 Subsonic 专用密码的 AES-GCM 密文（v3.4.2），空表示未设置。
	// 它和 Hash 是两把锁：这把只用来满足 Subsonic 客户端的 t+s 认证。
	Sonic string `json:"sonic,omitempty"`
}

// Session 是一次登录。
type Session struct {
	Token    string `json:"token"`
	UserID   string `json:"userId"`
	Created  int64  `json:"createdAt"`
	LastSeen int64  `json:"lastSeen"`
	UA       string `json:"ua,omitempty"`
}

type userFile struct {
	Users []User `json:"users"`
}

type sessionFile struct {
	Sessions []Session `json:"sessions"`
}

// Store 是账号与会话集合。零值不可用，请用 New。
type Store struct {
	mu       sync.RWMutex
	dir      string
	users    []User
	sessions []Session
}

// New 打开（或初始化）dir 下的 users.json / sessions.json。
func New(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("没有缓存目录，无法保存账号")
	}
	s := &Store{dir: dir}
	if err := s.load(); err != nil {
		return nil, err
	}
	// 顺手清掉过期会话，免得文件越滚越大。
	s.pruneSessionsLocked()
	return s, nil
}

func (s *Store) usersPath() string    { return filepath.Join(s.dir, "users.json") }
func (s *Store) sessionsPath() string { return filepath.Join(s.dir, "sessions.json") }

func (s *Store) load() error {
	if b, err := os.ReadFile(s.usersPath()); err == nil {
		var f userFile
		if err := json.Unmarshal(b, &f); err == nil {
			for i := range f.Users {
				if f.Users[i].Roots == nil {
					f.Users[i].Roots = []string{}
				}
			}
			s.users = f.Users
		} else {
			_ = os.WriteFile(s.usersPath()+".broken", b, 0o600)
		}
	}
	if b, err := os.ReadFile(s.sessionsPath()); err == nil {
		var f sessionFile
		if err := json.Unmarshal(b, &f); err == nil {
			s.sessions = f.Sessions
		} else {
			_ = os.WriteFile(s.sessionsPath()+".broken", b, 0o600)
		}
	}
	return nil
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".users-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_ = tmp.Chmod(0o600) // 里面有密码 hash，只给本进程读
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

func (s *Store) saveUsersLocked() error {
	return writeJSONAtomic(s.usersPath(), userFile{Users: s.users})
}

func (s *Store) saveSessionsLocked() error {
	return writeJSONAtomic(s.sessionsPath(), sessionFile{Sessions: s.sessions})
}

// Enabled 表示是否已进入多用户模式（至少一个账号）。
func (s *Store) Enabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.users) > 0
}

// Count 返回账号数。
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.users)
}

// ValidateName 校验登录名。
func ValidateName(name string) error {
	name = strings.TrimSpace(name)
	if n := len([]rune(name)); n < 2 || n > 32 {
		return ErrBadName
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.':
		case r > 0x7f: // 允许中文名，局域网家庭场景更自然
		default:
			return ErrBadName
		}
	}
	return nil
}

func hashPassword(pass string) (string, error) {
	if len([]rune(pass)) < 6 {
		return "", ErrBadPassLen
	}
	// 密码上限：PBKDF2 对超长输入本来也安全，这里只是防止有人塞 1MB 字符串。
	if len(pass) > 512 {
		pass = pass[:512]
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pass, salt, iterations, keyBits)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyPassword(hash, pass string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[1], "%d", &iter); err != nil || iter <= 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	if len(pass) > 512 {
		pass = pass[:512]
	}
	got, err := pbkdf2.Key(sha256.New, pass, salt, iter, len(want))
	if err != nil || len(got) != len(want) {
		return false
	}
	// 定长比较，避免时序侧信道。
	var diff byte
	for i := range got {
		diff |= got[i] ^ want[i]
	}
	return diff == 0
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "u-" + hex.EncodeToString(b)
}

func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Public 是给 HTTP 层用的账号视图（不含 hash）。
type Public struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Display  string   `json:"display,omitempty"`
	Admin    bool     `json:"admin"`
	Roots    []string `json:"roots"`
	Created  int64    `json:"createdAt"`
	LastSeen int64    `json:"lastLogin,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

// View 返回给 HTTP 层的账号视图。
func (u User) View() Public {
	roots := make([]string, len(u.Roots))
	copy(roots, u.Roots)
	return Public{ID: u.ID, Name: u.Name, Display: u.Display, Admin: u.Admin,
		Roots: roots, Created: u.Created, LastSeen: u.LastSeen, Disabled: u.Disabled}
}

// Register 创建账号。第一个注册的人自动成为管理员。
func (s *Store) Register(name, pass string) (User, Session, error) {
	name = strings.TrimSpace(name)
	if err := ValidateName(name); err != nil {
		return User{}, Session{}, err
	}
	hash, err := hashPassword(pass)
	if err != nil {
		return User{}, Session{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.users {
		if strings.EqualFold(u.Name, name) {
			return User{}, Session{}, ErrExists
		}
	}
	u := User{
		ID: newID(), Name: name, Hash: hash,
		Admin:   len(s.users) == 0, // 第一个注册的人就是管理员
		Roots:   []string{},
		Created: time.Now().Unix(), LastSeen: time.Now().Unix(),
	}
	s.users = append(s.users, u)
	if err := s.saveUsersLocked(); err != nil {
		s.users = s.users[:len(s.users)-1]
		return User{}, Session{}, err
	}
	sess, err := s.newSessionLocked(u.ID, "")
	if err != nil {
		return User{}, Session{}, err
	}
	_ = s.saveSessionsLocked()
	return u, sess, nil
}

func (s *Store) newSessionLocked(userID, ua string) (Session, error) {
	now := time.Now().Unix()
	ss := Session{Token: newToken(), UserID: userID, Created: now, LastSeen: now, UA: ua}
	s.sessions = append(s.sessions, ss)
	return ss, nil
}

func (s *Store) pruneSessionsLocked() {
	cut := time.Now().Add(-SessionTTL).Unix()
	kept := s.sessions[:0]
	for _, ss := range s.sessions {
		if ss.LastSeen >= cut {
			kept = append(kept, ss)
		}
	}
	s.sessions = kept
}

// Login 校验密码并签发会话。
func (s *Store) Login(name, pass, ua string) (Session, User, error) {
	name = strings.TrimSpace(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.users {
		if strings.EqualFold(s.users[i].Name, name) {
			idx = i
			break
		}
	}
	if idx < 0 {
		// 故意不区分「没这个账号」和「密码错」，避免被拿来枚举账号。
		return Session{}, User{}, ErrBadPass
	}
	u := &s.users[idx]
	if u.Disabled {
		return Session{}, User{}, ErrDisabled
	}
	if !verifyPassword(u.Hash, pass) {
		return Session{}, User{}, ErrBadPass
	}
	u.LastSeen = time.Now().Unix()
	sess, err := s.newSessionLocked(u.ID, ua)
	if err != nil {
		return Session{}, User{}, err
	}
	s.pruneSessionsLocked()
	_ = s.saveUsersLocked()
	_ = s.saveSessionsLocked()
	return sess, *u, nil
}

// Verify 只校验用户名/密码，不建立会话（v3.4.1）。
// OpenSubsonic 兼容层用它做基本认证：客户端每次请求都带账号密码，
// 走一遍会话轮换既浪费又会把 sessions.json 撑大。
func (s *Store) Verify(name, pass string) (User, bool) {
	name = strings.TrimSpace(name)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.users {
		if !strings.EqualFold(s.users[i].Name, name) {
			continue
		}
		u := s.users[i]
		if u.Disabled {
			return User{}, false
		}
		if !verifyPassword(u.Hash, pass) {
			return User{}, false
		}
		return u, true
	}
	return User{}, false
}

// ByName 按登录名（不区分大小写）取账号，供兼容层把 u= 映射到 uid。
func (s *Store) ByName(name string) (User, bool) {
	name = strings.TrimSpace(name)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.users {
		if strings.EqualFold(s.users[i].Name, name) {
			return s.users[i], !s.users[i].Disabled
		}
	}
	return User{}, false
}

// SessionUser 用 token 换账号，并刷新 LastSeen。
func (s *Store) SessionUser(token string) (User, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return User{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := time.Now().Add(-SessionTTL).Unix()
	for i := range s.sessions {
		if s.sessions[i].Token != token {
			continue
		}
		if s.sessions[i].LastSeen < cut {
			return User{}, false
		}
		uid := s.sessions[i].UserID
		for j := range s.users {
			if s.users[j].ID == uid {
				if s.users[j].Disabled {
					return User{}, false
				}
				now := time.Now().Unix()
				s.sessions[i].LastSeen = now
				s.users[j].LastSeen = now
				_ = s.saveSessionsLocked()
				_ = s.saveUsersLocked()
				return s.users[j], true
			}
		}
		return User{}, false
	}
	return User{}, false
}

// Logout 删掉一个会话。
func (s *Store) Logout(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.sessions {
		if s.sessions[i].Token == token {
			s.sessions = append(s.sessions[:i], s.sessions[i+1:]...)
			return s.saveSessionsLocked()
		}
	}
	return ErrNoSession
}

// LogoutUser 踢掉某个账号的全部会话（改密码后调用）。
func (s *Store) LogoutUser(userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.sessions[:0]
	for _, ss := range s.sessions {
		if ss.UserID != userID {
			kept = append(kept, ss)
		}
	}
	s.sessions = kept
	return s.saveSessionsLocked()
}

// List 返回全部账号（不含密码 hash），按创建时间正序。
func (s *Store) List() []Public {
	s.mu.RLock()
	out := make([]Public, 0, len(s.users))
	for _, u := range s.users {
		out = append(out, u.View())
	}
	s.mu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created < out[j].Created })
	return out
}

// Get 按 id 取账号。
func (s *Store) Get(id string) (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.ID == id {
			return u, true
		}
	}
	return User{}, false
}

// Roots 返回某账号的私有目录副本。
func (s *Store) Roots(userID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.ID == userID {
			out := make([]string, len(u.Roots))
			copy(out, u.Roots)
			return out
		}
	}
	return nil
}

// AddRoot 给账号加一个私有目录；重复或空路径返回错误。
func (s *Store) AddRoot(userID, dir string) ([]string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("目录不能为空")
	}
	if st, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("目录不可用: %w", err)
	} else if st.IsDir() == false {
		return nil, errors.New("这不是一个目录")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].ID != userID {
			continue
		}
		for _, r := range s.users[i].Roots {
			if samePath(r, dir) {
				return s.users[i].Roots, nil
			}
		}
		s.users[i].Roots = append(s.users[i].Roots, filepath.Clean(dir))
		if err := s.saveUsersLocked(); err != nil {
			s.users[i].Roots = s.users[i].Roots[:len(s.users[i].Roots)-1]
			return nil, err
		}
		out := make([]string, len(s.users[i].Roots))
		copy(out, s.users[i].Roots)
		return out, nil
	}
	return nil, ErrNoUser
}

// RemoveRoot 删掉账号的一个私有目录。
func (s *Store) RemoveRoot(userID, dir string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].ID != userID {
			continue
		}
		kept := s.users[i].Roots[:0]
		for _, r := range s.users[i].Roots {
			if !samePath(r, dir) {
				kept = append(kept, r)
			}
		}
		s.users[i].Roots = kept
		if err := s.saveUsersLocked(); err != nil {
			return nil, err
		}
		out := make([]string, len(kept))
		copy(out, kept)
		return out, nil
	}
	return nil, ErrNoUser
}

// AllRoots 返回所有账号私有目录的并集，给曲库扫描用。
func (s *Store) AllRoots() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	out := make([]string, 0, 16)
	for _, u := range s.users {
		for _, r := range u.Roots {
			k := strings.ToLower(filepath.Clean(r))
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, r)
		}
	}
	return out
}

// SetPassword 改密码（本人或管理员）。
func (s *Store) SetPassword(userID, pass string) error {
	hash, err := hashPassword(pass)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].ID != userID {
			continue
		}
		s.users[i].Hash = hash
		if err := s.saveUsersLocked(); err != nil {
			return err
		}
		return nil
	}
	return ErrNoUser
}

// SetDisplay 改「显示名」。
func (s *Store) SetDisplay(userID, display string) (User, error) {
	display = strings.TrimSpace(display)
	if len([]rune(display)) > 32 {
		display = string([]rune(display)[:32])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].ID != userID {
			continue
		}
		s.users[i].Display = display
		if err := s.saveUsersLocked(); err != nil {
			return User{}, err
		}
		return s.users[i], nil
	}
	return User{}, ErrNoUser
}

// SetDisabled 停用/启用账号（管理员操作）。
func (s *Store) SetDisabled(userID string, disabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if disabled {
		admins := 0
		for _, u := range s.users {
			if u.Admin && !u.Disabled {
				admins++
			}
		}
		if admins <= 1 {
			if u, ok := findUser(s.users, userID); ok && u.Admin {
				return ErrLastAdmin
			}
		}
	}
	for i := range s.users {
		if s.users[i].ID != userID {
			continue
		}
		s.users[i].Disabled = disabled
		if err := s.saveUsersLocked(); err != nil {
			return err
		}
		if disabled {
			return s.logoutUserLocked(userID)
		}
		return nil
	}
	return ErrNoUser
}

func (s *Store) logoutUserLocked(userID string) error {
	kept := s.sessions[:0]
	for _, ss := range s.sessions {
		if ss.UserID != userID {
			kept = append(kept, ss)
		}
	}
	s.sessions = kept
	return s.saveSessionsLocked()
}

// Delete 删除账号（连带会话）。
func (s *Store) Delete(userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.users {
		if s.users[i].ID == userID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrNoUser
	}
	admins := 0
	for _, u := range s.users {
		if u.Admin && !u.Disabled {
			admins++
		}
	}
	if s.users[idx].Admin && admins <= 1 {
		return ErrLastAdmin
	}
	s.users = append(s.users[:idx], s.users[idx+1:]...)
	if err := s.saveUsersLocked(); err != nil {
		return err
	}
	return s.logoutUserLocked(userID)
}

// FirstAdmin 返回第一个管理员（用于把历史收藏/列表归属过去）。
func (s *Store) FirstAdmin() (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.Admin {
			return u, true
		}
	}
	return User{}, false
}

// FirstUser 返回最早创建的账号。
func (s *Store) FirstUser() (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.users) == 0 {
		return User{}, false
	}
	return s.users[0], true
}

func findUser(list []User, id string) (User, bool) {
	for _, u := range list {
		if u.ID == id {
			return u, true
		}
	}
	return User{}, false
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	// macOS/Windows 大小写不敏感，统一小写比较；Linux 上这样比较也不会误判
	// （同一台机器里大小写不同的两个真实目录极少见）。
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
