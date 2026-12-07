package protocols

import (
	"errors"
	"testing"

	"com.innershare.app/internal/config"
	"com.innershare.app/internal/fsguard"
)

type fakeServer struct {
	running  bool
	port     int
	starts   int
	stops    int
	startErr error
}

func (f *fakeServer) Start(port int, _ *fsguard.Guard) error {
	f.starts++
	f.port = port
	if f.startErr != nil {
		f.running = false
		return f.startErr
	}
	f.running = true
	return nil
}

func (f *fakeServer) Stop() {
	f.stops++
	f.running = false
}

func (f *fakeServer) Running() bool { return f.running }
func (f *fakeServer) Port() int     { return f.port }

func TestManagerOnlyRestartsAffectedProtocols(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default()
	cfg.SharePath = root
	cfg.ShareEnabled = true
	cfg.Protocols.HTTP = config.Protocol{Enabled: true, Port: 10080}
	cfg.Protocols.WebDAV = config.Protocol{Enabled: true, Port: 10081}
	cfg.Protocols.SFTP = config.Protocol{Enabled: true, Port: 10022}

	httpServer := &fakeServer{}
	davServer := &fakeServer{}
	sftpServer := &fakeServer{}
	manager := newManager(httpServer, davServer, sftpServer, nil)

	statuses := manager.Apply(true, cfg)
	if statuses.HTTP.Status != StatusRunning || statuses.WebDAV.Status != StatusRunning || statuses.SFTP.Status != StatusRunning {
		t.Fatalf("首次启动状态不正确: %+v", statuses)
	}
	if httpServer.starts != 1 || davServer.starts != 1 || sftpServer.starts != 1 {
		t.Fatalf("首次启动次数不正确: %d/%d/%d", httpServer.starts, davServer.starts, sftpServer.starts)
	}

	// 只改 HTTP 端口：只有 HTTP 重启。
	cfg.Protocols.HTTP.Port = 10090
	statuses = manager.Apply(true, cfg)
	if statuses.HTTP.Port != 10090 || statuses.HTTP.Status != StatusRunning {
		t.Fatalf("HTTP 新端口未生效: %+v", statuses.HTTP)
	}
	if httpServer.starts != 2 || davServer.starts != 1 || sftpServer.starts != 1 {
		t.Fatalf("只应重启 HTTP: http=%d webdav=%d sftp=%d", httpServer.starts, davServer.starts, sftpServer.starts)
	}

	// 取消 WebDAV：只停止 WebDAV。
	cfg.Protocols.WebDAV.Enabled = false
	statuses = manager.Apply(true, cfg)
	if statuses.WebDAV.Status != StatusStopped {
		t.Fatalf("WebDAV 应停止: %+v", statuses.WebDAV)
	}
	if httpServer.starts != 2 || davServer.starts != 1 || sftpServer.starts != 1 {
		t.Fatalf("取消 WebDAV 不应重启其他协议: http=%d webdav=%d sftp=%d", httpServer.starts, davServer.starts, sftpServer.starts)
	}
	if davServer.stops == 0 {
		t.Fatal("WebDAV 没有被停止")
	}

	// 重新启用 WebDAV：只启动 WebDAV。
	cfg.Protocols.WebDAV.Enabled = true
	manager.Apply(true, cfg)
	if davServer.starts != 2 || httpServer.starts != 2 || sftpServer.starts != 1 {
		t.Fatalf("重新启用 WebDAV 只应启动它: http=%d webdav=%d sftp=%d", httpServer.starts, davServer.starts, sftpServer.starts)
	}

	// 更换共享目录会重启所有协议。
	cfg.SharePath = t.TempDir()
	manager.Apply(true, cfg)
	if httpServer.starts != 3 || davServer.starts != 3 || sftpServer.starts != 2 {
		t.Fatalf("更换共享目录应重启全部协议: http=%d webdav=%d sftp=%d", httpServer.starts, davServer.starts, sftpServer.starts)
	}

	// 单个协议启动失败不影响其他协议。
	httpServer.startErr = errors.New("端口 10090 已被占用，请换一个端口")
	cfg.Protocols.HTTP.Port = 10091
	statuses = manager.Apply(true, cfg)
	if statuses.HTTP.Status != StatusError || statuses.HTTP.Reason == "" {
		t.Fatalf("HTTP 失败状态不正确: %+v", statuses.HTTP)
	}
	if statuses.WebDAV.Status != StatusRunning || statuses.SFTP.Status != StatusRunning {
		t.Fatalf("其他协议不应受影响: %+v", statuses)
	}
	if davServer.starts != 3 || sftpServer.starts != 2 {
		t.Fatalf("其他协议被意外重启: webdav=%d sftp=%d", davServer.starts, sftpServer.starts)
	}

	// 端口释放后再次保存，失败协议恢复运行。
	httpServer.startErr = nil
	statuses = manager.Apply(true, cfg)
	if statuses.HTTP.Status != StatusRunning {
		t.Fatalf("HTTP 应恢复运行: %+v", statuses.HTTP)
	}

	// 关闭共享总开关会停止全部协议。
	statuses = manager.Apply(false, cfg)
	if statuses.HTTP.Status != StatusStopped || statuses.WebDAV.Status != StatusStopped || statuses.SFTP.Status != StatusStopped {
		t.Fatalf("关闭共享后应全部停止: %+v", statuses)
	}
	if httpServer.running || davServer.running || sftpServer.running {
		t.Fatal("关闭共享后仍有协议在运行")
	}
}

func TestManagerInvalidShareFolderShowsProtocolErrors(t *testing.T) {
	cfg := config.Default()
	cfg.SharePath = "/path/that/does/not/exist/innershare"
	cfg.Protocols.HTTP = config.Protocol{Enabled: true, Port: 10080}
	cfg.Protocols.WebDAV = config.Protocol{Enabled: true, Port: 10081}
	cfg.Protocols.SFTP = config.Protocol{Enabled: false, Port: 10022}

	manager := newManager(&fakeServer{}, &fakeServer{}, &fakeServer{}, nil)
	statuses := manager.Apply(true, cfg)
	if statuses.HTTP.Status != StatusError || statuses.WebDAV.Status != StatusError {
		t.Fatalf("共享目录无效时协议应显示错误: %+v", statuses)
	}
	if statuses.HTTP.Reason == "" || statuses.WebDAV.Reason == "" {
		t.Fatalf("错误原因不能为空: %+v", statuses)
	}
	if statuses.SFTP.Status != StatusStopped {
		t.Fatalf("未启用的 SFTP 应保持停止: %+v", statuses.SFTP)
	}
}
