package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"com.innershare.app/internal/config"
	"com.innershare.app/internal/discovery"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"
	"com.innershare.app/internal/supervise"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const shareFolderCheckInterval = 30 * time.Second

// shareRuntime 保存共享总开关对应的运行时资源。
//
// 设备通道在共享关闭后仍保留监听（/api/info 可用，其余接口返回 SHARE_DISABLED），
// 只有应用退出时才真正 Stop 并释放端口。
type shareRuntime struct {
	mu        sync.Mutex
	server    *peer.Server
	cert      *peer.Certificate
	monitor   chan struct{}
	monitorID int

	statusMu sync.RWMutex
	err      string
	running  bool
	listener func(enabled bool, reason string)
}

// ServiceStartup 由 Wails 在应用启动时调用。
// 它先启动设备搜索，再按配置恢复共享广播与设备通道。
func (s *Service) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	cfg := s.store.Snapshot()

	// 证书在启动时加载，供 mDNS 广播中的指纹使用；也不会在首次开启共享前反复读取。
	if certificate, err := peer.LoadOrCreateCertificate(s.store.Dir()); err != nil {
		s.logWarn("无法加载设备证书：%v", err)
	} else {
		s.share.mu.Lock()
		s.share.cert = certificate
		s.share.mu.Unlock()
		s.discovery.SetFingerprint(certificate.Fingerprint())
	}
	s.discovery.SetIdentity(cfg.DeviceID, cfg.DeviceName, discovery.CurrentOSName(), Version)
	s.discovery.SetManualPeers(s.manualPeers())
	s.discovery.Start()
	if s.netwatch != nil {
		s.netwatch.Start()
	}
	s.syncAutoStart()

	if !cfg.ShareEnabled {
		s.protocols.Apply(false, cfg)
		s.applyKeepAwake(cfg)
		return nil
	}
	if err := s.reconcileShareRuntime(cfg); err != nil {
		reason := "共享启动失败：" + err.Error()
		s.disableShareAfterFailure(reason, err)
		s.logWarn("%s", reason)
		return nil
	}
	s.protocols.Apply(true, cfg)
	s.applyKeepAwake(cfg)
	s.logInfo("共享已自动恢复：%s", cfg.SharePath)
	s.notifyShareState()
	return nil
}

// ServiceShutdown 在应用退出时停止设备通道、注销广播并释放端口。
func (s *Service) ServiceShutdown() error {
	if s.transfers != nil {
		s.transfers.CancelAll()
		s.transfers.Close()
	}
	if s.netwatch != nil {
		s.netwatch.Stop()
	}
	s.discovery.Stop()
	s.protocols.StopAll()
	if s.keepAwake != nil {
		if err := s.keepAwake.Close(); err != nil {
			s.logWarn("恢复系统睡眠失败：%v", err)
		}
	}
	s.share.mu.Lock()
	defer s.share.mu.Unlock()
	s.stopMonitorLocked()
	if s.share.server != nil {
		s.share.server.Stop()
	}
	s.setShareRunning(false)
	return nil
}

// SetShareStateListener 注册托盘同步回调。main.go 用它保持菜单与界面状态一致。
//
//wails:ignore
func (s *Service) SetShareStateListener(listener func(enabled bool, reason string)) {
	s.share.statusMu.Lock()
	s.share.listener = listener
	s.share.statusMu.Unlock()
}

// ToggleShare 供托盘菜单调用：翻转共享总开关。
//
//wails:ignore
func (s *Service) ToggleShare() {
	enabled := !s.store.Snapshot().ShareEnabled
	if _, err := s.SetShareEnabled(enabled); err != nil {
		s.logWarn("托盘切换共享失败：%v", err)
	}
}

// reconcileShareRuntime 根据配置启动或停用运行时。配置文件本身已由调用方保存。
func (s *Service) reconcileShareRuntime(cfg config.Config) error {
	s.share.mu.Lock()
	defer s.share.mu.Unlock()
	if cfg.ShareEnabled {
		return s.startShareLocked(cfg)
	}
	s.stopSharingLocked()
	return nil
}

