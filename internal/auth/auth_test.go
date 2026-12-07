package auth

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"com.innershare.app/internal/config"
	"golang.org/x/crypto/bcrypt"
)

type memoryStore struct {
	mu       sync.Mutex
	username string
	hash     string
	ha1      string
}

func (m *memoryStore) Credentials() (string, string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.username, m.hash, m.ha1
}

func (m *memoryStore) SetCredentials(username, hash, ha1 string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.username, m.hash, m.ha1 = username, hash, ha1
	return nil
}

func TestSetPasswordHashesAndVerifies(t *testing.T) {
	store := &memoryStore{}
	auth := New(store)
	if err := auth.SetPassword("alice", "correct horse"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}

	username, hash, ha1 := store.Credentials()
	if username != "alice" {
		t.Fatalf("username = %q", username)
	}
	if hash == "correct horse" || strings.Contains(hash, "correct horse") {
		t.Fatal("存储中出现了明文密码")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("correct horse")); err != nil {
		t.Fatalf("bcrypt 哈希无法校验: %v", err)
	}
	if ha1 != DigestHA1("alice", "correct horse") {
		t.Fatalf("HA1 = %q, want %q", ha1, DigestHA1("alice", "correct horse"))
	}

	if !auth.VerifyPassword("alice", "correct horse") {
		t.Fatal("正确密码应通过校验")
	}
	if auth.VerifyPassword("alice", "wrong password") {
		t.Fatal("错误密码不应通过校验")
	}
	if auth.VerifyPassword("bob", "correct horse") {
		t.Fatal("错误用户名不应通过校验")
	}
	if !auth.HasPassword() {
		t.Fatal("HasPassword 应为 true")
	}
}

func TestDigestHA1KnownVector(t *testing.T) {
	const want = "f74a545359ad79cd621d65f696e74114"
	if got := DigestHA1("bob", "secret"); got != want {
		t.Fatalf("DigestHA1() = %q, want %q", got, want)
	}
}

func TestChangingUsernameRequiresNewPassword(t *testing.T) {
	store := &memoryStore{}
	auth := New(store)
	if err := auth.SetPassword("alice", "password-one"); err != nil {
		t.Fatal(err)
	}
	if err := auth.SetPassword("bob", "password-two"); err != nil {
		t.Fatal(err)
	}
	if auth.VerifyPassword("alice", "password-one") {
		t.Fatal("修改用户名后旧账号不应再通过校验")
	}
	if !auth.VerifyPassword("bob", "password-two") {
		t.Fatal("新账号应通过校验")
	}
	if auth.DigestHA1Current() != DigestHA1("bob", "password-two") {
		t.Fatal("HA1 未随用户名与密码更新")
	}
}

func TestPasswordTooShort(t *testing.T) {
	auth := New(&memoryStore{})
	if err := auth.SetPassword("alice", "1234567"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("7 位密码 error = %v, want ErrPasswordTooShort", err)
	}
}

func TestVerifyPasswordWithoutPasswordSet(t *testing.T) {
	auth := New(&memoryStore{})
	if auth.VerifyPassword("innershare", "12345678") {
		t.Fatal("未设置密码时不应通过任何密码")
	}
	if auth.HasPassword() {
		t.Fatal("HasPassword 应为 false")
	}
}

func TestLimiterLocksAfterTenFailures(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	store := &memoryStore{}
	auth := New(store)
	auth.limiter = newLimiter(func() time.Time { return now })
	if err := auth.SetPassword("alice", "password-ok"); err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 9; i++ {
		err := auth.Authenticate("192.168.1.10", "alice", "bad-password")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("第 %d 次失败 error = %v", i, err)
		}
		if locked, _ := auth.Locked("192.168.1.10"); locked {
			t.Fatalf("第 %d 次失败不应锁定", i)
		}
	}

	err := auth.Authenticate("192.168.1.10", "alice", "bad-password")
	var lockedErr *LockedError
	if !errors.As(err, &lockedErr) {
		t.Fatalf("第 10 次失败应返回 LockedError，实际 %v", err)
	}
	if lockedErr.Remaining != LockDuration {
		t.Fatalf("锁定时间 = %v, want %v", lockedErr.Remaining, LockDuration)
	}

	// 锁定期间即使密码正确也不能登录。
	if err := auth.Authenticate("192.168.1.10", "alice", "password-ok"); !errors.As(err, &lockedErr) {
		t.Fatalf("锁定期间 error = %v, want LockedError", err)
	}

	// 其他 IP 不受影响。
	if err := auth.Authenticate("192.168.1.11", "alice", "password-ok"); err != nil {
		t.Fatalf("其他 IP 登录失败: %v", err)
	}

	now = now.Add(LockDuration)
	if locked, _ := auth.Locked("192.168.1.10"); locked {
		t.Fatal("锁定应已结束")
	}
	if err := auth.Authenticate("192.168.1.10", "alice", "password-ok"); err != nil {
		t.Fatalf("锁定结束后登录失败: %v", err)
	}
}

func TestFailuresOutsideWindowDoNotAccumulate(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	auth := New(&memoryStore{})
	auth.limiter = newLimiter(func() time.Time { return now })
	if err := auth.SetPassword("alice", "password-ok"); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 9; i++ {
		auth.Authenticate("10.0.0.5", "alice", "bad")
	}
	// 超出 5 分钟窗口后，之前的失败计数失效。
	now = now.Add(FailureWindow + time.Second)
	for i := 0; i < 9; i++ {
		err := auth.Authenticate("10.0.0.5", "alice", "bad")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("窗口过期后第 %d 次 error = %v", i+1, err)
		}
	}
	// 第 10 次在窗口内，会锁定。
	if err := auth.Authenticate("10.0.0.5", "alice", "bad"); err == nil {
		t.Fatal("窗口内第 10 次失败应锁定")
	} else {
		var lockedErr *LockedError
		if !errors.As(err, &lockedErr) {
			t.Fatalf("error = %v, want LockedError", err)
		}
	}
}

func TestSuccessfulLoginResetsFailureCount(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	auth := New(&memoryStore{})
	auth.limiter = newLimiter(func() time.Time { return now })
	if err := auth.SetPassword("alice", "password-ok"); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 9; i++ {
		auth.Authenticate("10.0.0.6", "alice", "bad")
	}
	if err := auth.Authenticate("10.0.0.6", "alice", "password-ok"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 9; i++ {
		if err := auth.Authenticate("10.0.0.6", "alice", "bad"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("登录成功后计数未清零，第 %d 次 error = %v", i+1, err)
		}
	}
}

func TestCredentialsPersistThroughConfigStore(t *testing.T) {
	dir := t.TempDir()
	store, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	auth := New(store)
	if err := auth.SetPassword("alice", "persist-me-123"); err != nil {
		t.Fatal(err)
	}

	reopened, err := config.Open(filepath.Clean(dir))
	if err != nil {
		t.Fatal(err)
	}
	reopenedAuth := New(reopened)
	if !reopenedAuth.VerifyPassword("alice", "persist-me-123") {
		t.Fatal("重启后密码校验失败")
	}
	if reopenedAuth.VerifyPassword("alice", "wrong-password") {
		t.Fatal("重启后错误密码通过了校验")
	}
	if reopenedAuth.DigestHA1Current() != DigestHA1("alice", "persist-me-123") {
		t.Fatal("重启后 HA1 不正确")
	}
}
