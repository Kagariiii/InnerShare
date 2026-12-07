// Package httpshare 提供给手机或普通浏览器使用的 HTTP 文件页面。
//
// 页面使用 HTTP Basic 认证，所有 HTML/CSS 都内嵌在 Go 代码里，不依赖任何外部
// 资源。所有文件操作都经过 fsguard，因此越界路径、非法文件名和 .part 临时文件
// 规则与设备通道完全一致。
package httpshare

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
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
)

// Server 是 HTTP 浏览器访问服务。
type Server struct {
	auth   *auth.Auth
	logger *logx.Logger

	mu         sync.Mutex
	httpServer *http.Server
	listener   net.Listener
	port       int

	guard atomic.Pointer[fsguard.Guard]
}

// New 创建 HTTP 服务。调用 Start 之前不会监听端口。
func New(authService *auth.Auth, logger *logx.Logger) *Server {
	return &Server{auth: authService, logger: logger}
}

// Start 在 0.0.0.0:port 上监听 HTTP，并把共享根目录切换到 guard。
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
		return errors.New("HTTP 服务已经在运行")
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
	s.listener = privatenet.Wrap(listener)
	s.httpServer = server
	s.port = port
	s.guard.Store(guard)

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
					err = fmt.Errorf("HTTP 服务发生 panic：%v", value)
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
		s.logWarn("HTTP 服务监听意外停止：%v，2 秒后尝试重新监听", err)
		time.Sleep(2 * time.Second)

		s.mu.Lock()
		if s.httpServer != server || s.listener == nil {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		raw, listenErr := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
		if listenErr != nil {
			s.logWarn("HTTP 服务重新监听端口 %d 失败：%v", port, listenErr)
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

// Stop 停止 HTTP 服务并释放端口。可以重复调用。
func (s *Server) Stop() {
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

// ServeHTTP 处理浏览器请求。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")

	if r.URL.Path == "/favicon.ico" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.guard.Load() == nil {
		http.Error(w, "共享已关闭", http.StatusServiceUnavailable)
		return
	}

	ip, ok := s.authenticate(w, r)
	if !ok {
		return
	}

	switch r.URL.Path {
	case "/", "/browse":
		s.handleBrowse(w, r, ip)
	case "/download":
		s.handleDownload(w, r, ip)
	case "/upload":
		s.handleUpload(w, r, ip)
	case "/mkdir":
		s.handleMkdir(w, r, ip)
	default:
		http.NotFound(w, r)
	}
}

// authenticate 校验 HTTP Basic 认证，失败计数由 auth 统一管理。
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	ip := privatenet.ClientIP(r.RemoteAddr)
	username, password, ok := r.BasicAuth()
	if !ok {
		s.challenge(w)
		writePlainError(w, http.StatusUnauthorized, "需要登录")
		return ip, false
	}
	if err := s.auth.Authenticate(ip, username, password); err != nil {
		var locked *auth.LockedError
		if errors.As(err, &locked) {
			s.logWarn("HTTP 认证被锁定：来源 %s", ip)
			writePlainError(w, http.StatusTooManyRequests, locked.Error())
			return ip, false
		}
		s.challenge(w)
		s.logWarn("HTTP 认证失败：来源 %s", ip)
		writePlainError(w, http.StatusUnauthorized, "用户名或密码错误")
		return ip, false
	}
	return ip, true
}

func (s *Server) challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="`+auth.DigestRealm+`", charset="UTF-8"`)
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writePlainError(w, http.StatusMethodNotAllowed, "请求方法不支持")
		return
	}
	rel, err := parseSharePath(r.URL.Query().Get("path"))
	if err != nil {
		s.logOperation(ip, "list", r.URL.Query().Get("path"), err)
		s.renderError(w, http.StatusForbidden, err.Error())
		return
	}
	data, err := s.pageData(rel)
	if err != nil {
		s.logOperation(ip, "list", displayPath(rel), err)
		s.renderError(w, statusForGuardError(err), fsguard.AsError(err).Message)
		return
	}
	data.Notice = strings.TrimSpace(r.URL.Query().Get("notice"))
	s.logOperation(ip, "list", displayPath(rel), nil)
	s.render(w, http.StatusOK, data)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writePlainError(w, http.StatusMethodNotAllowed, "请求方法不支持")
		return
	}
	rel, err := parseSharePath(r.URL.Query().Get("path"))
	if err != nil {
		s.logOperation(ip, "download", r.URL.Query().Get("path"), err)
		writePlainError(w, statusForGuardError(err), fsguard.AsError(err).Message)
		return
	}
	if rel == "" {
		writePlainError(w, http.StatusBadRequest, "请指定要下载的文件")
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writePlainError(w, http.StatusServiceUnavailable, "共享已关闭")
		return
	}
	info, err := guard.Stat(rel)
	if err != nil {
		s.logOperation(ip, "download", displayPath(rel), err)
		writePlainError(w, statusForGuardError(err), fsguard.AsError(err).Message)
		return
	}
	if info.IsDir() {
		writePlainError(w, http.StatusBadRequest, "文件夹不能直接下载")
		return
	}
	file, err := guard.Open(rel)
	if err != nil {
		s.logOperation(ip, "download", displayPath(rel), err)
		writePlainError(w, statusForGuardError(err), fsguard.AsError(err).Message)
		return
	}
	defer file.Close()

	contentType := mime.TypeByExtension(path.Ext(info.Name()))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if disposition := mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}); disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	s.logOperation(ip, "download", displayPath(rel), nil)
	// ServeContent 负责 Range、If-Range、Last-Modified 和 416 响应。
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writePlainError(w, http.StatusMethodNotAllowed, "请求方法不支持")
		return
	}
	baseRel, err := parseSharePath(r.URL.Query().Get("path"))
	if err != nil {
		s.logOperation(ip, "upload", r.URL.Query().Get("path"), err)
		s.renderError(w, statusForGuardError(err), fsguard.AsError(err).Message)
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writePlainError(w, http.StatusServiceUnavailable, "共享已关闭")
		return
	}
	// 确认目标目录存在且是文件夹。
	if _, err := guard.List(baseRel); err != nil {
		s.logOperation(ip, "upload", displayPath(baseRel), err)
		s.renderError(w, statusForGuardError(err), fsguard.AsError(err).Message)
		return
	}

	reader, err := r.MultipartReader()
	if err != nil {
		s.renderError(w, http.StatusBadRequest, "上传内容格式不正确")
		return
	}

	uploaded := 0
	var problems []string
	for {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			problems = append(problems, "读取上传内容失败")
			break
		}
		if part.FormName() != "files" {
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			continue
		}
		name := uploadName(part.FileName())
		if name == "" {
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			continue
		}
		upload, createErr := guard.CreateUpload(joinRel(baseRel, name), fsguard.ConflictRename)
		if createErr != nil {
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			problems = append(problems, name+"："+fsguard.AsError(createErr).Message)
			continue
		}
		_, copyErr := io.Copy(upload, part)
		_ = part.Close()
		if copyErr != nil {
			upload.Abort()
			problems = append(problems, name+"：上传中断")
			continue
		}
		finalName, commitErr := upload.Commit()
		if commitErr != nil {
			problems = append(problems, name+"："+fsguard.AsError(commitErr).Message)
			continue
		}
		uploaded++
		s.logOperationInfo(ip, "upload", displayPath(joinRel(baseRel, finalName)), fmt.Sprintf("bytes=%d", upload.Size()))
	}

	if uploaded == 0 {
		message := "没有选择文件"
		if len(problems) > 0 {
			message = strings.Join(problems, "；")
		}
		s.logOperation(ip, "upload", displayPath(baseRel), errors.New(message))
		s.renderErrorWithPage(w, baseRel, message)
		return
	}

	notice := fmt.Sprintf("已上传 %d 个文件", uploaded)
	if len(problems) > 0 {
		notice += "；" + strings.Join(problems, "；")
	}
	query := url.Values{}
	query.Set("path", displayPath(baseRel))
	query.Set("notice", notice)
	w.Header().Set("Location", "/browse?"+query.Encode())
	w.WriteHeader(http.StatusSeeOther)
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request, ip string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writePlainError(w, http.StatusMethodNotAllowed, "请求方法不支持")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, http.StatusBadRequest, "表单内容格式不正确")
		return
	}
	baseRel, err := parseSharePath(r.FormValue("path"))
	if err != nil {
		s.renderError(w, statusForGuardError(err), fsguard.AsError(err).Message)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		s.renderErrorWithPage(w, baseRel, "请填写文件夹名称")
		return
	}
	guard := s.guard.Load()
	if guard == nil {
		writePlainError(w, http.StatusServiceUnavailable, "共享已关闭")
		return
	}
	if err := guard.Mkdir(joinRel(baseRel, name)); err != nil {
		s.logOperation(ip, "mkdir", displayPath(joinRel(baseRel, name)), err)
		s.renderErrorWithPage(w, baseRel, fsguard.AsError(err).Message)
		return
	}
	s.logOperation(ip, "mkdir", displayPath(joinRel(baseRel, name)), nil)
	query := url.Values{}
	query.Set("path", displayPath(baseRel))
	query.Set("notice", "文件夹已创建")
	http.Redirect(w, r, "/browse?"+query.Encode(), http.StatusSeeOther)
}

func (s *Server) pageData(rel string) (pageData, error) {
	guard := s.guard.Load()
	if guard == nil {
		return pageData{}, &fsguard.Error{Code: fsguard.CodeShareDisabled, Message: "共享已关闭"}
	}
	entries, err := guard.List(rel)
	if err != nil {
		return pageData{}, err
	}

	data := pageData{
		Title:      "InnerShare · " + displayPath(rel),
		Current:    displayPath(rel),
		PathValue:  displayPath(rel),
		UploadHref: "/upload?path=" + url.QueryEscape(displayPath(rel)),
		MkdirHref:  "/mkdir",
	}
	data.Breadcrumb = append(data.Breadcrumb, crumb{Name: "全部文件", Href: browseHref("")})
	if rel != "" {
		parts := strings.Split(rel, "/")
		for index, part := range parts {
			segment := strings.Join(parts[:index+1], "/")
			data.Breadcrumb = append(data.Breadcrumb, crumb{Name: part, Href: browseHref(segment)})
		}
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		data.HasParent = true
		data.ParentHref = browseHref(parent)
	}

	for _, entry := range entries {
		entryRel := joinRel(rel, entry.Name)
		view := entryView{
			Name:    entry.Name,
			IsDir:   entry.IsDir,
			Icon:    "📄",
			ModTime: entry.ModTime.Local().Format("2006-01-02 15:04"),
			Size:    humanSize(entry.Size),
		}
		if entry.IsDir {
			view.Icon = "📁"
			view.Href = browseHref(entryRel)
		} else {
			view.Href = downloadHref(entryRel)
		}
		data.Entries = append(data.Entries, view)
	}
	return data, nil
}

func (s *Server) renderError(w http.ResponseWriter, status int, message string) {
	data := pageData{
		Title:      "InnerShare · 出错了",
		Current:    "/",
		PathValue:  "/",
		UploadHref: "/upload?path=%2F",
		MkdirHref:  "/mkdir",
		Error:      message,
		Breadcrumb: []crumb{{Name: "全部文件", Href: browseHref("")}},
	}
	s.render(w, status, data)
}

func (s *Server) renderErrorWithPage(w http.ResponseWriter, rel, message string) {
	data, err := s.pageData(rel)
	if err != nil {
		s.renderError(w, statusForGuardError(err), message)
		return
	}
	data.Error = message
	s.render(w, http.StatusBadRequest, data)
}

func (s *Server) render(w http.ResponseWriter, status int, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'")
	w.WriteHeader(status)
	if err := pageTemplate.Execute(w, data); err != nil {
		s.logWarn("HTTP 页面渲染失败：%v", err)
	}
}

func (s *Server) logOperation(ip, operation, relPath string, err error) {
	if err != nil {
		s.logWarn("HTTP %s %s path=%s 失败：%v", ip, operation, relPath, err)
		return
	}
	s.logInfo("HTTP %s %s path=%s", ip, operation, relPath)
}

func (s *Server) logOperationInfo(ip, operation, relPath, detail string) {
	s.logInfo("HTTP %s %s path=%s %s", ip, operation, relPath, detail)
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

// parseSharePath 把网页参数转换为 fsguard 需要的相对路径。
// 参数约定："", "/" 表示根目录；其他值去掉开头的 "/" 后交给 fsguard 校验。
func parseSharePath(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", &fsguard.Error{Code: fsguard.CodeInvalidName, Message: "路径包含非法字符"}
	}
	value := strings.TrimSpace(raw)
	if value == "" || value == "/" {
		return "", nil
	}
	value = strings.TrimLeft(value, "/")
	if value == "" {
		return "", nil
	}
	return value, nil
}

func uploadName(raw string) string {
	name := strings.ReplaceAll(raw, `\`, "/")
	name = path.Base(name)
	if name == "." || name == "/" {
		return ""
	}
	return name
}

func joinRel(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func displayPath(rel string) string {
	if rel == "" {
		return "/"
	}
	return "/" + strings.TrimPrefix(rel, "/")
}

func browseHref(rel string) string {
	return "/browse?path=" + url.QueryEscape(displayPath(rel))
}

func downloadHref(rel string) string {
	return "/download?path=" + url.QueryEscape(displayPath(rel))
}

func humanSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		value /= 1024
		if value < 1024 {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return fmt.Sprintf("%.1f PB", value/1024)
}

func statusForGuardError(err error) int {
	switch fsguard.AsError(err).Code {
	case fsguard.CodeNotFound:
		return http.StatusNotFound
	case fsguard.CodeOutsideShare, fsguard.CodePermissionDenied:
		return http.StatusForbidden
	case fsguard.CodeInvalidName:
		return http.StatusBadRequest
	case fsguard.CodeNoSpace:
		return http.StatusInsufficientStorage
	default:
		return http.StatusInternalServerError
	}
}

func writePlainError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, message+"\n")
}

type crumb struct {
	Name string
	Href string
}

type entryView struct {
	Name    string
	Href    string
	Icon    string
	IsDir   bool
	Size    string
	ModTime string
}

type pageData struct {
	Title      string
	Current    string
	Breadcrumb []crumb
	Entries    []entryView
	UploadHref string
	MkdirHref  string
	PathValue  string
	Notice     string
	Error      string
	HasParent  bool
	ParentHref string
}

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.Title}}</title>
<style>
:root{color-scheme:light dark;--bg:#f3f4f6;--surface:#ffffff;--text:#20242a;--muted:#6b7280;--line:#e5e7eb;--accent:#1f6feb;--accent-soft:#e8f0fe;--danger:#b42318;--danger-soft:#fee4e2;--ok:#067647;--ok-soft:#dcfae6}
@media (prefers-color-scheme:dark){:root{--bg:#0f141a;--surface:#182028;--text:#e8edf3;--muted:#9aa7b4;--line:#2b3742;--accent:#6ea8ff;--accent-soft:#1d2f4a;--danger:#ff8a80;--danger-soft:#3b1d1d;--ok:#7ee2a8;--ok-soft:#173525}}
*{box-sizing:border-box}
html{-webkit-text-size-adjust:100%}
body{margin:0;background:var(--bg);color:var(--text);font:15px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
.top{padding:18px 16px 10px;background:var(--surface);border-bottom:1px solid var(--line)}
.brand{display:flex;align-items:center;gap:12px;max-width:780px;margin:0 auto}
.logo{display:grid;place-items:center;width:38px;height:38px;border-radius:11px;background:var(--accent);color:#fff;font-weight:700;font-size:14px;letter-spacing:.5px}
.brand h1{margin:0;font-size:17px}
.brand p{margin:1px 0 0;color:var(--muted);font-size:12px}
main{max-width:780px;margin:0 auto;padding:14px 16px 30px}
.crumbs{display:flex;flex-wrap:wrap;align-items:center;gap:4px;margin:2px 0 14px;color:var(--muted);font-size:13px;word-break:break-all}
.crumbs a{color:var(--accent);text-decoration:none}
.crumbs a:last-child{color:var(--text);font-weight:600}
.notice,.error{padding:11px 13px;border-radius:10px;margin-bottom:12px;font-size:13px;word-break:break-word}
.notice{background:var(--ok-soft);color:var(--ok)}
.error{background:var(--danger-soft);color:var(--danger)}
.actions{display:flex;flex-wrap:wrap;gap:10px;margin-bottom:14px}
.actions form{display:flex;align-items:center;gap:8px;margin:0}
.file-pick{position:relative;display:inline-flex}
.file-pick input{position:absolute;inset:0;width:100%;opacity:0;cursor:pointer}
.file-pick span,.actions button{display:inline-flex;align-items:center;min-height:38px;padding:0 16px;border:1px solid var(--line);border-radius:9px;background:var(--surface);color:var(--text);font-size:14px;font-weight:600;cursor:pointer}
.actions button{border-color:var(--accent);background:var(--accent);color:#fff}
.actions input[type=text],.actions input[name=name]{min-width:170px;height:38px;padding:0 12px;border:1px solid var(--line);border-radius:9px;background:var(--surface);color:var(--text);font-size:14px}
.files{list-style:none;margin:0;padding:0;border:1px solid var(--line);border-radius:12px;background:var(--surface);overflow:hidden}
.file+.file{border-top:1px solid var(--line)}
.file a{display:flex;align-items:center;gap:11px;min-height:56px;padding:8px 14px;color:inherit;text-decoration:none}
.file a:active{background:var(--accent-soft)}
.file .icon{flex:0 0 26px;font-size:20px;text-align:center}
.file .name{flex:1;min-width:0;word-break:break-all}
.file.dir .name{font-weight:600}
.file .meta{flex:0 0 auto;color:var(--muted);font-size:11px;white-space:nowrap}
.file.parent .name{color:var(--accent);font-weight:600}
.empty{padding:26px 16px;text-align:center;color:var(--muted);font-size:13px}
footer{max-width:780px;margin:0 auto;padding:0 16px 26px;color:var(--muted);font-size:11px;text-align:center}
@media (max-width:520px){
 .actions{align-items:stretch}
 .actions form{width:100%}
 .file-pick,.file-pick span,.actions button{flex:1;justify-content:center}
 .actions input[name=name]{flex:1;min-width:0}
 .file .meta{font-size:10px}
}
</style>
</head>
<body>
<header class="top"><div class="brand"><span class="logo">IS</span><div><h1>InnerShare</h1><p>局域网文件共享 · {{.Current}}</p></div></div></header>
<main>
<nav class="crumbs" aria-label="当前路径">{{range .Breadcrumb}}<span>{{if not (eq .Name "全部文件")}}/{{end}}</span><a href="{{.Href}}">{{.Name}}</a>{{end}}</nav>
{{if .Notice}}<div class="notice">{{.Notice}}</div>{{end}}
{{if .Error}}<div class="error">{{.Error}}</div>{{end}}
<section class="actions">
<form method="post" enctype="multipart/form-data" action="{{.UploadHref}}">
<label class="file-pick"><input type="file" name="files" multiple required><span>选择文件</span></label>
<button type="submit">上传到当前文件夹</button>
</form>
<form method="post" action="{{.MkdirHref}}">
<input type="hidden" name="path" value="{{.PathValue}}">
<input type="text" name="name" maxlength="255" placeholder="新建文件夹名称" required>
<button type="submit">新建文件夹</button>
</form>
</section>
<ul class="files">
{{if .HasParent}}<li class="file parent"><a href="{{.ParentHref}}"><span class="icon">↑</span><span class="name">返回上一级</span><span class="meta"></span></a></li>{{end}}
{{range .Entries}}<li class="file{{if .IsDir}} dir{{end}}"><a href="{{.Href}}"><span class="icon">{{.Icon}}</span><span class="name">{{.Name}}</span><span class="meta">{{if .IsDir}}文件夹{{else}}{{.Size}} · {{.ModTime}}{{end}}</span></a></li>{{else}}<li class="empty">这个文件夹是空的。</li>{{end}}
</ul>
</main>
<footer>由 InnerShare 提供 · 仅在局域网内可访问</footer>
</body>
</html>
`))
