package peer

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/logx"
)

const (
	// MaxJSONBody 限制 mkdir/rename/delete 的 JSON 请求体大小。
	MaxJSONBody int64 = 1 << 20
	// defaultRealm 是 Basic 认证的 realm。
	defaultRealm = "InnerShare"
)

// Options 是设备通道服务端的依赖。
type Options struct {
	Certificate *Certificate
	Auth        *auth.Auth
	Logger      *logx.Logger
	DeviceID    string
	DeviceName  string
	Version     string
}

// Server 是 InnerShare 设备通道 HTTPS 服务端。
//
// 共享关闭时服务端可以继续监听：/api/info 仍可访问，其余接口返回 SHARE_DISABLED。
type Server struct {
	options Options

	identityMu sync.RWMutex
	deviceID   string
	deviceName string

	mu         sync.Mutex
	httpServer *http.Server
	listener   net.Listener
	port       int

	guard   atomic.Pointer[fsguard.Guard]
	enabled atomic.Bool
}

// NewServer 创建服务端，但不监听端口。
func NewServer(options Options) (*Server, error) {
	if options.Certificate == nil || len(options.Certificate.TLSCertificate.Certificate) == 0 {
		return nil, errors.New("设备通道证书未初始化")
	}
	if options.Auth == nil {
		return nil, errors.New("设备通道认证服务未初始化")
	}
	return &Server{
		options:    options,
		deviceID:   options.DeviceID,
		deviceName: options.DeviceName,
	}, nil
}

// SetIdentity 更新 /api/info 返回的设备信息。
func (s *Server) SetIdentity(deviceID, deviceName string) {
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	s.deviceID = deviceID
	s.deviceName = deviceName
}

// Start 在 0.0.0.0:port 上开始监听 HTTPS，并把共享根目录切换到 guard。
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
		return errors.New("设备通道已经在运行")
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

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{s.options.Certificate.TLSCertificate},
		MinVersion:   tls.VersionTLS12,
	}
	server := &http.Server{
		Handler:           s,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	s.listener = listener
	s.httpServer = server
	s.port = port
	s.guard.Store(guard)
	s.enabled.Store(true)

	go s.serveLoop(server, listener, port)
	return nil
}

// serveLoop 负责 HTTPS 监听。ServeTLS 因底层错误退出时自动重新监听，
// 让长时间运行的设备通道在网卡/系统异常后恢复；Stop 后不会重启。
func (s *Server) serveLoop(server *http.Server, listener net.Listener, port int) {
	for {
		var err error
		func() {
			defer func() {
				if value := recover(); value != nil {
					err = fmt.Errorf("设备通道服务发生 panic：%v", value)
					s.logWarn("%v", err)
				}
			}()
			err = server.ServeTLS(&privateListener{Listener: listener}, "", "")
		}()

		s.mu.Lock()
		stopping := s.httpServer != server || s.listener == nil
		s.mu.Unlock()
		if stopping || errors.Is(err, http.ErrServerClosed) {
			return
		}
		s.logWarn("设备通道监听意外停止：%v，2 秒后尝试重新监听", err)
		time.Sleep(2 * time.Second)

		s.mu.Lock()
		if s.httpServer != server || s.listener == nil {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		newListener, listenErr := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
		if listenErr != nil {
			s.logWarn("设备通道重新监听端口 %d 失败：%v", port, listenErr)
			continue
		}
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

// SetEnabled 控制共享是否开放。关闭时保留监听，只保留 /api/info。
func (s *Server) SetEnabled(enabled bool) {
	s.enabled.Store(enabled)
}

// Enabled 报告共享是否开放。
func (s *Server) Enabled() bool { return s.enabled.Load() }

// Port 返回当前监听端口；未运行时返回 0。
func (s *Server) Port() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port
}

// Running 报告监听是否处于运行状态。
func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listener != nil
}

// Stop 停止 HTTPS 监听并释放端口。
func (s *Server) Stop() {
	s.enabled.Store(false)

	s.mu.Lock()
	server := s.httpServer
	listener := s.listener
	s.httpServer = nil
	s.listener = nil
	s.port = 0
	s.guard.Store(nil)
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

// ServeHTTP 分发设备通道接口。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestPath := r.URL.Path
	if requestPath == "/api/info" {
		s.handleInfo(w, r)
		return
	}

	if !s.enabled.Load() {
		writeError(w, http.StatusForbidden, fsguard.CodeShareDisabled, "共享已关闭")
		return
	}

	switch requestPath {
	case "/api/list", "/api/file", "/api/upload", "/api/mkdir", "/api/rename", "/api/delete":
	default:
		writeError(w, http.StatusNotFound, fsguard.CodeNotFound, "接口不存在")
		return
	}

	ip, ok := s.authenticate(w, r)
	if !ok {
		return
	}

	switch requestPath {
	case "/api/list":
		s.handleList(w, r, ip)
	case "/api/file":
		s.handleDownload(w, r, ip)
	case "/api/upload":
		s.handleUpload(w, r, ip)
	case "/api/mkdir":
		s.handleMkdir(w, r, ip)
	case "/api/rename":
		s.handleRename(w, r, ip)
	case "/api/delete":
		s.handleDelete(w, r, ip)
	}
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, fsguard.CodeInternal, "请求方法不支持")
		return
	}
	s.identityMu.RLock()
	deviceID := s.deviceID
	deviceName := s.deviceName
	s.identityMu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"deviceId":     deviceID,
		"deviceName":   deviceName,
		"os":           runtime.GOOS,
		"appVersion":   s.options.Version,
		"shareEnabled": s.enabled.Load(),
	})
}

