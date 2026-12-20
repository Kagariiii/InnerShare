// Package app 暴露给前端的 Wails 服务方法。
//
// 这一层只做参数检查、调用配置/认证/日志包，并返回适合界面展示的数据。
// 它不启动任何网络服务，也不访问共享文件夹里的文件内容。
package app

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/autostart"
	"com.innershare.app/internal/buildinfo"
	"com.innershare.app/internal/config"
	"com.innershare.app/internal/discovery"
	"com.innershare.app/internal/keepawake"
	"com.innershare.app/internal/logx"
	"com.innershare.app/internal/netwatch"
	"com.innershare.app/internal/protocols"
	"com.innershare.app/internal/transfer"

	"github.com/zalando/go-keyring"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Version 是当前应用版本号，与 build/config.yml 保持一致。
const Version = "1.0.3"

// keepAwakeController 是阻止睡眠控制器，测试时可替换。
type keepAwakeController interface {
	SetEnabled(bool) error
	Enabled() bool
	Close() error
}

// Service 是 Wails 绑定的服务实例。
type Service struct {
	app    *application.App
	store  *config.Store
	auth   *auth.Auth
	logger *logx.Logger

	share shareRuntime

	discovery *discovery.Manager
	peers     peerState
	transfers *transfer.Manager
	protocols *protocols.Manager

	keepAwake          keepAwakeController
	netwatch           *netwatch.Watcher
	floatingWindow     *application.WebviewWindow
	mainWindow         *application.WebviewWindow
	floatingMu         sync.Mutex
	floatingHideCancel chan struct{}
	floatingWatch      func(enabled bool)

	// 系统启动项操作，测试时可替换，避免写入真实 LaunchAgents/注册表。
	autoStartEnabled func() (bool, error)
	autoStartSet     func(bool) error
	autoStartSync    func() (bool, bool, error)

	// 系统钥匙串操作，测试时可替换。
	keyringGet    func(service, user string) (string, error)
	keyringSet    func(service, user, password string) error
	keyringDelete func(service, user string) error

	mu sync.Mutex
}

// NewService 创建前端服务。app 可以在 application.New 之后通过 SetApp 注入。
func NewService(store *config.Store, authService *auth.Auth, logger *logx.Logger) *Service {
	cfg := store.Snapshot()
	service := &Service{
		store:         store,
		auth:          authService,
		logger:        logger,
		peers:         newPeerState(),
		keepAwake:     keepawake.New(logger),
		keyringGet:    keyring.Get,
		keyringSet:    keyring.Set,
		keyringDelete: keyring.Delete,

		autoStartEnabled: autostart.IsEnabled,
		autoStartSet:     autostart.SetEnabled,
		autoStartSync:    autostart.SyncPath,
	}
	service.discovery = discovery.New(discovery.Options{
		DeviceID:            cfg.DeviceID,
		DeviceName:          cfg.DeviceName,
		OSName:              discovery.CurrentOSName(),
		Version:             Version,
		Logger:              logger,
		OnChange:            service.onDiscoveredDevices,
		OnManualPeerLearned: service.onManualPeerLearned,
	})
	service.transfers = transfer.NewManager(func(tasks []transfer.TaskView) {
		if service.app != nil {
			service.app.Event.Emit("transfers:update", tasks)
		}
	}, logger)
	service.transfers.SetBatchCompleteListener(func(result transfer.BatchResult) {
		if service.app != nil {
			service.app.Event.Emit("transfers:complete", result)
		}
	})
	service.protocols = protocols.New(authService, logger, store.Dir())
	service.netwatch = netwatch.New(netwatch.Interval, nil, service.onNetworkChanged, logger)
	return service
}

// SetApp 注入 Wails 应用实例，用于系统对话框和打开文件夹。
//
//wails:ignore
func (s *Service) SetApp(wailsApp *application.App) {
	s.app = wailsApp
}

