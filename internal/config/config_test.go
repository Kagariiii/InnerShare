package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestOpenCreatesDefaults(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "InnerShare")
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	cfg := store.Snapshot()
	if _, err := uuid.Parse(cfg.DeviceID); err != nil {
		t.Fatalf("deviceId 不是合法 UUID: %q", cfg.DeviceID)
	}
	if cfg.DeviceName == "" {
		t.Fatal("deviceName 为空")
	}
	if cfg.Username != "innershare" {
		t.Fatalf("username = %q, want innershare", cfg.Username)
	}
	if cfg.PeerPort != 45200 {
		t.Fatalf("peerPort = %d, want 45200", cfg.PeerPort)
	}
	if cfg.Protocols.HTTP.Port != 45280 || cfg.Protocols.WebDAV.Port != 45281 || cfg.Protocols.SFTP.Port != 45222 {
		t.Fatalf("协议默认端口不正确: %+v", cfg.Protocols)
	}
	if cfg.Protocols.HTTP.Enabled || cfg.Protocols.WebDAV.Enabled || cfg.Protocols.SFTP.Enabled {
		t.Fatal("三个协议默认应全部关闭")
	}
	if !cfg.KeepAwake {
		t.Fatal("keepAwake 默认应为 true")
	}
	if !cfg.FloatingEnabled || cfg.FloatingPosition != FloatingTopCenter {
		t.Fatalf("悬浮窗默认设置不正确：enabled=%v position=%q", cfg.FloatingEnabled, cfg.FloatingPosition)
	}
	if !cfg.IgnoreDSStore {
		t.Fatal("ignoreDSStore 默认应为 true")
	}
	if cfg.ShareEnabled {
		t.Fatal("shareEnabled 默认应为 false")
	}
	if !strings.HasSuffix(cfg.DownloadDir, "Downloads") {
		t.Fatalf("downloadDir = %q, 应以 Downloads 结尾", cfg.DownloadDir)
	}
	if cfg.ManualPeers == nil || cfg.KnownPeers == nil {
		t.Fatal("manualPeers / knownPeers 不能为 nil")
	}

	path := filepath.Join(dir, "config.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("config.json 权限 = %o, want 600", info.Mode().Perm())
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Config
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("config.json 不是合法 JSON: %v", err)
	}
	if strings.Contains(string(data), "password\"") && strings.Contains(string(data), "sharedemo") {
		t.Fatal("配置中出现了疑似明文密码")
	}
}

func TestOpenOldConfigDefaultsFloatingSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"deviceId":"old-device","deviceName":"旧设备","username":"innershare"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open() 旧配置失败：%v", err)
	}
	cfg := store.Snapshot()
	if !cfg.FloatingEnabled {
		t.Fatal("旧配置缺少 floatingEnabled 时应默认为开启")
	}
	if cfg.FloatingPosition != FloatingTopCenter {
		t.Fatalf("旧配置 floatingPosition = %q, want %q", cfg.FloatingPosition, FloatingTopCenter)
	}

	if err := store.Update(func(cfg *Config) error {
		cfg.FloatingEnabled = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Snapshot().FloatingEnabled {
		t.Fatal("显式保存的关闭状态不应被默认值覆盖")
	}
}

func TestOpenOldConfigDefaultsIgnoreDSStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"deviceId":"old-device","deviceName":"旧设备","username":"innershare","floatingEnabled":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open() 旧配置失败：%v", err)
	}
	if !store.Snapshot().IgnoreDSStore {
		t.Fatal("旧配置缺少 ignoreDSStore 时应默认为开启")
	}
	if err := store.Update(func(cfg *Config) error {
		cfg.IgnoreDSStore = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Snapshot().IgnoreDSStore {
		t.Fatal("显式保存的关闭状态不应被默认值覆盖")
	}
}

func TestUpdatePersistsAndKeepsDeviceID(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	originalID := store.Snapshot().DeviceID

	err = store.Update(func(cfg *Config) error {
		cfg.DeviceName = "书房电脑"
		cfg.SharePath = "/tmp/share"
		cfg.ShareEnabled = true
		cfg.Username = "alice"
		cfg.PasswordBcrypt = "$2a$10$example"
		cfg.WebDAVDigestHA1 = "abc"
		cfg.Protocols.HTTP = Protocol{Enabled: true, Port: 47000}
		cfg.KeepAwake = false
		cfg.AutoStart = true
		return nil
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := reopened.Snapshot()
	if cfg.DeviceID != originalID {
		t.Fatalf("deviceId 改变: %q -> %q", originalID, cfg.DeviceID)
	}
	if cfg.DeviceName != "书房电脑" || cfg.Username != "alice" {
		t.Fatalf("基本字段未保存: %+v", cfg)
	}
	if !cfg.ShareEnabled || cfg.PasswordBcrypt != "$2a$10$example" || cfg.WebDAVDigestHA1 != "abc" {
		t.Fatalf("共享字段未保存: %+v", cfg)
	}
	if !cfg.Protocols.HTTP.Enabled || cfg.Protocols.HTTP.Port != 47000 {
		t.Fatalf("协议字段未保存: %+v", cfg.Protocols)
	}
	if cfg.KeepAwake || !cfg.AutoStart {
		t.Fatalf("设置开关未保存: keepAwake=%v autoStart=%v", cfg.KeepAwake, cfg.AutoStart)
	}
}

func TestCorruptConfigIsBackedUpAndWarnedOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("{ 这不是 JSON"), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := Open(dir)
	if err != nil {
		t.Fatalf("损坏配置不应阻止启动: %v", err)
	}
	warning := store.TakeWarning()
	if warning == "" {
		t.Fatal("应返回一次性损坏提示")
	}
	if !strings.Contains(warning, "config.broken-") {
		t.Fatalf("提示中应包含备份文件名: %q", warning)
	}
	if second := store.TakeWarning(); second != "" {
		t.Fatalf("提示只应出现一次，第二次得到 %q", second)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var backup string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "config.broken-") && strings.HasSuffix(entry.Name(), ".json") {
			backup = filepath.Join(dir, entry.Name())
		}
	}
	if backup == "" {
		t.Fatal("未找到备份文件")
	}
	backupData, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(backupData) != "{ 这不是 JSON" {
		t.Fatalf("备份内容被改变: %q", backupData)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("应写入新的默认配置: %v", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("新配置不是合法 JSON: %v", err)
	}
	if cfg.DeviceID == "" {
		t.Fatal("新配置缺少 deviceId")
	}
}

func TestUpdateFailureKeepsMemoryUnchanged(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	before := store.Snapshot()
	err = store.Update(func(cfg *Config) error {
		cfg.DeviceName = "不会保存"
		return os.ErrPermission
	})
	if err == nil {
		t.Fatal("预期 Update 返回错误")
	}
	if got := store.Snapshot().DeviceName; got != before.DeviceName {
		t.Fatalf("失败后内存配置被修改: %q", got)
	}
}

func TestNoTemporaryFilesLeftBehind(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp") {
			t.Fatalf("保存后残留临时文件: %s", entry.Name())
		}
	}
}
