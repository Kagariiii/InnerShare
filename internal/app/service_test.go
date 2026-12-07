package app

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/buildinfo"
	"com.innershare.app/internal/config"
	"com.innershare.app/internal/protocols"
)

func validShareInput(sharePath string) ShareSettingsInput {
	return ShareSettingsInput{
		DeviceName:   "书房电脑",
		SharePath:    sharePath,
		ShareEnabled: false,
		Username:     "innershare",
		Password:     "password123",
		PeerPort:     45200,
		HTTP:         ProtocolInput{Enabled: true, Port: 45280},
		WebDAV:       ProtocolInput{Enabled: true, Port: 45281},
		SFTP:         ProtocolInput{Enabled: false, Port: 45222},
	}
}

func newTestService(t *testing.T) (*Service, *config.Store) {
	t.Helper()
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(store, auth.New(store), nil)
	// 测试使用假实现，避免修改真实 LaunchAgents/注册表或启动 caffeinate。
	service.keepAwake = &fakeKeepAwake{}
	service.autoStartEnabled = func() (bool, error) { return false, nil }
	service.autoStartSet = func(bool) error { return nil }
	service.autoStartSync = func() (bool, bool, error) { return false, false, nil }
	return service, store
}

type fakeKeepAwake struct {
	mu      sync.Mutex
	enabled bool
	closed  bool
}

func (f *fakeKeepAwake) SetEnabled(enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabled = enabled
	return nil
}

func (f *fakeKeepAwake) Enabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled
}

func (f *fakeKeepAwake) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	f.enabled = false
	return nil
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	return port
}

func TestSaveSettingsAppliesAutoStart(t *testing.T) {
	service, store := newTestService(t)
	enabled := false
	calls := 0
	service.autoStartEnabled = func() (bool, error) { return enabled, nil }
	service.autoStartSet = func(value bool) error {
		calls++
		enabled = value
		return nil
	}

	downloadDir := t.TempDir()
	view, err := service.SaveSettings(SettingsInput{AutoStart: true, KeepAwake: true, DownloadDir: downloadDir})
	if err != nil {
		t.Fatalf("保存设置失败：%v", err)
	}
	if !enabled || !view.AutoStart {
		t.Fatalf("开机自启应写入系统并显示为开启：enabled=%v view=%v", enabled, view.AutoStart)
	}
	if calls != 1 {
		t.Fatalf("应调用一次系统启动项写入：%d", calls)
	}
	if buildinfo.Development() && view.Warning == "" {
		t.Fatal("开发模式下开启自启动应提示用户")
	}
	if store.Snapshot().AutoStart != true {
		t.Fatal("配置中的 autoStart 应同步为系统真实状态")
	}

	view, err = service.SaveSettings(SettingsInput{AutoStart: false, KeepAwake: true, DownloadDir: downloadDir})
	if err != nil {
		t.Fatal(err)
	}
	if enabled || view.AutoStart {
		t.Fatal("关闭后系统启动项应被删除")
	}
	if view.Warning != "" {
		t.Fatal("关闭自启动不应提示开发模式警告")
	}
}

func TestKeepAwakeFollowsShareState(t *testing.T) {
	service, _ := newTestService(t)
	t.Cleanup(func() { _ = service.ServiceShutdown() })
	fake := service.keepAwake.(*fakeKeepAwake)

	input := validShareInput(t.TempDir())
	input.ShareEnabled = false
	input.PeerPort = freeTCPPort(t)
	input.HTTP.Enabled = false
	input.WebDAV.Enabled = false
	input.SFTP.Enabled = false
	if _, err := service.SaveShareSettings(input); err != nil {
		t.Fatal(err)
	}
	if fake.Enabled() {
		t.Fatal("共享未开启时不应阻止睡眠")
	}
	if _, err := service.SetShareEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !fake.Enabled() {
		t.Fatal("共享开启且 keepAwake=true 时应阻止睡眠")
	}
	if _, err := service.SetShareEnabled(false); err != nil {
		t.Fatal(err)
	}
	if fake.Enabled() {
		t.Fatal("关闭共享后应恢复系统睡眠")
	}
}