// authenticate 校验 Basic 认证并返回来源 IP。锁定与失败计数由 auth 统一管理。
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	ip := clientIP(r.RemoteAddr)
	username, password, ok := r.BasicAuth()
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="`+defaultRealm+`"`)
		s.logWarn("设备通道认证失败：来源 %s，未提供认证信息", ip)
		writeError(w, http.StatusUnauthorized, fsguard.CodeAuthFailed, "用户名或密码错误")
		return ip, false
	}
	err := s.options.Auth.Authenticate(ip, username, password)
	if err != nil {
		var locked *auth.LockedError
		if errors.As(err, &locked) {
			s.logWarn("设备通道认证被锁定：来源 %s", ip)
			writeError(w, http.StatusTooManyRequests, fsguard.CodeLocked, locked.Error())
			return ip, false
		}
		s.logWarn("设备通道认证失败：来源 %s", ip)
		w.Header().Set("WWW-Authenticate", `Basic realm="`+defaultRealm+`"`)
		writeError(w, http.StatusUnauthorized, fsguard.CodeAuthFailed, "用户名或密码错误")
		return ip, false
	}
	return ip, true
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, fsguard.CodeInternal, "请求方法不支持")
		return
	}
	relPath, err := apiRelPath(r.URL.Query().Get("path"))
	if err != nil {
		s.writeGuardError(w, err)
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writeError(w, http.StatusServiceUnavailable, fsguard.CodeShareDisabled, "共享已关闭")
		return
	}
	entries, err := guard.List(relPath)
	if err != nil {
		s.logOperation(ip, "list", relPath, err)
		s.writeGuardError(w, err)
		return
	}
	s.logOperation(ip, "list", relPath, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    displayPath(relPath),
		"entries": entries,
	})
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, fsguard.CodeInternal, "请求方法不支持")
		return
	}
	relPath, err := apiRelPath(r.URL.Query().Get("path"))
	if err != nil {
		s.writeGuardError(w, err)
		return
	}
	if relPath == "" {
		writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "请指定要下载的文件")
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writeError(w, http.StatusServiceUnavailable, fsguard.CodeShareDisabled, "共享已关闭")
		return
	}
	info, err := guard.Stat(relPath)
	if err != nil {
		s.logOperation(ip, "download", relPath, err)
		s.writeGuardError(w, err)
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "文件夹不能通过该接口下载")
		return
	}
	file, err := guard.Open(relPath)
	if err != nil {
		s.logOperation(ip, "download", relPath, err)
		s.writeGuardError(w, err)
		return
	}
	defer file.Close()

	contentType := mime.TypeByExtension(filepath.Ext(info.Name()))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	s.logOperation(ip, "download", relPath, nil)
	// ServeContent 负责 Range、If-Range、Last-Modified 和 416 响应。
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, fsguard.CodeInternal, "请求方法不支持")
		return
	}
	relPath, err := apiRelPath(r.URL.Query().Get("path"))
	if err != nil {
		s.writeGuardError(w, err)
		return
	}
	if relPath == "" {
		writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "请指定上传目标文件")
		return
	}
	conflict, err := fsguard.ParseConflict(r.URL.Query().Get("conflict"))
	if err != nil {
		s.writeGuardError(w, err)
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writeError(w, http.StatusServiceUnavailable, fsguard.CodeShareDisabled, "共享已关闭")
		return
	}
	upload, err := guard.CreateUpload(relPath, conflict)
	if err != nil {
		s.logOperation(ip, "upload", relPath, err)
		s.writeGuardError(w, err)
		return
	}
	if r.Body == nil {
		upload.Abort()
		writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "请求体为空")
		return
	}
	written, copyErr := io.Copy(upload, r.Body)
	if copyErr != nil {
		upload.Abort()
		s.logOperation(ip, "upload", relPath, copyErr)
		s.writeGuardError(w, copyErr)
		return
	}
	finalName, commitErr := upload.Commit()
	if commitErr != nil {
		s.logOperation(ip, "upload", relPath, commitErr)
		s.writeGuardError(w, commitErr)
		return
	}
	if written != upload.Size() {
		written = upload.Size()
	}
	s.logOperationInfo(ip, "upload", relPath, fmt.Sprintf("bytes=%d name=%s", written, finalName))
	writeJSON(w, http.StatusCreated, map[string]any{
		"name": finalName,
		"size": written,
		"path": joinDisplayPath(path.Dir(relPath), finalName),
	})
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, fsguard.CodeInternal, "请求方法不支持")
		return
	}
	var input struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeGuardError(w, err)
		return
	}
	relPath, err := apiRelPath(input.Path)
	if err != nil {
		s.writeGuardError(w, err)
		return
	}
	if relPath == "" {
		writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "请指定文件夹名称")
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writeError(w, http.StatusServiceUnavailable, fsguard.CodeShareDisabled, "共享已关闭")
		return
	}
	if err := guard.Mkdir(relPath); err != nil {
		s.logOperation(ip, "mkdir", relPath, err)
		s.writeGuardError(w, err)
		return
	}
	s.logOperation(ip, "mkdir", relPath, nil)
	writeJSON(w, http.StatusCreated, map[string]any{"path": displayPath(relPath)})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, fsguard.CodeInternal, "请求方法不支持")
		return
	}
	var input struct {
		Path    string `json:"path"`
		NewName string `json:"newName"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeGuardError(w, err)
		return
	}
	relPath, err := apiRelPath(input.Path)
	if err != nil {
		s.writeGuardError(w, err)
		return
	}
	if relPath == "" {
		writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "不能重命名共享根目录")
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writeError(w, http.StatusServiceUnavailable, fsguard.CodeShareDisabled, "共享已关闭")
		return
	}
	if err := guard.Rename(relPath, input.NewName); err != nil {
		s.logOperation(ip, "rename", relPath, err)
		s.writeGuardError(w, err)
		return
	}
	s.logOperationInfo(ip, "rename", relPath, "newName="+input.NewName)
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    joinDisplayPath(path.Dir(relPath), input.NewName),
		"newName": input.NewName,
	})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, fsguard.CodeInternal, "请求方法不支持")
		return
	}
	var input struct {
		Paths []string `json:"paths"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeGuardError(w, err)
		return
	}
	if len(input.Paths) == 0 {
		writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "请选择要删除的项目")
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writeError(w, http.StatusServiceUnavailable, fsguard.CodeShareDisabled, "共享已关闭")
		return
	}
	deleted := 0
	for _, rawPath := range input.Paths {
		relPath, err := apiRelPath(rawPath)
		if err != nil {
			s.writeGuardError(w, err)
			return
		}
		if relPath == "" {
			writeError(w, http.StatusBadRequest, fsguard.CodeInvalidName, "不能删除共享根目录")
			return
		}
		if err := guard.Remove(relPath); err != nil {
			s.logOperation(ip, "delete", relPath, err)
			s.writeGuardError(w, err)
			return
		}
		s.logOperation(ip, "delete", relPath, nil)
		deleted++
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) writeGuardError(w http.ResponseWriter, err error) {
	guardErr := fsguard.AsError(err)
	status := statusForCode(guardErr.Code)
	writeError(w, status, guardErr.Code, guardErr.Message)
}

func statusForCode(code string) int {
	switch code {
	case fsguard.CodeAuthFailed:
		return http.StatusUnauthorized
	case fsguard.CodeLocked:
		return http.StatusTooManyRequests
	case fsguard.CodeNotFound:
		return http.StatusNotFound
	case fsguard.CodeExists:
		return http.StatusConflict
	case fsguard.CodeInvalidName:
		return http.StatusBadRequest
	case fsguard.CodeOutsideShare, fsguard.CodeShareDisabled:
		return http.StatusForbidden
	case fsguard.CodeNoSpace:
		return http.StatusInsufficientStorage
	case fsguard.CodePermissionDenied:
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Code: code, Message: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxJSONBody))
	if err := decoder.Decode(target); err != nil {
		return &fsguard.Error{Code: fsguard.CodeInvalidName, Message: "请求内容格式不正确"}
	}
	return nil
}

// apiRelPath 把接口路径转换为 fsguard 需要的相对路径。
// 接口约定 path 以 "/" 开头表示共享根目录下的路径；fsguard 自身拒绝绝对路径。
func apiRelPath(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", &fsguard.Error{Code: fsguard.CodeInvalidName, Message: "路径包含非法字符"}
	}
	value := strings.TrimSpace(raw)
	if value == "" || value == "/" {
		return "", nil
	}
	if strings.HasPrefix(value, "//") {
		return "", &fsguard.Error{Code: fsguard.CodeOutsideShare, Message: "路径超出共享文件夹范围"}
	}
	if strings.HasPrefix(value, "/") {
		value = strings.TrimPrefix(value, "/")
	}
	return value, nil
}

func displayPath(relPath string) string {
	if relPath == "" {
		return "/"
	}
	return "/" + strings.TrimPrefix(relPath, "/")
}

func joinDisplayPath(dir, name string) string {
	if dir == "" || dir == "." || dir == "/" {
		return "/" + name
	}
	return "/" + strings.Trim(strings.TrimPrefix(dir, "/"), "/") + "/" + name
}

func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

// privateListener 只接受蓝图允许的局域网私有来源，其余连接直接关闭。
type privateListener struct {
	net.Listener
}

func (l *privateListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if isAllowedSource(conn.RemoteAddr()) {
			return conn, nil
		}
		_ = conn.Close()
	}
}

func isAllowedSource(addr net.Addr) bool {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		host = addr.String()
	}
	ip := net.ParseIP(host)
	return isPrivateIP(ip)
}

// isPrivateIP 实现蓝图第二部分第 5 节的来源限制。
func isPrivateIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4.IsLoopback() ||
			ip4[0] == 10 ||
			(ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) ||
			(ip4[0] == 192 && ip4[1] == 168) ||
			(ip4[0] == 169 && ip4[1] == 254)
	}
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return true
	}
	// fc00::/7 唯一本地地址。
	return len(ip) == net.IPv6len && (ip[0]&0xfe) == 0xfc
}

func (s *Server) logOperation(ip, operation, relPath string, err error) {
	if err != nil {
		s.logWarn("设备通道 %s %s path=%s 失败：%v", ip, operation, displayPath(relPath), err)
		return
	}
	s.logInfo("设备通道 %s %s path=%s", ip, operation, displayPath(relPath))
}

func (s *Server) logOperationInfo(ip, operation, relPath, detail string) {
	s.logInfo("设备通道 %s %s path=%s %s", ip, operation, displayPath(relPath), detail)
}

func (s *Server) logInfo(format string, args ...any) {
	if s.options.Logger != nil {
		s.options.Logger.Infof(format, args...)
	}
}

func (s *Server) logWarn(format string, args ...any) {
	if s.options.Logger != nil {
		s.options.Logger.Warnf(format, args...)
	}
}
