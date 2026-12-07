// Package protocols 统一管理 HTTP、WebDAV、SFTP 三个可选协议。
//
// 每个协议独立启动和停止：某个端口被占用时只有该协议显示错误，其他协议继续
// 运行。修改某个协议后再次 Apply 只会重启发生变化（勾选、端口或共享目录）的
// 协议，运行中且配置未变的协议不会被中断。
package protocols

import (
	"sync"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/config"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/logx"
	"com.innershare.app/internal/protocols/httpshare"
	"com.innershare.app/internal/protocols/sftpshare"
	"com.innershare.app/internal/protocols/webdavshare"
)

// Status 是单个协议对外报告的状态。
type Status struct {
	Enabled bool   `json:"enabled"`
	Port    int    `json:"port"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// Snapshot 是三个协议的状态快照。
type Snapshot struct {
	HTTP   Status `json:"http"`
	WebDAV Status `json:"webdav"`
	SFTP   Status `json:"sftp"`
}

// 状态取值：running（运行中）、stopped（已停止）、error（出错）。
const (
	StatusRunning = "running"
	StatusStopped = "stopped"
	StatusError   = "error"
)

type manageable interface {
	Start(port int, guard *fsguard.Guard) error
	Stop()
	Running() bool
	Port() int
}

type appliedState struct {
	valid        bool
	shareEnabled bool
	root         string
	http         config.Protocol
	webdav       config.Protocol
	sftp         config.Protocol
}

// Manager 持有三个协议的运行时实例。
type Manager struct {
	logger *logx.Logger

	mu      sync.Mutex
	http    manageable
	webdav  manageable
	sftp    manageable
	applied appliedState
	status  Snapshot
}

// New 创建协议管理器，不启动任何监听。
func New(authService *auth.Auth, logger *logx.Logger, configDir string) *Manager {
	return newManager(
		httpshare.New(authService, logger),
		webdavshare.New(authService, logger),
		sftpshare.New(authService, logger, configDir),
		logger,
	)
}

func newManager(httpServer, webdavServer, sftpServer manageable, logger *logx.Logger) *Manager {
	return &Manager{
		logger: logger,
		http:   httpServer,
		webdav: webdavServer,
		sftp:   sftpServer,
		status: Snapshot{
			HTTP:   Status{Status: StatusStopped},
			WebDAV: Status{Status: StatusStopped},
			SFTP:   Status{Status: StatusStopped},
		},
	}
}

// Apply 按配置启动/停止三个协议，返回最新状态。
// 共享总开关关闭或共享目录不可用时停止全部协议。
func (m *Manager) Apply(shareEnabled bool, cfg config.Config) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !shareEnabled || cfg.SharePath == "" {
		m.stopAllLocked(cfg)
		return m.status
	}

	guard, err := fsguard.New(cfg.SharePath)
	if err != nil {
		m.stopAllLocked(cfg)
		reason := "共享文件夹不可用：" + err.Error()
		if cfg.Protocols.HTTP.Enabled {
			m.status.HTTP.Status = StatusError
			m.status.HTTP.Reason = reason
		}
		if cfg.Protocols.WebDAV.Enabled {
			m.status.WebDAV.Status = StatusError
			m.status.WebDAV.Reason = reason
		}
		if cfg.Protocols.SFTP.Enabled {
			m.status.SFTP.Status = StatusError
			m.status.SFTP.Reason = reason
		}
		m.logWarn("协议启动失败：%s", reason)
		return m.status
	}

	root := guard.Root()
	m.status.HTTP = m.applyOneLocked("HTTP", m.http, cfg.Protocols.HTTP,
		guard, root, m.applied.http, m.applied.root, m.applied.valid && m.applied.shareEnabled)
	m.status.WebDAV = m.applyOneLocked("WebDAV", m.webdav, cfg.Protocols.WebDAV,
		guard, root, m.applied.webdav, m.applied.root, m.applied.valid && m.applied.shareEnabled)
	m.status.SFTP = m.applyOneLocked("SFTP", m.sftp, cfg.Protocols.SFTP,
		guard, root, m.applied.sftp, m.applied.root, m.applied.valid && m.applied.shareEnabled)

	m.applied = appliedState{
		valid:        true,
		shareEnabled: true,
		root:         root,
		http:         cfg.Protocols.HTTP,
		webdav:       cfg.Protocols.WebDAV,
		sftp:         cfg.Protocols.SFTP,
	}
	return m.status
}

func (m *Manager) applyOneLocked(
	name string,
	server manageable,
	desired config.Protocol,
	guard *fsguard.Guard,
	root string,
	previous config.Protocol,
	previousRoot string,
	previousShareEnabled bool,
) Status {
	status := Status{Enabled: desired.Enabled, Port: desired.Port, Status: StatusStopped}
	if !desired.Enabled {
		server.Stop()
		return status
	}

	// 配置未变且仍在运行时不重启，避免修改其他协议时中断正在进行的传输。
	if previousShareEnabled && previousRoot == root && previous.Port == desired.Port &&
		previous.Enabled && server.Running() {
		status.Status = StatusRunning
		return status
	}

	server.Stop()
	if err := server.Start(desired.Port, guard); err != nil {
		status.Status = StatusError
		status.Reason = err.Error()
		m.logWarn("%s 启动失败：%v", name, err)
		return status
	}
	status.Status = StatusRunning
	m.logInfo("%s 已启动，端口 %d", name, desired.Port)
	return status
}

// StopAll 停止全部协议，用于共享关闭、共享文件夹失效和应用退出。
func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg := config.Config{Protocols: config.Protocols{
		HTTP:   config.Protocol{Enabled: m.status.HTTP.Enabled, Port: m.status.HTTP.Port},
		WebDAV: config.Protocol{Enabled: m.status.WebDAV.Enabled, Port: m.status.WebDAV.Port},
		SFTP:   config.Protocol{Enabled: m.status.SFTP.Enabled, Port: m.status.SFTP.Port},
	}}
	m.stopAllLocked(cfg)
}

// Snapshot 返回当前三个协议的状态。
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

func (m *Manager) stopAllLocked(cfg config.Config) {
	m.http.Stop()
	m.webdav.Stop()
	m.sftp.Stop()
	m.status = Snapshot{
		HTTP:   Status{Enabled: cfg.Protocols.HTTP.Enabled, Port: cfg.Protocols.HTTP.Port, Status: StatusStopped},
		WebDAV: Status{Enabled: cfg.Protocols.WebDAV.Enabled, Port: cfg.Protocols.WebDAV.Port, Status: StatusStopped},
		SFTP:   Status{Enabled: cfg.Protocols.SFTP.Enabled, Port: cfg.Protocols.SFTP.Port, Status: StatusStopped},
	}
	m.applied = appliedState{
		valid:        true,
		shareEnabled: false,
		http:         cfg.Protocols.HTTP,
		webdav:       cfg.Protocols.WebDAV,
		sftp:         cfg.Protocols.SFTP,
	}
}

func (m *Manager) logInfo(format string, args ...any) {
	if m.logger != nil {
		m.logger.Infof(format, args...)
	}
}

func (m *Manager) logWarn(format string, args ...any) {
	if m.logger != nil {
		m.logger.Warnf(format, args...)
	}
}
