// sonic.go 是「每个账号一把 Subsonic 专用密码」的存储层（v3.4.2）。
//
// 为什么需要它：Subsonic 的 t+s 认证要求服务端算 md5(password+salt)，
// 而主密码只存了 pbkdf2 单向哈希 —— 算不出来。硬要支持就得存明文，
// 那是拿主密码换兼容性，不干。
//
// 折中：单独给每个账号设一把「Subsonic 密码」，用 AES-256-GCM 加密后落盘，
// 密钥是缓存目录下一把独立随机 key（0600，不进 git、不进配置导出）。
// 泄露面被限制在「能读缓存目录的人」，而且随时可以在界面上换掉这把密码，
// 主密码完全不受影响。
package users

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrNoSonic 表示这个账号还没设 Subsonic 密码。
var ErrNoSonic = errors.New("这个账号还没设置 Subsonic 密码")

func (s *Store) keyPath() string { return filepath.Join(s.dir, "subsonic.key") }

// sonicKey 读取（必要时生成）AES 密钥。生成时用 0600 落盘。
func (s *Store) sonicKey() ([]byte, error) {
	if b, err := os.ReadFile(s.keyPath()); err == nil && len(b) == 32 {
		return b, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(s.keyPath(), key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Store) seal(plain string) (string, error) {
	key, err := s.sonicKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

func (s *Store) open(blob string) (string, error) {
	key, err := s.sonicKey()
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("密码块损坏")
	}
	nonce, body := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return "", errors.New("密码块解不开（换过机器或密钥被删了）")
	}
	return string(plain), nil
}

// SetSubsonic 设置（或清除，传空串）某个账号的 Subsonic 密码。
func (s *Store) SetSubsonic(userID, plain string) error {
	plain = strings.TrimSpace(plain)
	if plain != "" && len(plain) < 4 {
		return errors.New("Subsonic 密码至少 4 位")
	}
	var blob string
	if plain != "" {
		var err error
		if blob, err = s.seal(plain); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].ID == userID {
			s.users[i].Sonic = blob
			return s.saveUsersLocked()
		}
	}
	return ErrNoUser
}

// SubsonicPass 取出明文（只给认证用，绝不回给前端）。
func (s *Store) SubsonicPass(userID string) (string, error) {
	s.mu.RLock()
	blob := ""
	found := false
	for i := range s.users {
		if s.users[i].ID == userID {
			blob, found = s.users[i].Sonic, true
			break
		}
	}
	s.mu.RUnlock()
	if !found {
		return "", ErrNoUser
	}
	if blob == "" {
		return "", ErrNoSonic
	}
	return s.open(blob)
}

// HasSubsonic 表示这个账号配没配 Subsonic 密码（用于界面提示）。
func (s *Store) HasSubsonic(userID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.users {
		if s.users[i].ID == userID {
			return s.users[i].Sonic != ""
		}
	}
	return false
}

// VerifyToken 按 Subsonic 规范校验 t=md5(password+salt)。
func (s *Store) VerifyToken(name, token, salt string) (User, bool) {
	u, ok := s.ByName(name)
	if !ok || u.Disabled {
		return User{}, false
	}
	pass, err := s.SubsonicPass(u.ID)
	if err != nil {
		return User{}, false
	}
	sum := md5.Sum([]byte(pass + salt))
	want := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(want), []byte(strings.ToLower(strings.TrimSpace(token)))) == 1 {
		return u, true
	}
	return User{}, false
}

// SonicMac 只在测试里用：确认密文每次都不一样（随机 nonce）。
func (s *Store) SonicMac(blob string) string { return blob }
