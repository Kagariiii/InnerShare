// Package sftpshare 使用 golang.org/x/crypto/ssh + github.com/pkg/sftp 提供 SFTP 服务。
//
// 根目录 "/" 映射为共享文件夹，所有文件操作都委托给 fsguard。只接受密码认证、
// 只提供 sftp 子系统；shell、exec、端口转发和 X11 转发都会被拒绝。
package sftpshare

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/logx"
	"com.innershare.app/internal/privatenet"
	"com.innershare.app/internal/supervise"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Server 是 SFTP 服务。
type Server struct {
	auth   *auth.Auth
	logger *logx.Logger
	dir    string

	mu       sync.Mutex
	listener net.Listener
	port     int
	signers  []ssh.Signer
	conns    map[net.Conn]struct{}

	guard atomic.Pointer[fsguard.Guard]
}

// New 创建 SFTP 服务。dir 是保存 sftp-host-key 的配置目录。
func New(authService *auth.Auth, logger *logx.Logger, dir string) *Server {
	return &Server{auth: authService, logger: logger, dir: dir, conns: make(map[net.Conn]struct{})}
}

// Start 在 0.0.0.0:port 上监听 SSH，并接受 SFTP 子系统请求。
func (s *Server) Start(port int, guard *fsguard.Guard) error {
	if guard == nil {
		return errors.New("共享文件夹未初始化")
	}
	if port < 1 || port > 65535 {
		return errors.New("端口号无效")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return errors.New("SFTP 服务已经在运行")
	}
	if len(s.signers) == 0 {
		signers, err := LoadOrCreateHostKeys(s.dir)
		if err != nil {
			return err
		}
		s.signers = signers
	}

	listener, err := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return fmt.Errorf("端口 %d 已被占用，请换一个端口", port)
		}
		if errors.Is(err, syscall.EACCES) {
			return fmt.Errorf("没有权限监听端口 %d，请换一个端口", port)
		}
		return fmt.Errorf("无法监听端口 %d：%v", port, err)
	}

	config := &ssh.ServerConfig{
		ServerVersion:    "SSH-2.0-InnerShare",
		PasswordCallback: s.passwordCallback,
		// FileZilla 的“交互式”登录方式使用 keyboard-interactive。这里仍然只接受
		// 密码，只是把客户端弹出的密码提示接到同一套认证与失败锁定上。
		KeyboardInteractiveCallback: s.keyboardInteractiveCallback,
	}
	for _, signer := range s.signers {
		config.AddHostKey(signer)
	}

	s.listener = privatenet.Wrap(listener)
	s.port = port
	s.conns = make(map[net.Conn]struct{})
	s.guard.Store(guard)

	go s.acceptLoop(s.listener, config)
	return nil
}

// Stop 停止监听并关闭所有活动连接。可以重复调用。
func (s *Server) Stop() {
	s.mu.Lock()
	listener := s.listener
	conns := s.conns
	s.listener = nil
	s.port = 0
	s.conns = make(map[net.Conn]struct{})
	s.guard.Store(nil)
	s.mu.Unlock()

	if listener != nil {
		_ = listener.Close()
	}
	for conn := range conns {
		_ = conn.Close()
	}
}

// Running 报告监听是否处于运行状态。
func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listener != nil
}

// Port 返回当前监听端口；未运行时返回 0。
func (s *Server) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

func (s *Server) acceptLoop(listener net.Listener, config *ssh.ServerConfig) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			s.logWarn("SFTP 监听意外停止：%v，2 秒后尝试重新监听", err)
			time.Sleep(2 * time.Second)

			s.mu.Lock()
			current := s.listener
			port := s.port
			s.mu.Unlock()
			if current == nil || current != listener {
				return
			}
			raw, listenErr := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
			if listenErr != nil {
				s.logWarn("SFTP 重新监听端口 %d 失败：%v", port, listenErr)
				continue
			}
			replacement := privatenet.Wrap(raw)
			s.mu.Lock()
			if s.listener != listener {
				s.mu.Unlock()
				_ = replacement.Close()
				return
			}
			s.listener = replacement
			s.mu.Unlock()
			listener = replacement
			continue
		}
		supervise.Go(s.logger, "SFTP 连接", func() {
			s.handleConn(conn, config)
		})
	}
}