// startShareLocked 启动设备通道。调用方必须持有 s.share.mu。
func (s *Service) startShareLocked(cfg config.Config) error {
	if err := s.checkShareReady(cfg); err != nil {
		return err
	}
	guard, err := fsguard.New(cfg.SharePath)
	if err != nil {
		return err
	}
	if removed, cleanErr := guard.CleanStaleParts(24 * time.Hour); cleanErr != nil {
		s.logWarn("清理上传临时文件失败：%v", cleanErr)
	} else if removed > 0 {
		s.logInfo("已清理 %d 个过期上传临时文件", removed)
	}

	if s.share.cert == nil {
		certificate, certErr := peer.LoadOrCreateCertificate(s.store.Dir())
		if certErr != nil {
			return certErr
		}
		s.share.cert = certificate
	}
	if s.share.server == nil {
		server, serverErr := peer.NewServer(peer.Options{
			Certificate: s.share.cert,
			Auth:        s.auth,
			Logger:      s.logger,
			DeviceID:    cfg.DeviceID,
			DeviceName:  cfg.DeviceName,
			Version:     Version,
		})
		if serverErr != nil {
			return serverErr
		}
		s.share.server = server
	}

	s.share.server.Stop()
	s.share.server.SetIdentity(cfg.DeviceID, cfg.DeviceName)
	if err := s.share.server.Start(cfg.PeerPort, guard); err != nil {
		s.setShareRunning(false)
		return err
	}
	s.share.server.SetEnabled(true)
	s.setShareRunning(true)
	s.setShareError("")
	s.startMonitorLocked(cfg.SharePath)

	s.discovery.SetIdentity(cfg.DeviceID, cfg.DeviceName, discovery.CurrentOSName(), Version)
	if s.share.cert != nil {
		s.discovery.SetFingerprint(s.share.cert.Fingerprint())
	}
	if err := s.discovery.Advertise(cfg.PeerPort); err != nil {
		// 广播失败不影响共享本身；界面仍可手动添加。
		s.logWarn("无法在局域网广播设备：%v", err)
	}
	return nil
}

// stopSharingLocked 关闭共享内容访问，但保留 /api/info 监听。
// 调用方必须持有 s.share.mu。
func (s *Service) stopSharingLocked() {
	s.stopMonitorLocked()
	if s.share.server != nil {
		s.share.server.SetEnabled(false)
		s.setShareRunning(s.share.server.Running())
	}
	s.discovery.StopAdvertising()
	s.setShareError("")
}

func (s *Service) checkShareReady(cfg config.Config) error {
	if cfg.PasswordBcrypt == "" {
		return errors.New("开启共享前请设置访问密码（至少 8 位）")
	}
	if strings.TrimSpace(cfg.SharePath) == "" {
		return errors.New("开启共享前请选择共享文件夹")
	}
	if err := validateShareFolder(cfg.SharePath); err != nil {
		return err
	}
	return nil
}

// disableShareAfterFailure 在启动失败时把配置恢复为关闭，并记录原因。
func (s *Service) disableShareAfterFailure(reason string, cause error) {
	s.discovery.StopAdvertising()
	_ = s.store.Update(func(cfg *config.Config) error {
		cfg.ShareEnabled = false
		return nil
	})
	s.protocols.Apply(false, s.store.Snapshot())
	s.applyKeepAwake(s.store.Snapshot())
	s.setShareError(reason)
	s.setShareRunning(false)
	s.notifyShareState()
	if cause != nil && s.logger != nil {
		s.logger.Warnf("%s", reason)
	}
}

// notifyShareState 通过 Wails 事件通知前端，并同步托盘菜单/图标。
func (s *Service) notifyShareState() {
	view := s.view(s.store.Snapshot(), "")
	s.share.statusMu.RLock()
	listener := s.share.listener
	s.share.statusMu.RUnlock()
	if listener != nil {
		listener(view.ShareEnabled, view.ShareError)
	}
	if s.app != nil {
		s.app.Event.Emit("share:state", view)
	}
}

func (s *Service) setShareError(message string) {
	s.share.statusMu.Lock()
	s.share.err = message
	s.share.statusMu.Unlock()
}