// ServiceName 用于 Wails 日志与调试。
func (s *Service) ServiceName() string {
	return "InnerShare"
}

// ProtocolView 是协议在界面上的状态：running / stopped / error。
type ProtocolView struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// ProtocolsView 是三个协议的界面状态。
type ProtocolsView struct {
	HTTP   ProtocolView `json:"http"`
	WebDAV ProtocolView `json:"webdav"`
	SFTP   ProtocolView `json:"sftp"`
}

// AddressView 是连接地址区的一行。
type AddressView struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// ConfigView 是 GetConfig 返回给前端的数据，不包含任何密码哈希。
type ConfigView struct {
	DeviceName   string        `json:"deviceName"`
	SharePath    string        `json:"sharePath"`
	ShareEnabled bool          `json:"shareEnabled"`
	Username     string        `json:"username"`
	HasPassword  bool          `json:"hasPassword"`
	PeerPort     int           `json:"peerPort"`
	Protocols    ProtocolsView `json:"protocols"`
	Addresses    []AddressView `json:"addresses"`
	PeerRunning  bool          `json:"peerRunning"`
	ShareError   string        `json:"shareError,omitempty"`
	Warning      string        `json:"warning,omitempty"`
}

// ProtocolInput 是前端的单个协议输入。
type ProtocolInput struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
}

// ShareSettingsInput 是 SaveShareSettings 的输入。
type ShareSettingsInput struct {
	DeviceName   string        `json:"deviceName"`
	SharePath    string        `json:"sharePath"`
	ShareEnabled bool          `json:"shareEnabled"`
	Username     string        `json:"username"`
	Password     string        `json:"password"`
	PeerPort     int           `json:"peerPort"`
	HTTP         ProtocolInput `json:"http"`
	WebDAV       ProtocolInput `json:"webdav"`
	SFTP         ProtocolInput `json:"sftp"`
}

// SettingsView 是通用设置页需要的数据。
type SettingsView struct {
	AutoStart        bool   `json:"autoStart"`
	KeepAwake        bool   `json:"keepAwake"`
	FloatingEnabled  bool   `json:"floatingEnabled"`
	FloatingPosition string `json:"floatingPosition"`
	IgnoreDSStore    bool   `json:"ignoreDSStore"`
	DownloadDir      string `json:"downloadDir"`
	LogDir           string `json:"logDir"`
	Version          string `json:"version"`
	// Warning 是保存后需要提示用户的一次性说明（例如开发模式下开启自启动）。
	Warning string `json:"warning,omitempty"`
}

// SettingsInput 是 SaveSettings 的输入。
type SettingsInput struct {
	AutoStart        bool   `json:"autoStart"`
	KeepAwake        bool   `json:"keepAwake"`
	FloatingEnabled  bool   `json:"floatingEnabled"`
	FloatingPosition string `json:"floatingPosition"`
	IgnoreDSStore    bool   `json:"ignoreDSStore"`
	DownloadDir      string `json:"downloadDir"`
}

// GetConfig 返回“我的共享”页需要的配置，密码只返回是否已设置。
func (s *Service) GetConfig() ConfigView {
	cfg := s.store.Snapshot()
	return s.view(cfg, s.store.TakeWarning())
}

// SaveShareSettings 校验并保存“我的共享”设置，返回保存后的最新状态。
// 共享处于开启状态时，会按新端口/文件夹重启设备通道；启动失败会自动恢复为关闭。
func (s *Service) SaveShareSettings(input ShareSettingsInput) (ConfigView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	err := s.store.Update(func(cfg *config.Config) error {
		return applyShareSettings(cfg, input)
	})
	if err != nil {
		return ConfigView{}, err
	}

	cfg := s.store.Snapshot()
	if err := s.reconcileShareRuntime(cfg); err != nil {
		reason := "共享启动失败：" + err.Error()
		s.disableShareAfterFailure(reason, err)
		return ConfigView{}, errors.New(reason)
	}
	s.protocols.Apply(cfg.ShareEnabled, cfg)
	s.applyKeepAwake(s.store.Snapshot())
	s.record("已保存共享设置")
	view := s.view(s.store.Snapshot(), "")
	s.notifyShareState()
	return view, nil
}