func TestSaveSettingsDisablesKeepAwakeSetting(t *testing.T) {
	service, _ := newTestService(t)
	t.Cleanup(func() { _ = service.ServiceShutdown() })
	fake := service.keepAwake.(*fakeKeepAwake)

	input := validShareInput(t.TempDir())
	input.ShareEnabled = false
	input.PeerPort = freeTCPPort(t)
	input.HTTP.Enabled = false
	input.WebDAV.Enabled = false
	input.SFTP.Enabled = false
	if _, err := service.SaveShareSettings(input); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetShareEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !fake.Enabled() {
		t.Fatal("共享开启时应阻止睡眠")
	}
	if _, err := service.SaveSettings(SettingsInput{AutoStart: false, KeepAwake: false, DownloadDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if fake.Enabled() {
		t.Fatal("关闭 keepAwake 后应立即恢复系统睡眠")
	}
}

func TestShareStateControlsCaffeinateOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("INNERSHARE_PMSET_TEST") != "1" {
		t.Skip("设置 INNERSHARE_PMSET_TEST=1 后在 macOS 上验证 caffeinate 断言")
	}
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(store, auth.New(store), nil)
	t.Cleanup(func() { _ = service.ServiceShutdown() })

	input := validShareInput(t.TempDir())
	input.ShareEnabled = false
	input.PeerPort = freeTCPPort(t)
	input.HTTP.Enabled = false
	input.WebDAV.Enabled = false
	input.SFTP.Enabled = false
	if _, err := service.SaveShareSettings(input); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetShareEnabled(true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if !strings.Contains(pmsetOutput(t), "caffeinate") {
		t.Fatal("共享开启后 pmset 中应出现 caffeinate 断言")
	}
	if _, err := service.SetShareEnabled(false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	if strings.Contains(pmsetOutput(t), "caffeinate") {
		t.Fatal("关闭共享后 caffeinate 断言应消失")
	}
}

func pmsetOutput(t *testing.T) string {
	t.Helper()
	output, err := exec.Command("pmset", "-g", "assertions").CombinedOutput()
	if err != nil {
		t.Skipf("无法读取 pmset 断言：%v", err)
	}
	return string(output)
}

func TestValidateDeviceName(t *testing.T) {
	if err := validateDeviceName(""); err == nil {
		t.Fatal("空设备名应报错")
	}
	if err := validateDeviceName(strings.Repeat("电", 40)); err != nil {
		t.Fatalf("40 个字符应通过: %v", err)
	}
	if err := validateDeviceName(strings.Repeat("电", 41)); err == nil {
		t.Fatal("41 个字符应报错")
	}
	if err := validateDeviceName("第一行\n第二行"); err == nil {
		t.Fatal("控制字符应报错")
	}
}

func TestValidatePorts(t *testing.T) {
	if err := validatePorts(45200, 45280, 45281, 45222); err != nil {
		t.Fatalf("合法端口报错: %v", err)
	}
	if err := validatePorts(1023, 45280, 45281, 45222); err == nil {
		t.Fatal("低于 1024 的端口应报错")
	}
	if err := validatePorts(45200, 65536, 45281, 45222); err == nil {
		t.Fatal("高于 65535 的端口应报错")
	}
	err := validatePorts(45200, 45280, 45280, 45222)
	if err == nil {
		t.Fatal("重复端口应报错")
	}
	if !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复端口错误信息不清晰: %v", err)
	}
}

func TestValidateShareFolderRejectsDangerousPaths(t *testing.T) {
	root := string(os.PathSeparator)
	if err := validateShareFolder(root); err == nil {
		t.Fatal("系统根目录应被拒绝")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("无法获取用户主目录")
	}
	err = validateShareFolder(home)
	if err == nil {
		t.Fatal("用户主目录应被拒绝")
	}
	if !strings.Contains(err.Error(), "用户主目录") {
		t.Fatalf("用户主目录错误信息不清晰: %v", err)
	}

	if runtime.GOOS == "darwin" {
		if err := validateShareFolder("/System"); err == nil {
			t.Fatal("/System 应被拒绝")
		}
	}
	if runtime.GOOS == "windows" {
		if err := validateShareFolder(`C:\Windows`); err == nil {
			t.Fatal(`C:\Windows 应被拒绝`)
		}
	}

	normal := t.TempDir()
	if err := validateShareFolder(normal); err != nil {
		t.Fatalf("普通临时文件夹应通过: %v", err)
	}
	if err := validateShareFolder(filepath.Join(normal, "不存在")); err == nil {
		t.Fatal("不存在的文件夹应报错")
	}
}

func TestApplyShareSettingsValid(t *testing.T) {
	shareDir := t.TempDir()
	cfg := config.Default()
	input := validShareInput(shareDir)
	input.ShareEnabled = true
	if err := applyShareSettings(&cfg, input); err != nil {
		t.Fatalf("合法设置报错: %v", err)
	}
	if cfg.DeviceName != "书房电脑" || !cfg.ShareEnabled {
		t.Fatalf("基本字段未写入: %+v", cfg)
	}
	if cfg.PasswordBcrypt == "" || cfg.WebDAVDigestHA1 != auth.DigestHA1("innershare", "password123") {
		t.Fatal("密码派生值未正确写入")
	}
	if !cfg.Protocols.HTTP.Enabled || cfg.Protocols.HTTP.Port != 45280 {
		t.Fatalf("HTTP 协议未写入: %+v", cfg.Protocols.HTTP)
	}
	if cfg.SharePath == "" {
		t.Fatal("共享路径未写入")
	}
}

func TestApplyShareSettingsRejectsBadPassword(t *testing.T) {
	cfg := config.Default()
	input := validShareInput(t.TempDir())
	input.Password = "1234567"
	err := applyShareSettings(&cfg, input)
	if err == nil || !strings.Contains(err.Error(), "至少") {
		t.Fatalf("7 位密码错误信息不清晰: %v", err)
	}
}

func TestApplyShareSettingsRequiresPasswordWhenEnabling(t *testing.T) {
	cfg := config.Default()
	input := validShareInput(t.TempDir())
	input.ShareEnabled = true
	input.Password = ""
	err := applyShareSettings(&cfg, input)
	if err == nil || !strings.Contains(err.Error(), "密码") {
		t.Fatalf("开启共享但无密码应报错: %v", err)
	}
}

func TestApplyShareSettingsRejectsUsernameChangeWithoutPassword(t *testing.T) {
	cfg := config.Default()
	cfg.PasswordBcrypt = "$2a$10$existing"
	cfg.WebDAVDigestHA1 = "existing-ha1"
	input := validShareInput(t.TempDir())
	input.Username = "alice"
	input.Password = ""
	err := applyShareSettings(&cfg, input)
	if err == nil || !strings.Contains(err.Error(), "重新输入") {
		t.Fatalf("修改用户名未重输密码应报错: %v", err)
	}
}

func TestSaveShareSettingsPersistsAndDoesNotStorePlaintext(t *testing.T) {
	service, store := newTestService(t)
	t.Cleanup(service.protocols.StopAll)
	shareDir := t.TempDir()
	input := validShareInput(shareDir)
	input.ShareEnabled = true
	input.HTTP.Port = freeTCPPort(t)
	input.WebDAV.Port = freeTCPPort(t)

	view, err := service.SaveShareSettings(input)
	if err != nil {
		t.Fatalf("SaveShareSettings() error = %v", err)
	}
	if view.SharePath == "" || !view.HasPassword {
		t.Fatalf("返回值不完整: %+v", view)
	}
	if view.Protocols.HTTP.Status != "running" || view.Protocols.WebDAV.Status != "running" {
		t.Fatalf("共享开启后协议应运行中，实际 %+v", view.Protocols)
	}

	reopened, err := config.Open(store.Dir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := reopened.Snapshot()
	if cfg.DeviceName != "书房电脑" || !cfg.ShareEnabled || !cfg.Protocols.WebDAV.Enabled {
		t.Fatalf("重新打开后设置丢失: %+v", cfg)
	}
	if cfg.PasswordBcrypt == "" {
		t.Fatal("bcrypt 哈希未保存")
	}
	data, err := os.ReadFile(reopened.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "password123") {
		t.Fatal("config.json 中出现了明文密码")
	}
	if !strings.Contains(string(data), `"passwordBcrypt"`) {
		t.Fatal("config.json 缺少 passwordBcrypt 字段")
	}
}

func TestSaveShareSettingsRejectsDuplicatePortsWithoutSaving(t *testing.T) {
	service, store := newTestService(t)
	before := store.Snapshot()
	input := validShareInput(t.TempDir())
	input.HTTP.Port = 45200

	_, err := service.SaveShareSettings(input)
	if err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复端口应返回中文错误: %v", err)
	}
	if store.Snapshot().DeviceName != before.DeviceName {
		t.Fatal("校验失败后不应保存任何修改")
	}
	if store.Snapshot().PasswordBcrypt != "" {
		t.Fatal("校验失败后不应保存密码")
	}
}

func TestSetShareEnabledRequiresCompleteConfig(t *testing.T) {
	service, store := newTestService(t)
	t.Cleanup(func() { _ = service.ServiceShutdown() })
	if _, err := service.SetShareEnabled(true); err == nil {
		t.Fatal("未设置密码和共享文件夹时不应允许开启")
	}
	if store.Snapshot().ShareEnabled {
		t.Fatal("失败后 shareEnabled 不应改变")
	}

	shareDir := t.TempDir()
	if _, err := service.SaveShareSettings(func() ShareSettingsInput {
		input := validShareInput(shareDir)
		input.ShareEnabled = false
		input.PeerPort = freeTCPPort(t)
		return input
	}()); err != nil {
		t.Fatal(err)
	}
	view, err := service.SetShareEnabled(true)
	if err != nil {
		t.Fatalf("配置完整后开启共享失败: %v", err)
	}
	if !view.ShareEnabled {
		t.Fatal("开启后 shareEnabled 应为 true")
	}
	if _, err := service.SetShareEnabled(false); err != nil {
		t.Fatalf("关闭共享失败: %v", err)
	}
	if store.Snapshot().ShareEnabled {
		t.Fatal("关闭后 shareEnabled 应为 false")
	}
}

func TestSetShareEnabledPortInUseRevertsToDisabled(t *testing.T) {
	service, store := newTestService(t)
	t.Cleanup(func() { _ = service.ServiceShutdown() })

	occupied, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port

	if _, err := service.SaveShareSettings(func() ShareSettingsInput {
		input := validShareInput(t.TempDir())
		input.ShareEnabled = false
		input.PeerPort = port
		return input
	}()); err != nil {
		t.Fatal(err)
	}
	view, err := service.SetShareEnabled(true)
	if err == nil {
		t.Fatal("端口被占用时应返回错误")
	}
	if !strings.Contains(err.Error(), "已被占用") {
		t.Fatalf("错误信息应说明端口被占用: %v", err)
	}
	if store.Snapshot().ShareEnabled {
		t.Fatal("启动失败后配置中的共享开关应恢复为关闭")
	}
	if view.ShareEnabled {
		t.Fatal("启动失败后返回的视图不应显示共享已开启")
	}
	if !strings.Contains(service.GetConfig().ShareError, "已被占用") {
		t.Fatalf("界面应能读到端口占用原因: %q", service.GetConfig().ShareError)
	}
}

func TestShareFolderRemovedDisablesSharing(t *testing.T) {
	service, store := newTestService(t)
	t.Cleanup(func() { _ = service.ServiceShutdown() })

	shareDir := filepath.Join(t.TempDir(), "会被删除的共享")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveShareSettings(func() ShareSettingsInput {
		input := validShareInput(shareDir)
		input.ShareEnabled = false
		input.PeerPort = freeTCPPort(t)
		return input
	}()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetShareEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(shareDir); err != nil {
		t.Fatal(err)
	}
	service.share.mu.Lock()
	generation := service.share.monitorID
	service.share.mu.Unlock()
	service.shareFolderLost(generation)

	if store.Snapshot().ShareEnabled {
		t.Fatal("共享文件夹消失后应自动关闭共享")
	}
	if !strings.Contains(service.GetConfig().ShareError, "共享文件夹") {
		t.Fatalf("界面应显示共享文件夹失效原因: %q", service.GetConfig().ShareError)
	}
}

func TestGetConfigNeverReturnsHashes(t *testing.T) {
	service, _ := newTestService(t)
	if _, err := service.SaveShareSettings(validShareInput(t.TempDir())); err != nil {
		t.Fatal(err)
	}
	view := service.GetConfig()
	if !view.HasPassword {
		t.Fatal("保存密码后 hasPassword 应为 true")
	}
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	serialized := strings.ToLower(string(data))
	for _, forbidden := range []string{"bcrypt", "digest", "ha1", `"password":`} {
		if strings.Contains(serialized, forbidden) {
			t.Fatalf("GetConfig 返回值中不应出现 %q: %s", forbidden, serialized)
		}
	}
}

func TestBuildAddressesUsesRealIPsAndEnabledProtocols(t *testing.T) {
	cfg := config.Default()
	cfg.Username = "alice"
	cfg.Protocols.HTTP = config.Protocol{Enabled: true, Port: 45280}
	cfg.Protocols.SFTP = config.Protocol{Enabled: true, Port: 45222}
	statuses := protocols.Snapshot{
		HTTP:   protocols.Status{Enabled: true, Port: 45280, Status: protocols.StatusRunning},
		WebDAV: protocols.Status{Enabled: false, Port: 45281, Status: protocols.StatusStopped},
		SFTP:   protocols.Status{Enabled: true, Port: 45222, Status: protocols.StatusRunning},
	}
	addresses := buildAddresses(cfg, []string{"192.168.1.5", "10.0.0.8"}, statuses)
	if len(addresses) != 4 {
		t.Fatalf("地址数量 = %d, want 4: %+v", len(addresses), addresses)
	}
	want := map[string]bool{
		"http://192.168.1.5:45280":       true,
		"sftp://alice@192.168.1.5:45222": true,
		"http://10.0.0.8:45280":          true,
		"sftp://alice@10.0.0.8:45222":    true,
	}
	for _, address := range addresses {
		if !want[address.Value] {
			t.Fatalf("出现意外地址: %+v", address)
		}
	}
}

func TestLocalIPv4AddressesExcludeLoopback(t *testing.T) {
	addresses, err := LocalIPv4Addresses()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		if strings.HasPrefix(address, "127.") {
			t.Fatalf("返回了回环地址: %s", address)
		}
		if strings.Contains(address, ":") {
			t.Fatalf("返回了非 IPv4 地址: %s", address)
		}
	}
}
