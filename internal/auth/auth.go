// Package auth 负责共享密码的哈希、校验与登录失败锁定。
//
// 密码只保存两种派生值：
//   - bcrypt 哈希，供设备通道、HTTP 与 SFTP 使用；
//   - WebDAV Digest 认证需要的 HA1 = MD5(用户名:InnerShare:密码)。
//
// 明文密码不会写入配置、日志或任何持久化文件。
//
// 登录失败锁定规则：同一 IP 在 5 分钟内连续失败 10 次，锁定该 IP 10 分钟。
// 三个协议与设备通道共用同一个 Auth 实例，因此计数也是共用的。
package auth

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// DigestRealm 是 WebDAV Digest 认证使用的 realm，必须与 WebDAV 服务保持一致。
const DigestRealm = "InnerShare"

// 锁定策略参数。
const (
	FailureWindow = 5 * time.Minute
	FailureLimit  = 10
	LockDuration  = 10 * time.Minute
)

// ErrInvalidCredentials 表示用户名或密码错误。
var ErrInvalidCredentials = errors.New("用户名或密码错误")

// ErrPasswordTooShort 表示密码不足 8 位。
var ErrPasswordTooShort = errors.New("密码至少需要 8 位")

// ErrPasswordNotSet 表示尚未设置访问密码。
var ErrPasswordNotSet = errors.New("尚未设置访问密码")

// LockedError 表示来源 IP 因失败次数过多被暂时锁定。
type LockedError struct {
	Remaining time.Duration
}

func (e *LockedError) Error() string {
	minutes := int(e.Remaining.Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	return fmt.Sprintf("尝试次数过多，请 %d 分钟后再试", minutes)
}

// CredentialStore 是 Auth 需要的凭据读写接口，由 config.Store 实现。
type CredentialStore interface {
	Credentials() (username, bcryptHash, digestHA1 string)
	SetCredentials(username, bcryptHash, digestHA1 string) error
}

// Auth 提供密码设置、校验与失败锁定。
type Auth struct {
	store   CredentialStore
	limiter *limiter
}

// New 创建 Auth。store 通常传入 *config.Store。
func New(store CredentialStore) *Auth {
	return &Auth{store: store, limiter: newLimiter(time.Now)}
}

// DigestHA1 计算 WebDAV Digest 认证所需的 HA1。
func DigestHA1(username, password string) string {
	sum := md5.Sum([]byte(username + ":" + DigestRealm + ":" + password))
	return hex.EncodeToString(sum[:])
}

// HashPassword 生成 bcrypt 哈希与 HA1，不修改任何存储。
func HashPassword(username, password string) (bcryptHash, digestHA1 string, err error) {
	if len([]rune(password)) < 8 {
		return "", "", ErrPasswordTooShort
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", "", fmt.Errorf("无法生成密码哈希：%w", err)
	}
	return string(hash), DigestHA1(username, password), nil
}

// SetPassword 设置用户名与密码，并立即保存。
// 修改用户名时必须同时提供新密码，因为 HA1 依赖用户名。
func (a *Auth) SetPassword(username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("用户名不能为空")
	}
	hash, ha1, err := HashPassword(username, password)
	if err != nil {
		return err
	}
	return a.store.SetCredentials(username, hash, ha1)
}