// SetShareEnabled 打开或关闭共享总开关。
//
// 打开时校验配置、清理过期上传临时文件并启动设备通道；
// 关闭时设备通道保留 /api/info，其余接口返回 SHARE_DISABLED。
func (s *Service) SetShareEnabled(enabled bool) (ConfigView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg := s.store.Snapshot()
	if enabled == cfg.ShareEnabled {
		return s.view(cfg, ""), nil
	}

	if enabled {
		if err := s.checkShareReady(cfg); err != nil {
			return ConfigView{}, err
		}
		cfg.ShareEnabled = true
		if err := s.reconcileShareRuntime(cfg); err != nil {
			reason := "共享启动失败：" + err.Error()
			s.disableShareAfterFailure(reason, err)
			return ConfigView{}, errors.New(reason)
		}
		if err := s.store.Update(func(current *config.Config) error {
			current.ShareEnabled = true
			return nil
		}); err != nil {
			_ = s.reconcileShareRuntime(s.store.Snapshot())
			return ConfigView{}, err
		}
		s.protocols.Apply(true, s.store.Snapshot())
		s.record("共享总开关已开启，设备通道已启动")
	} else {
		if err := s.store.Update(func(current *config.Config) error {
			current.ShareEnabled = false
			return nil
		}); err != nil {
			return ConfigView{}, err
		}
		if err := s.reconcileShareRuntime(s.store.Snapshot()); err != nil {
			return ConfigView{}, err
		}
		s.protocols.Apply(false, s.store.Snapshot())
		s.record("共享总开关已关闭，设备通道仅保留 /api/info")
	}

	s.applyKeepAwake(s.store.Snapshot())
	view := s.view(s.store.Snapshot(), "")
	s.notifyShareState()
	return view, nil
}

// ChooseShareFolder 调用系统文件夹选择对话框。取消时返回空字符串。
func (s *Service) ChooseShareFolder() (string, error) {
	if s.app == nil {
		return "", errors.New("系统对话框尚未就绪，请稍后重试")
	}
	selected, err := s.app.Dialog.OpenFile().
		SetTitle("选择要共享的文件夹").
		SetButtonText("选择").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true).
		PromptForSingleSelection()
	if err != nil {
		return "", fmt.Errorf("无法打开文件夹选择器：%w", err)
	}
	selected = strings.TrimSpace(selected)
	if selected == "" {
		return "", nil
	}
	if err := validateShareFolder(selected); err != nil {
		return "", err
	}
	return selected, nil
}

// GetSettings 返回通用设置页数据。
//
// 开机自启开关以系统中真实存在的启动项为准；读取失败时退回配置文件，
// 避免因为一次系统错误把开关错误地显示为关闭。
func (s *Service) GetSettings() SettingsView {
	cfg := s.store.Snapshot()
	autoStart := cfg.AutoStart
	if enabled, err := s.autoStartEnabled(); err != nil {
		s.logWarn("读取开机自启状态失败：%v", err)
	} else {
		autoStart = enabled
	}
	return SettingsView{
		AutoStart:        autoStart,
		KeepAwake:        cfg.KeepAwake,
		FloatingEnabled:  cfg.FloatingEnabled,
		FloatingPosition: cfg.FloatingPosition,
		IgnoreDSStore:    cfg.IgnoreDSStore,
		DownloadDir:      cfg.DownloadDir,
		LogDir:           filepath.Join(s.store.Dir(), "logs"),
		Version:          Version,
	}
}