func (s *Service) setShareRunning(running bool) {
	s.share.statusMu.Lock()
	s.share.running = running
	s.share.statusMu.Unlock()
}

func (s *Service) shareStatus() (message string, running bool) {
	s.share.statusMu.RLock()
	defer s.share.statusMu.RUnlock()
	return s.share.err, s.share.running
}

func (s *Service) startMonitorLocked(root string) {
	s.stopMonitorLocked()
	s.share.monitorID++
	generation := s.share.monitorID
	cancel := make(chan struct{})
	s.share.monitor = cancel
	supervise.Loop(s.logger, "共享文件夹监控", supervise.DefaultRestartDelay, cancel, func() {
		s.monitorShareFolder(root, generation, cancel)
	})
}

func (s *Service) stopMonitorLocked() {
	if s.share.monitor != nil {
		close(s.share.monitor)
		s.share.monitor = nil
	}
	s.share.monitorID++
}

// monitorShareFolder 每 30 秒检查共享文件夹是否仍然存在。
func (s *Service) monitorShareFolder(root string, generation int, cancel <-chan struct{}) {
	ticker := time.NewTicker(shareFolderCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-cancel:
			return
		case <-ticker.C:
			info, err := os.Stat(root)
			if err == nil && info.IsDir() {
				continue
			}
			s.shareFolderLost(generation)
			return
		}
	}
}

func (s *Service) shareFolderLost(generation int) {
	s.share.mu.Lock()
	if generation != s.share.monitorID {
		s.share.mu.Unlock()
		return
	}
	cfg := s.store.Snapshot()
	if !cfg.ShareEnabled {
		s.share.mu.Unlock()
		return
	}
	reason := "共享文件夹已不存在或无法访问，共享已自动关闭"
	_ = s.store.Update(func(current *config.Config) error {
		current.ShareEnabled = false
		return nil
	})
	if s.share.server != nil {
		s.share.server.SetEnabled(false)
		s.setShareRunning(s.share.server.Running())
	}
	s.discovery.StopAdvertising()
	s.stopMonitorLocked()
	s.protocols.Apply(false, s.store.Snapshot())
	s.applyKeepAwake(s.store.Snapshot())
	s.setShareError(reason)
	s.share.mu.Unlock()

	s.logWarn("%s：%s", reason, cfg.SharePath)
	s.notifyShareState()
}

func (s *Service) logInfo(format string, args ...any) {
	if s.logger != nil {
		s.logger.Infof(format, args...)
	}
}

func (s *Service) logWarn(format string, args ...any) {
	if s.logger != nil {
		s.logger.Warnf(format, args...)
	}
}

// applyKeepAwake 按“共享开启且设置允许”决定是否阻止系统睡眠。
func (s *Service) applyKeepAwake(cfg config.Config) {
	if s.keepAwake == nil {
		return
	}
	if err := s.keepAwake.SetEnabled(cfg.ShareEnabled && cfg.KeepAwake); err != nil {
		s.logWarn("设置阻止睡眠失败：%v", err)
	}
}

// syncAutoStart 在启动时校正启动项：用户移动程序后自动更新记录的路径，
// 并把系统中真实状态同步回配置文件。
func (s *Service) syncAutoStart() {
	if s.autoStartSync == nil {
		return
	}
	enabled, updated, err := s.autoStartSync()
	if err != nil {
		s.logWarn("检查开机自启设置失败：%v", err)
		return
	}
	if updated {
		s.logInfo("检测到程序位置变化，已更新开机自启路径")
	}
	cfg := s.store.Snapshot()
	if cfg.AutoStart != enabled {
		if err := s.store.Update(func(current *config.Config) error {
			current.AutoStart = enabled
			return nil
		}); err != nil {
			s.logWarn("同步开机自启状态失败：%v", err)
		}
	}
}

// onNetworkChanged 在本机 IP 变化后重新广播、刷新连接地址并重新探测设备。
func (s *Service) onNetworkChanged(addresses []string) {
	s.logInfo("检测到网络变化，当前地址：%v", addresses)
	if s.discovery != nil {
		s.discovery.Refresh()
	}
	s.notifyShareState()
}
