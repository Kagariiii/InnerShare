// Package webdavshare 提供供访达、Windows 资源管理器和文件 App 使用的 WebDAV 服务。
//
// 认证同时支持 Digest（realm=InnerShare，使用配置中保存的 HA1）和 Basic。
// 这是为了兼容 Windows 资源管理器：它在未加密 HTTP 上默认拒绝 Basic。
// 所有文件操作都通过 fsguard，访达生成的 ._* 和 .DS_Store 会被过滤且不写入磁盘。
package webdavshare

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/logx"
	"com.innershare.app/internal/privatenet"

	"golang.org/x/net/webdav"
)

// Server 是 WebDAV 服务。
type Server struct {
	auth   *auth.Auth
	logger *logx.Logger

	now         func() time.Time
	serverID    string
	nonceSecret []byte

	mu         sync.Mutex
	httpServer *http.Server
	listener   net.Listener
	port       int

	handler atomic.Pointer[webdav.Handler]
}

// New 创建 WebDAV 服务。调用 Start 之前不会监听端口。
func New(authService *auth.Auth, logger *logx.Logger) *Server {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		// crypto/rand 在正常系统上不会失败；仍然保证 secret 非空。
		for index := range secret {
			secret[index] = byte(index*31 + 17)
		}
	}
	return &Server{
		auth:        authService,
		logger:      logger,
		now:         time.Now,
		serverID:    hex.EncodeToString(secret[:8]),
		nonceSecret: secret,
	}
}

// Start 在 0.0.0.0:port 上监听 WebDAV。
func (s *Server) Start(port int, guard *fsguard.Guard) error {
	if guard == nil {
		return errors.New("共享文件夹未初始化")
	}
	if port < 1 || port > 65535 {
		return errors.New("端口号无效")
	}

	handler := &webdav.Handler{
		Prefix:     "/",
		FileSystem: newFileSystem(guard),
		LockSystem: webdav.NewMemLS(),
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener != nil {
		return errors.New("WebDAV 服务已经在运行")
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

	server := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	s.handler.Store(handler)
	s.listener = privatenet.Wrap(listener)
	s.httpServer = server
	s.port = port

	wrapped := s.listener
	go s.serveLoop(server, wrapped, port)
	return nil
}

// serveLoop 在监听意外失败时自动重新监听，Stop 后退出。
func (s *Server) serveLoop(server *http.Server, listener net.Listener, port int) {
	for {
		var err error
		func() {
			defer func() {
				if value := recover(); value != nil {
					err = fmt.Errorf("WebDAV 服务发生 panic：%v", value)
					s.logWarn("%v", err)
				}
			}()
			err = server.Serve(listener)
		}()

		s.mu.Lock()
		stopping := s.httpServer != server || s.listener == nil
		s.mu.Unlock()
		if stopping || errors.Is(err, http.ErrServerClosed) {
			return
		}
		s.logWarn("WebDAV 服务监听意外停止：%v，2 秒后尝试重新监听", err)
		time.Sleep(2 * time.Second)

		s.mu.Lock()
		if s.httpServer != server || s.listener == nil {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		raw, listenErr := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
		if listenErr != nil {
			s.logWarn("WebDAV 服务重新监听端口 %d 失败：%v", port, listenErr)
			continue
		}
		newListener := privatenet.Wrap(raw)
		s.mu.Lock()
		if s.httpServer != server || s.listener == nil {
			s.mu.Unlock()
			_ = newListener.Close()
			return
		}
		s.listener = newListener
		s.mu.Unlock()
		listener = newListener
	}
}

// Stop 停止 WebDAV 服务并释放端口。可以重复调用。
func (s *Server) Stop() {
	s.mu.Lock()
	server := s.httpServer
	listener := s.listener
	s.httpServer = nil
	s.listener = nil
	s.port = 0
	s.handler.Store(nil)
	s.mu.Unlock()

	if server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = server.Shutdown(ctx)
		cancel()
		_ = server.Close()
	}
	if listener != nil {
		_ = listener.Close()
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

// ServeHTTP 先处理认证，再交给 x/net/webdav。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")

	handler := s.handler.Load()
	if handler == nil {
		http.Error(w, "共享已关闭", http.StatusServiceUnavailable)
		return
	}

	// Windows 资源管理器在挂载前会先发送未认证的 OPTIONS 探测能力。
	// OPTIONS 不读取文件内容，因此不要求认证。
	if r.Method == http.MethodOptions {
		handler.ServeHTTP(w, r)
		return
	}

	ip := privatenet.ClientIP(r.RemoteAddr)
	if !s.authenticate(w, r, ip) {
		return
	}

	// 浏览器直接打开 WebDAV 地址时给出一页中文说明，而不是 x/net/webdav 的
	// “405 Method Not Allowed”。真正的 WebDAV 客户端不会发送 Accept: text/html。
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		(r.URL.Path == "/" || r.URL.Path == "") &&
		strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(webdavLandingPage))
		}
		s.logInfo("WebDAV %s GET path=/ 显示浏览器提示页", ip)
		return
	}

	recorder := &statusRecorder{ResponseWriter: w}
	handler.ServeHTTP(recorder, r)
	s.logRequest(ip, r, recorder.status)
}