// SaveSettings 保存通用设置，并把开机自启和阻止睡眠应用到系统。
func (s *Service) SaveSettings(input SettingsInput) (SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(input.FloatingPosition) == "" {
		input.FloatingPosition = config.FloatingTopCenter
	}
	if !validFloatingPosition(input.FloatingPosition) {
		return SettingsView{}, errors.New("悬浮窗位置无效")
	}
	downloadDir := strings.TrimSpace(input.DownloadDir)
	if downloadDir == "" {
		return SettingsView{}, errors.New("请选择下载位置")
	}
	abs, err := filepath.Abs(downloadDir)
	if err != nil {
		return SettingsView{}, errors.New("下载位置无效，请重新选择")
	}
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SettingsView{}, errors.New("下载位置不存在，请重新选择")
		}
		return SettingsView{}, fmt.Errorf("无法访问下载位置：%v", err)
	}
	if !info.IsDir() {
		return SettingsView{}, errors.New("下载位置必须是文件夹")
	}
	if err := checkWritable(abs); err != nil {
		return SettingsView{}, errors.New("下载位置不可写，请选择其他文件夹")
	}

	previousFloating := s.store.Snapshot().FloatingEnabled
	previousAutoStart := s.store.Snapshot().AutoStart
	if current, enabledErr := s.autoStartEnabled(); enabledErr == nil {
		previousAutoStart = current
	} else {
		s.logWarn("读取开机自启状态失败：%v", enabledErr)
	}

	if err := s.autoStartSet(input.AutoStart); err != nil {
		return SettingsView{}, fmt.Errorf("无法%s开机自启：%v", statusVerb(input.AutoStart), err)
	}
	autoStartEnabled, enabledErr := s.autoStartEnabled()
	if enabledErr != nil {
		s.logWarn("保存后读取开机自启状态失败：%v", enabledErr)
		autoStartEnabled = input.AutoStart
	}

	err = s.store.Update(func(cfg *config.Config) error {
		cfg.AutoStart = autoStartEnabled
		cfg.KeepAwake = input.KeepAwake
		cfg.FloatingEnabled = input.FloatingEnabled
		cfg.FloatingPosition = input.FloatingPosition
		cfg.IgnoreDSStore = input.IgnoreDSStore
		cfg.DownloadDir = abs
		return nil
	})
	if err != nil {
		return SettingsView{}, err
	}
	s.applyKeepAwake(s.store.Snapshot())
	if !input.FloatingEnabled {
		s.HideFloatingWindow()
	}
	if s.floatingWatch != nil && previousFloating != input.FloatingEnabled {
		s.floatingWatch(input.FloatingEnabled)
	}
	if s.app != nil {
		s.app.Event.Emit("floating:position", input.FloatingPosition)
	}
	s.record("已保存通用设置")

	view := s.GetSettings()
	if buildinfo.Development() && input.AutoStart && input.AutoStart != previousAutoStart {
		view.Warning = "开发模式下不建议开启，请在打包后的正式版中设置"
	}
	return view, nil
}

// ChooseDownloadDir 调用系统文件夹选择对话框。取消时返回空字符串。
func (s *Service) ChooseDownloadDir() (string, error) {
	if s.app == nil {
		return "", errors.New("系统对话框尚未就绪，请稍后重试")
	}
	selected, err := s.app.Dialog.OpenFile().
		SetTitle("选择下载位置").
		SetButtonText("选择").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true).
		PromptForSingleSelection()
	if err != nil {
		return "", fmt.Errorf("无法打开文件夹选择器：%w", err)
	}
	selected = strings.TrimSpace(selected)
	if selected == "" {
		return "", nil
	}
	abs, err := filepath.Abs(selected)
	if err != nil {
		return "", errors.New("下载位置无效，请重新选择")
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", errors.New("下载位置必须是已存在的文件夹")
	}
	if err := checkWritable(abs); err != nil {
		return "", errors.New("下载位置不可写，请选择其他文件夹")
	}
	return abs, nil
}

