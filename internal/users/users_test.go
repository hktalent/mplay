package users

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegisterLoginAndPersist(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Enabled() {
		t.Fatal("空仓库不该是多用户模式")
	}
	u, sess, err := s.Register("alice", "secret123")
	if err != nil {
		t.Fatal(err)
	}
	if !u.Admin {
		t.Fatal("第一个注册的账号应该是管理员")
	}
	if sess.Token == "" {
		t.Fatal("注册后应该直接签发会话")
	}

	// 重开一遍：账号和会话都还在（重启不用重新登录）
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s2.Enabled() {
		t.Fatal("有账号之后应该进入多用户模式")
	}
	if _, ok := s2.SessionUser(sess.Token); !ok {
		t.Fatal("重启后会话应该仍然有效")
	}

	if _, _, err := s2.Login("alice", "wrong", "test"); err == nil {
		t.Fatal("错密码不该登录成功")
	}
	if _, _, err := s2.Login("ALICE", "secret123", "test"); err != nil {
		t.Fatalf("用户名应该不区分大小写: %v", err)
	}
}

func TestDuplicateName(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Register("bob", "123456"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Register("Bob", "123456"); err == nil {
		t.Fatal("同名（忽略大小写）应该被拒绝")
	}
	if _, _, err := s.Register("c", "123456"); err == nil {
		t.Fatal("太短的用户名应该被拒绝")
	}
	if _, _, err := s.Register("carol", "123"); err == nil {
		t.Fatal("太短的密码应该被拒绝")
	}
}

func TestPasswordNotStoredInPlaintext(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Register("dave", "hunter2hunter2"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "users.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 {
		t.Fatal("users.json 应该被写出来")
	}
	for _, bad := range []string{"hunter2hunter2", `"password"`} {
		if contains(string(b), bad) {
			t.Fatalf("文件里不该出现明文密码: %s", bad)
		}
	}
	if !contains(string(b), "pbkdf2-sha256") {
		t.Fatal("应该是 PBKDF2 哈希")
	}
}

func TestRootsAndDelete(t *testing.T) {
	dir := t.TempDir()
	media := filepath.Join(dir, "music")
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	u, _, err := s.Register("eve", "123456")
	if err != nil {
		t.Fatal(err)
	}
	roots, err := s.AddRoot(u.ID, media)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 {
		t.Fatalf("应该有 1 个私有目录，得到 %v", roots)
	}
	// 重复添加不该出现两条
	roots, err = s.AddRoot(u.ID, media+string(os.PathSeparator))
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 {
		t.Fatalf("重复添加应该去重: %v", roots)
	}
	if got := len(s.AllRoots()); got != 1 {
		t.Fatalf("AllRoots 应该是 1，得到 %d", got)
	}
	if _, err := s.AddRoot(u.ID, filepath.Join(dir, "missing")); err == nil {
		t.Fatal("不存在的目录应该拒绝")
	}
	// 最后一个管理员不能删
	if err := s.Delete(u.ID); err == nil {
		t.Fatal("不能删除最后一个管理员")
	}
	_, sess2, err := s.Register("frank", "123456")
	if err != nil {
		t.Fatal(err)
	}
	if ok := s.SetDisabled(u.ID, true); ok == nil {
		t.Fatal("停用唯一管理员应该被拒绝")
	}
	_ = sess2
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