func (s *Server) handleConn(conn net.Conn, config *ssh.ServerConfig) {
	if !s.registerConn(conn) {
		_ = conn.Close()
		return
	}
	defer func() {
		s.unregisterConn(conn)
		_ = conn.Close()
	}()

	// 限制 SSH 握手/认证阶段的总时长，避免半开连接长期占用 goroutine。
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	sshConn, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		ip := privatenet.ClientIP(conn.RemoteAddr().String())
		s.logWarn("SFTP 连接认证失败：来源 %s，%v", ip, err)
		return
	}
	_ = conn.SetDeadline(time.Time{})
	defer sshConn.Close()

	ip := privatenet.ClientIP(conn.RemoteAddr().String())
	s.logInfo("SFTP %s 登录成功，用户 %s", ip, sshConn.User())

	supervise.Go(s.logger, "SFTP 全局请求", func() {
		s.handleGlobalRequests(requests)
	})

	for newChannel := range channels {
		if newChannel.ChannelType() != "session" {
			// 拒绝 direct-tcpip / forwarded-tcpip / x11 等所有非会话通道。
			_ = newChannel.Reject(ssh.UnknownChannelType, "只支持 SFTP 会话")
			continue
		}
		channel, channelRequests, acceptErr := newChannel.Accept()
		if acceptErr != nil {
			continue
		}
		supervise.Go(s.logger, "SFTP 会话", func() {
			s.handleSession(channel, channelRequests, ip)
		})
	}
}

func (s *Server) registerConn(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

func (s *Server) unregisterConn(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, conn)
}

// handleGlobalRequests 拒绝 tcpip-forward 等端口转发请求。
func (s *Server) handleGlobalRequests(requests <-chan *ssh.Request) {
	for request := range requests {
		switch request.Type {
		case "keepalive@openssh.com", "no-more-sessions@openssh.com":
			_ = request.Reply(true, nil)
		default:
			_ = request.Reply(false, nil)
		}
	}
}

func (s *Server) handleSession(channel ssh.Channel, requests <-chan *ssh.Request, ip string) {
	defer channel.Close()
	for request := range requests {
		switch request.Type {
		case "subsystem":
			var payload struct {
				Name string
			}
			if err := ssh.Unmarshal(request.Payload, &payload); err != nil || payload.Name != "sftp" {
				_ = request.Reply(false, nil)
				return
			}
			_ = request.Reply(true, nil)
			guard := s.guard.Load()
			if guard == nil {
				return
			}
			handler := &handlers{guard: guard, logger: s.logger, ip: ip}
			server := sftp.NewRequestServer(channel, sftp.Handlers{
				FileGet:  handler,
				FilePut:  handler,
				FileCmd:  handler,
				FileList: handler,
			})
			if err := server.Serve(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				s.logWarn("SFTP 会话结束：来源 %s，%v", ip, err)
			}
			return
		case "env", "window-change":
			// 环境变量和窗口变化不影响文件传输，直接确认。
			_ = request.Reply(true, nil)
		default:
			// shell、exec、pty-req、x11-req、auth-agent-req 等全部拒绝。
			_ = request.Reply(false, nil)
		}
	}
}

func (s *Server) passwordCallback(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
	ip := privatenet.ClientIP(conn.RemoteAddr().String())
	if err := s.auth.Authenticate(ip, conn.User(), string(password)); err != nil {
		var locked *auth.LockedError
		if errors.As(err, &locked) {
			s.logWarn("SFTP 认证被锁定：来源 %s", ip)
		} else {
			s.logWarn("SFTP 认证失败：来源 %s", ip)
		}
		return nil, err
	}
	return nil, nil
}

func (s *Server) keyboardInteractiveCallback(conn ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
	answers, err := challenge("InnerShare", "请输入共享访问密码", []string{"密码: "}, []bool{false})
	if err != nil {
		return nil, err
	}
	if len(answers) == 0 {
		return nil, errors.New("未提供密码")
	}
	return s.passwordCallback(conn, []byte(answers[0]))
}

func (s *Server) logInfo(format string, args ...any) {
	if s.logger != nil {
		s.logger.Infof(format, args...)
	}
}

func (s *Server) logWarn(format string, args ...any) {
	if s.logger != nil {
		s.logger.Warnf(format, args...)
	}
}