// OpenLogFolder 在系统文件管理器中打开日志目录。
func (s *Service) OpenLogFolder() error {
	dir := filepath.Join(s.store.Dir(), "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("无法创建日志文件夹：%v", err)
	}
	if s.app != nil {
		if err := s.app.Env.OpenFileManager(dir, false); err != nil {
			return fmt.Errorf("无法打开日志文件夹：%v", err)
		}
		return nil
	}
	return errors.New("系统文件管理器尚未就绪，请稍后重试")
}

// GetLocalAddresses 返回本机所有非回环的 IPv4 局域网地址。
func (s *Service) GetLocalAddresses() []string {
	addresses, err := LocalIPv4Addresses()
	if err != nil && s.logger != nil {
		s.logger.Warnf("读取本机地址失败：%v", err)
	}
	return addresses
}

func (s *Service) view(cfg config.Config, warning string) ConfigView {
	statuses := s.protocols.Snapshot()
	protocolView := func(protocol config.Protocol, status protocols.Status) ProtocolView {
		view := ProtocolView{Enabled: protocol.Enabled, Port: protocol.Port, Status: protocols.StatusStopped}
		if protocol.Enabled {
			switch status.Status {
			case protocols.StatusRunning:
				view.Status = protocols.StatusRunning
			case protocols.StatusError:
				view.Status = protocols.StatusError
				view.Reason = status.Reason
			}
		}
		return view
	}
	addresses, err := LocalIPv4Addresses()
	if err != nil && s.logger != nil {
		s.logger.Warnf("读取本机地址失败：%v", err)
	}
	shareError, peerRunning := s.shareStatus()
	return ConfigView{
		DeviceName:   cfg.DeviceName,
		SharePath:    cfg.SharePath,
		ShareEnabled: cfg.ShareEnabled,
		Username:     cfg.Username,
		HasPassword:  cfg.PasswordBcrypt != "",
		PeerPort:     cfg.PeerPort,
		Protocols: ProtocolsView{
			HTTP:   protocolView(cfg.Protocols.HTTP, statuses.HTTP),
			WebDAV: protocolView(cfg.Protocols.WebDAV, statuses.WebDAV),
			SFTP:   protocolView(cfg.Protocols.SFTP, statuses.SFTP),
		},
		Addresses:   buildAddresses(cfg, addresses, statuses),
		PeerRunning: peerRunning,
		ShareError:  shareError,
		Warning:     warning,
	}
}

func (s *Service) record(message string) {
	if s.logger != nil {
		s.logger.Infof("%s", message)
	}
}

func statusVerb(enabled bool) string {
	if enabled {
		return "开启"
	}
	return "关闭"
}

// applyShareSettings 校验输入并写入配置副本。任一校验失败都不会保存。
func applyShareSettings(cfg *config.Config, input ShareSettingsInput) error {
	deviceName := strings.TrimSpace(input.DeviceName)
	if err := validateDeviceName(deviceName); err != nil {
		return err
	}

	username := strings.TrimSpace(input.Username)
	if err := validateUsername(username); err != nil {
		return err
	}

	if err := validatePorts(input.PeerPort, input.HTTP.Port, input.WebDAV.Port, input.SFTP.Port); err != nil {
		return err
	}

	sharePath := strings.TrimSpace(input.SharePath)
	if sharePath != "" {
		validated, err := canonicalSharePath(sharePath)
		if err != nil {
			return err
		}
		sharePath = validated
	} else if input.ShareEnabled {
		return errors.New("开启共享前请选择共享文件夹")
	}

	usernameChanged := username != cfg.Username
	password := input.Password
	if password != "" {
		if utf8.RuneCountInString(password) < 8 {
			return errors.New("密码至少需要 8 位")
		}
		if len(password) > 72 {
			return errors.New("密码过长，请控制在 72 个字节以内")
		}
		hash, ha1, err := auth.HashPassword(username, password)
		if err != nil {
			return err
		}
		cfg.PasswordBcrypt = hash
		cfg.WebDAVDigestHA1 = ha1
	} else if usernameChanged {
		return errors.New("修改用户名需要重新输入访问密码")
	}

	if input.ShareEnabled && cfg.PasswordBcrypt == "" {
		return errors.New("开启共享前请设置访问密码（至少 8 位）")
	}

	cfg.DeviceName = deviceName
	cfg.SharePath = sharePath
	cfg.ShareEnabled = input.ShareEnabled
	cfg.Username = username
	cfg.PeerPort = input.PeerPort
	cfg.Protocols.HTTP = config.Protocol{Enabled: input.HTTP.Enabled, Port: input.HTTP.Port}
	cfg.Protocols.WebDAV = config.Protocol{Enabled: input.WebDAV.Enabled, Port: input.WebDAV.Port}
	cfg.Protocols.SFTP = config.Protocol{Enabled: input.SFTP.Enabled, Port: input.SFTP.Port}
	return nil
}