// VerifyPassword 校验用户名和明文密码。用户名必须同时匹配。
func (a *Auth) VerifyPassword(username, password string) bool {
	currentUsername, hash, _ := a.store.Credentials()
	if hash == "" {
		// 未设置密码时执行一次无意义的比较，避免通过响应时间判断是否有密码。
		_ = bcrypt.CompareHashAndPassword([]byte(dummyHash), []byte(password))
		return false
	}
	if username != currentUsername {
		_ = bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// Authenticate 执行一次完整的登录校验，并更新失败锁定计数。
// 所有协议都应调用这个方法，而不是直接调用 VerifyPassword。
func (a *Auth) Authenticate(ip, username, password string) error {
	if locked, remaining := a.Locked(ip); locked {
		return &LockedError{Remaining: remaining}
	}
	if !a.VerifyPassword(username, password) {
		if nowLocked, remaining := a.recordFailure(ip); nowLocked {
			return &LockedError{Remaining: remaining}
		}
		return ErrInvalidCredentials
	}
	a.limiter.success(ip)
	return nil
}

// Locked 报告某个 IP 是否处于锁定期。
func (a *Auth) Locked(ip string) (bool, time.Duration) {
	return a.limiter.locked(ip)
}

// RecordFailure 记录一次失败但不做密码校验，供协议层在自定义流程中使用。
// 返回是否因此进入锁定状态以及剩余锁定时间。
func (a *Auth) RecordFailure(ip string) (bool, time.Duration) {
	return a.recordFailure(ip)
}

func (a *Auth) recordFailure(ip string) (bool, time.Duration) {
	return a.limiter.failure(ip)
}

// RecordSuccess 清除某个 IP 的失败计数。
func (a *Auth) RecordSuccess(ip string) {
	a.limiter.success(ip)
}

// HasPassword 报告是否已经设置访问密码。
func (a *Auth) HasPassword() bool {
	_, hash, _ := a.store.Credentials()
	return hash != ""
}

// Username 返回当前共享用户名。
func (a *Auth) Username() string {
	username, _, _ := a.store.Credentials()
	return username
}

// DigestHA1Current 返回当前配置中的 HA1（可能为空）。
func (a *Auth) DigestHA1Current() string {
	_, _, ha1 := a.store.Credentials()
	return ha1
}

// dummyHash 是一个合法的 bcrypt 哈希，用于未设置密码时消耗相近的校验时间。
const dummyHash = "$2a$10$7EqJtq98hPqEX7fNZaFWoO6u9Q7w9v9u1sQm0Q8mH9wKk8xkZ8m8u"

// limiter 是进程内、按 IP 的失败计数器。
type limiter struct {
	mu        sync.Mutex
	now       func() time.Time
	entries   map[string]*limiterEntry
	lastSweep time.Time
}

type limiterEntry struct {
	failures    []time.Time
	lockedUntil time.Time
}

func newLimiter(now func() time.Time) *limiter {
	if now == nil {
		now = time.Now
	}
	return &limiter{now: now, entries: make(map[string]*limiterEntry), lastSweep: now()}
}

func (l *limiter) locked(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if ip == "" {
		ip = "unknown"
	}
	now := l.now()
	entry := l.entries[ip]
	if entry == nil {
		return false, 0
	}
	if entry.lockedUntil.IsZero() {
		return false, 0
	}
	if now.Before(entry.lockedUntil) {
		return true, entry.lockedUntil.Sub(now)
	}
	// 锁定期已结束，彻底清除该 IP 的状态。
	delete(l.entries, ip)
	return false, 0
}

func (l *limiter) failure(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if ip == "" {
		ip = "unknown"
	}
	now := l.now()
	l.sweepLocked(now)

	entry := l.entries[ip]
	if entry == nil {
		entry = &limiterEntry{}
		l.entries[ip] = entry
	}
	if !entry.lockedUntil.IsZero() {
		if now.Before(entry.lockedUntil) {
			return true, entry.lockedUntil.Sub(now)
		}
		entry.lockedUntil = time.Time{}
		entry.failures = nil
	}

	// 只保留最近 5 分钟内的失败记录。
	cutoff := now.Add(-FailureWindow)
	kept := entry.failures[:0]
	for _, failedAt := range entry.failures {
		if failedAt.After(cutoff) {
			kept = append(kept, failedAt)
		}
	}
	entry.failures = append(kept, now)

	if len(entry.failures) >= FailureLimit {
		entry.lockedUntil = now.Add(LockDuration)
		entry.failures = nil
		return true, LockDuration
	}
	return false, 0
}

func (l *limiter) success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ip == "" {
		ip = "unknown"
	}
	delete(l.entries, ip)
}

// sweepLocked 定期清理长期没有任何活动的 IP，避免内存无限增长。
func (l *limiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < FailureWindow {
		return
	}
	l.lastSweep = now
	for ip, entry := range l.entries {
		if !entry.lockedUntil.IsZero() && now.Before(entry.lockedUntil) {
			continue
		}
		active := false
		for _, failedAt := range entry.failures {
			if failedAt.After(now.Add(-FailureWindow)) {
				active = true
				break
			}
		}
		if !active {
			delete(l.entries, ip)
		}
	}
}