func (s *Server) logRequest(ip string, r *http.Request, status int) {
	rel := "/" + strings.TrimPrefix(r.URL.Path, "/")
	if rel == "" {
		rel = "/"
	}
	if status >= 400 {
		s.logWarn("WebDAV %s %s path=%s status=%d", ip, r.Method, rel, status)
		return
	}
	s.logInfo("WebDAV %s %s path=%s status=%d", ip, r.Method, rel, status)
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

// statusRecorder 只用于日志记录响应状态，不改变响应行为。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(data)
}

// webdavLandingPage 只在浏览器直接访问 WebDAV 根地址时显示。
const webdavLandingPage = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>InnerShare WebDAV</title>
<style>
:root{color-scheme:light dark;--bg:#f3f4f6;--surface:#fff;--text:#20242a;--muted:#6b7280;--line:#e5e7eb;--accent:#1f6feb}
@media (prefers-color-scheme:dark){:root{--bg:#0f141a;--surface:#182028;--text:#e8edf3;--muted:#9aa7b4;--line:#2b3742;--accent:#6ea8ff}}
*{box-sizing:border-box}
body{margin:0;padding:28px 18px;background:var(--bg);color:var(--text);font:15px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
main{max-width:620px;margin:0 auto;padding:26px 24px;border:1px solid var(--line);border-radius:16px;background:var(--surface)}
h1{margin:0 0 6px;font-size:20px}
p{color:var(--muted);margin:8px 0}
h2{margin:22px 0 6px;font-size:14px}
ul{margin:6px 0;padding-left:20px;color:var(--text)}
li{margin:4px 0}
code{padding:2px 6px;border-radius:6px;background:var(--bg);font-family:ui-monospace,SFMono-Regular,Menlo,monospace}
.note{margin-top:22px;padding-top:16px;border-top:1px solid var(--line);font-size:13px}
</style>
</head>
<body>
<main>
<h1>这是 InnerShare 的 WebDAV 地址</h1>
<p>WebDAV 不能像普通网页一样在浏览器里浏览文件，请用文件管理器连接。</p>
<h2>macOS 访达</h2>
<ul>
<li>菜单“前往 → 连接服务器”</li>
<li>输入当前地址，例如 <code>http://192.168.1.5:45281</code></li>
<li>用户名和密码与 InnerShare“我的共享”页一致</li>
</ul>
<h2>Windows 资源管理器</h2>
<ul>
<li>“此电脑”右键 → “映射网络驱动器”</li>
<li>输入同一个 WebDAV 地址，勾选使用其他凭据后输入账号密码</li>
</ul>
<h2>手机 / iPad / Apple TV 影视库</h2>
<ul>
<li>在 Infuse、VidHub 等 App 中选择“添加 WebDAV / 网络存储”</li>
<li>地址填当前 WebDAV 地址，端口按页面显示填写</li>
<li>用户名和密码与 InnerShare“我的共享”页一致</li>
<li>影视播放会使用 Range 分段读取，无需额外设置</li>
</ul>
<p class="note">如果只是想在浏览器里浏览、下载或上传文件，请改用 InnerShare 的 HTTP 协议地址。</p>
</main>
</body>
</html>
`