func validateDeviceName(name string) error {
	if name == "" {
		return errors.New("设备名称不能为空")
	}
	count := utf8.RuneCountInString(name)
	if count > 40 {
		return errors.New("设备名称不能超过 40 个字符")
	}
	for _, char := range name {
		if unicode.IsControl(char) {
			return errors.New("设备名称不能包含换行或其他控制字符")
		}
	}
	return nil
}

func validateUsername(username string) error {
	if username == "" {
		return errors.New("用户名不能为空")
	}
	if utf8.RuneCountInString(username) > 64 {
		return errors.New("用户名不能超过 64 个字符")
	}
	for _, char := range username {
		if unicode.IsControl(char) {
			return errors.New("用户名不能包含换行或其他控制字符")
		}
		if char == ':' {
			return errors.New("用户名不能包含冒号")
		}
	}
	return nil
}

func validatePorts(peer, httpPort, webdavPort, sftpPort int) error {
	ports := []struct {
		label string
		value int
	}{
		{"设备通道", peer},
		{"HTTP", httpPort},
		{"WebDAV", webdavPort},
		{"SFTP", sftpPort},
	}
	seen := map[int]string{}
	for _, port := range ports {
		if port.value < 1024 || port.value > 65535 {
			return fmt.Errorf("%s 端口必须在 1024–65535 之间", port.label)
		}
		if previous, exists := seen[port.value]; exists {
			return fmt.Errorf("%s 端口与 %s 端口重复（%d），请修改", port.label, previous, port.value)
		}
		seen[port.value] = port.label
	}
	return nil
}

// canonicalSharePath 检查共享文件夹并返回解析符号链接后的绝对路径。
func canonicalSharePath(path string) (string, error) {
	if err := validateShareFolder(path); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", errors.New("共享文件夹路径无效")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		abs = resolved
	}
	return filepath.Clean(abs), nil
}

func validateShareFolder(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return errors.New("共享文件夹路径无效")
	}
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("共享文件夹不存在，请重新选择")
		}
		return fmt.Errorf("无法访问共享文件夹：%v", err)
	}
	if !info.IsDir() {
		return errors.New("共享路径必须是文件夹")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		abs = resolved
	}
	abs = filepath.Clean(abs)

	if forbidden := forbiddenSharePath(abs); forbidden != "" {
		return fmt.Errorf("不能共享%s，请选择其他文件夹", forbidden)
	}
	if err := checkReadable(abs); err != nil {
		return errors.New("共享文件夹不可读，请检查系统权限")
	}
	if err := checkWritable(abs); err != nil {
		return errors.New("共享文件夹不可写，请选择其他文件夹")
	}
	return nil
}

// forbiddenSharePath 返回该路径属于哪种受保护目录；空字符串表示允许共享。
func forbiddenSharePath(path string) string {
	clean := filepath.Clean(path)
	volume := filepath.VolumeName(clean)
	root := volume + string(os.PathSeparator)
	if samePath(clean, root) {
		return "系统磁盘根目录"
	}

	home, _ := os.UserHomeDir()
	if home != "" && samePath(clean, home) {
		return "用户主目录"
	}
	if home != "" && samePath(clean, filepath.Dir(home)) {
		return "用户目录的上一级目录"
	}

	for _, dir := range protectedSystemDirs() {
		if dir == "" {
			continue
		}
		if samePath(clean, dir) || isSubpath(clean, dir) {
			return "系统目录 " + dir
		}
	}
	return ""
}

func protectedSystemDirs() []string {
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"SystemRoot", "WINDIR", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "APPDATA", "LOCALAPPDATA"} {
			if value := os.Getenv(env); strings.TrimSpace(value) != "" {
				dirs = append(dirs, value)
			}
		}
		if systemRoot := os.Getenv("SystemRoot"); systemRoot != "" {
			dirs = append(dirs, filepath.Join(systemRoot, "System32"))
		}
	default:
		dirs = append(dirs,
			"/System",
			"/Library",
			"/Applications",
			"/bin",
			"/sbin",
			"/usr",
			"/etc",
			"/dev",
			"/tmp",
			"/private/etc",
			"/private/var/db",
			"/private/var/root",
			"/private/var/log",
			"/private/var/spool",
		)
	}
	return dirs
}

func samePath(left, right string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
	}
	return filepath.Clean(left) == filepath.Clean(right)
}

func isSubpath(path, parent string) bool {
	if samePath(path, parent) {
		return true
	}
	relative, err := filepath.Rel(parent, path)
	if err != nil {
		return false
	}
	if relative == "." || relative == ".." {
		return false
	}
	if strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return false
	}
	return !filepath.IsAbs(relative)
}

func checkReadable(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return file.Close()
}

// checkWritable 通过创建并立即删除一个临时文件来确认目录可写。
// 该文件不会保留，也不会出现在共享文件列表中。
func checkWritable(path string) error {
	file, err := os.CreateTemp(path, ".innershare-check-*")
	if err != nil {
		return err
	}
	name := file.Name()
	closeErr := file.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}

// LocalIPv4Addresses 返回本机所有非回环 IPv4 地址，去重并排序。
func LocalIPv4Addresses() ([]string, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var addresses []string
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch value := addr.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			default:
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsUnspecified() {
				continue
			}
			text := ip4.String()
			if seen[text] {
				continue
			}
			seen[text] = true
			addresses = append(addresses, text)
		}
	}
	sort.Strings(addresses)
	return addresses, nil
}

// buildAddresses 只为已启用且正在运行的协议生成本机每个 IPv4 地址对应的连接地址。
func buildAddresses(cfg config.Config, ips []string, statuses protocols.Snapshot) []AddressView {
	addresses := []AddressView{}
	running := func(enabled bool, status string) bool {
		return enabled && status == protocols.StatusRunning
	}
	for _, ip := range ips {
		if running(cfg.Protocols.HTTP.Enabled, statuses.HTTP.Status) {
			addresses = append(addresses, AddressView{Type: "HTTP", Value: fmt.Sprintf("http://%s:%d", ip, cfg.Protocols.HTTP.Port)})
		}
		if running(cfg.Protocols.WebDAV.Enabled, statuses.WebDAV.Status) {
			addresses = append(addresses, AddressView{Type: "WebDAV", Value: fmt.Sprintf("http://%s:%d", ip, cfg.Protocols.WebDAV.Port)})
		}
		if running(cfg.Protocols.SFTP.Enabled, statuses.SFTP.Status) {
			addresses = append(addresses, AddressView{Type: "SFTP", Value: fmt.Sprintf("sftp://%s@%s:%d", cfg.Username, ip, cfg.Protocols.SFTP.Port)})
		}
	}
	return addresses
}
