package protocols_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/config"
	"com.innershare.app/internal/protocols"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	testUser     = "innershare"
	testPassword = "password123"
)

type testEnvironment struct {
	manager  *protocols.Manager
	store    *config.Store
	root     string
	secret   string
	cfg      config.Config
	httpBase string
	davBase  string
	sftpAddr string
}

func newTestEnvironment(t *testing.T) *testEnvironment {
	t.Helper()
	parent := t.TempDir()
	root := filepath.Join(parent, "share")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "顶层文件.txt"), []byte("hello-http"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "子目录")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "子文件.txt"), []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(parent, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("TOP-SECRET-DO-NOT-LEAK"), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authService := auth.New(store)
	if err := authService.SetPassword(testUser, testPassword); err != nil {
		t.Fatal(err)
	}

	httpPort := freePort(t)
	davPort := freePort(t)
	sftpPort := freePort(t)
	cfg := store.Snapshot()
	cfg.ShareEnabled = true
	cfg.SharePath = root
	cfg.Protocols.HTTP = config.Protocol{Enabled: true, Port: httpPort}
	cfg.Protocols.WebDAV = config.Protocol{Enabled: true, Port: davPort}
	cfg.Protocols.SFTP = config.Protocol{Enabled: true, Port: sftpPort}

	manager := protocols.New(authService, nil, store.Dir())
	t.Cleanup(manager.StopAll)
	statuses := manager.Apply(true, cfg)
	if statuses.HTTP.Status != protocols.StatusRunning {
		t.Fatalf("HTTP 未启动: %+v", statuses.HTTP)
	}
	if statuses.WebDAV.Status != protocols.StatusRunning {
		t.Fatalf("WebDAV 未启动: %+v", statuses.WebDAV)
	}
	if statuses.SFTP.Status != protocols.StatusRunning {
		t.Fatalf("SFTP 未启动: %+v", statuses.SFTP)
	}

	return &testEnvironment{
		manager:  manager,
		store:    store,
		root:     root,
		secret:   secretPath,
		cfg:      cfg,
		httpBase: fmt.Sprintf("http://127.0.0.1:%d", httpPort),
		davBase:  fmt.Sprintf("http://127.0.0.1:%d", davPort),
		sftpAddr: fmt.Sprintf("127.0.0.1:%d", sftpPort),
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	return port
}

func httpRequest(t *testing.T, client *http.Client, method, rawURL string, body io.Reader, contentType string) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(method, rawURL, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	request.SetBasicAuth(testUser, testPassword)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s 请求失败: %v", method, rawURL, err)
	}
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return response, data
}

func TestHTTPBrowseDownloadUploadMkdirAndTraversal(t *testing.T) {
	env := newTestEnvironment(t)
	client := &http.Client{Timeout: 10 * time.Second}

	// 未认证时浏览器应收到 Basic 登录挑战。
	response, err := client.Get(env.httpBase + "/browse?path=%2F")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未认证状态码 = %d，want 401", response.StatusCode)
	}
	if !strings.Contains(strings.Join(response.Header.Values("WWW-Authenticate"), " "), "Basic") {
		t.Fatalf("缺少 Basic 认证挑战: %v", response.Header.Values("WWW-Authenticate"))
	}

	// 认证后可以浏览目录，并显示中文文件名。
	response, body := httpRequest(t, client, http.MethodGet,
		env.httpBase+"/browse?"+url.Values{"path": {"/"}}.Encode(), nil, "")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("浏览状态码 = %d，响应: %s", response.StatusCode, body)
	}
	if !bytes.Contains(body, []byte("顶层文件.txt")) || !bytes.Contains(body, []byte("子目录")) {
		t.Fatalf("页面缺少目录内容: %s", body)
	}

	// 恶意文件名必须被 HTML 转义。
	malicious := "<img src=x onerror=alert(1)>.txt"
	if err := os.WriteFile(filepath.Join(env.root, malicious), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, body = httpRequest(t, client, http.MethodGet,
		env.httpBase+"/browse?"+url.Values{"path": {"/"}}.Encode(), nil, "")
	if bytes.Contains(body, []byte("<img src=x")) {
		t.Fatalf("文件名未被转义: %s", body)
	}
	if !bytes.Contains(body, []byte("&lt;img src=x onerror=alert(1)&gt;.txt")) {
		t.Fatalf("转义后的文件名不存在: %s", body)
	}

	// 新建文件夹（跟随 303 后应回到目录页）。
	form := url.Values{"path": {"/"}, "name": {"新文件夹"}}
	response, body = httpRequest(t, client, http.MethodPost,
		env.httpBase+"/mkdir", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("新建文件夹状态码 = %d，响应: %s", response.StatusCode, body)
	}
	if info, statErr := os.Stat(filepath.Join(env.root, "新文件夹")); statErr != nil || !info.IsDir() {
		t.Fatalf("新文件夹未创建: %v", statErr)
	}

	// multipart 流式上传，一次选择两个文件。
	var uploadBody bytes.Buffer
	writer := multipart.NewWriter(&uploadBody)
	for name, content := range map[string]string{
		"上传一.txt": "first-file",
		"上传二.txt": "second-file",
	} {
		part, partErr := writer.CreateFormFile("files", name)
		if partErr != nil {
			t.Fatal(partErr)
		}
		_, _ = part.Write([]byte(content))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	uploadURL := env.httpBase + "/upload?" + url.Values{"path": {"/新文件夹"}}.Encode()
	response, body = httpRequest(t, client, http.MethodPost, uploadURL, &uploadBody, writer.FormDataContentType())
	if response.StatusCode != http.StatusOK {
		t.Fatalf("上传状态码 = %d，响应: %s", response.StatusCode, body)
	}
	if data, readErr := os.ReadFile(filepath.Join(env.root, "新文件夹", "上传一.txt")); readErr != nil || string(data) != "first-file" {
		t.Fatalf("上传文件内容不正确: %q, %v", data, readErr)
	}
	if data, readErr := os.ReadFile(filepath.Join(env.root, "新文件夹", "上传二.txt")); readErr != nil || string(data) != "second-file" {
		t.Fatalf("第二个上传文件内容不正确: %q, %v", data, readErr)
	}

	// Range 下载。
	downloadURL := env.httpBase + "/download?" + url.Values{"path": {"/新文件夹/上传一.txt"}}.Encode()
	request, _ := http.NewRequest(http.MethodGet, downloadURL, nil)
	request.Header.Set("Range", "bytes=1-4")
	request.SetBasicAuth(testUser, testPassword)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	rangeBody, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range 状态码 = %d，want 206", response.StatusCode)
	}
	if string(rangeBody) != "irst" {
		t.Fatalf("Range 内容 = %q，want %q", rangeBody, "irst")
	}
	if !strings.Contains(response.Header.Get("Content-Range"), "bytes 1-4/") {
		t.Fatalf("Content-Range 不正确: %q", response.Header.Get("Content-Range"))
	}

	// 越界访问必须被拒绝，且不能泄露共享目录外的内容。
	for _, path := range []string{"/../secret.txt", "../secret.txt", "/../../etc/passwd"} {
		response, body = httpRequest(t, client, http.MethodGet,
			env.httpBase+"/download?"+url.Values{"path": {path}}.Encode(), nil, "")
		if response.StatusCode == http.StatusOK || bytes.Contains(body, []byte("TOP-SECRET")) {
			t.Fatalf("HTTP 越界下载未被拒绝: path=%s status=%d body=%s", path, response.StatusCode, body)
		}
		response, body = httpRequest(t, client, http.MethodGet,
			env.httpBase+"/browse?"+url.Values{"path": {path}}.Encode(), nil, "")
		if response.StatusCode == http.StatusOK || bytes.Contains(body, []byte("TOP-SECRET")) {
			t.Fatalf("HTTP 越界浏览未被拒绝: path=%s status=%d body=%s", path, response.StatusCode, body)
		}
	}

	// .part 临时文件不出现在页面中。
	if err := os.WriteFile(filepath.Join(env.root, ".innershare-upload-test.part"), []byte("temp"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, body = httpRequest(t, client, http.MethodGet,
		env.httpBase+"/browse?"+url.Values{"path": {"/"}}.Encode(), nil, "")
	if bytes.Contains(body, []byte(".innershare-upload-test.part")) {
		t.Fatalf("页面泄露了 .part 临时文件: %s", body)
	}
}

func TestWebDAVBasicFullFlow(t *testing.T) {
	env := newTestEnvironment(t)
	runWebDAVFlow(t, env, "basic")
}

func TestWebDAVDigestFullFlow(t *testing.T) {
	env := newTestEnvironment(t)
	runWebDAVFlow(t, env, "digest")
}

func runWebDAVFlow(t *testing.T, env *testEnvironment, mode string) {
	t.Helper()
	client := &http.Client{Timeout: 15 * time.Second}

	// 预先放一个访达垃圾文件，验证列表会过滤它。
	if err := os.WriteFile(filepath.Join(env.root, ".DS_Store"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}

	response, body := davDo(t, client, env.davBase, mode, "PROPFIND", "/", nil, map[string]string{"Depth": "1"})
	if response.StatusCode != 207 {
		t.Fatalf("[%s] PROPFIND 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	if !bytes.Contains(body, []byte("顶层文件.txt")) {
		t.Fatalf("[%s] PROPFIND 缺少文件: %s", mode, body)
	}
	if bytes.Contains(body, []byte(".DS_Store")) {
		t.Fatalf("[%s] PROPFIND 泄露了 .DS_Store: %s", mode, body)
	}

	response, body = davDo(t, client, env.davBase, mode, "MKCOL", "/davdir", nil, nil)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("[%s] MKCOL 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}

	response, body = davDo(t, client, env.davBase, mode, "PUT", "/davdir/文件.txt", []byte("webdav-content"), nil)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("[%s] PUT 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	if data, err := os.ReadFile(filepath.Join(env.root, "davdir", "文件.txt")); err != nil || string(data) != "webdav-content" {
		t.Fatalf("[%s] PUT 内容不正确: %q, %v", mode, data, err)
	}

	response, body = davDo(t, client, env.davBase, mode, "GET", "/davdir/文件.txt", nil, nil)
	if response.StatusCode != http.StatusOK || string(body) != "webdav-content" {
		t.Fatalf("[%s] GET 状态码 = %d，内容: %s", mode, response.StatusCode, body)
	}

	// PROPPATCH 只检查自定义属性，绝不能把原文件截断。
	proppatch := []byte(`<?xml version="1.0" encoding="utf-8"?>
<D:propertyupdate xmlns:D="DAV:" xmlns:Z="urn:schemas-microsoft-com:">
  <D:set><D:prop><Z:Win32LastModifiedTime>0</Z:Win32LastModifiedTime></D:prop></D:set>
</D:propertyupdate>`)
	response, body = davDo(t, client, env.davBase, mode, "PROPPATCH", "/davdir/文件.txt", proppatch,
		map[string]string{"Content-Type": "text/xml; charset=utf-8"})
	if response.StatusCode != 207 {
		t.Fatalf("[%s] PROPPATCH 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	response, body = davDo(t, client, env.davBase, mode, "GET", "/davdir/文件.txt", nil, nil)
	if response.StatusCode != http.StatusOK || string(body) != "webdav-content" {
		t.Fatalf("[%s] PROPPATCH 破坏了文件内容: status=%d body=%q", mode, response.StatusCode, body)
	}

	response, body = davDo(t, client, env.davBase, mode, "PROPFIND", "/davdir/文件.txt", nil, map[string]string{"Depth": "0"})
	if response.StatusCode != 207 {
		t.Fatalf("[%s] 文件 PROPFIND 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}

	// 同目录重命名。
	destination := env.davBase + "/davdir/改名.txt"
	response, body = davDo(t, client, env.davBase, mode, "MOVE", "/davdir/文件.txt", nil,
		map[string]string{"Destination": destination, "Overwrite": "T"})
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent {
		t.Fatalf("[%s] MOVE 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	if _, err := os.Stat(filepath.Join(env.root, "davdir", "改名.txt")); err != nil {
		t.Fatalf("[%s] MOVE 后目标文件不存在: %v", mode, err)
	}

	// 跨目录移动，访达和资源管理器也会用到这种 MOVE。
	response, body = davDo(t, client, env.davBase, mode, "MKCOL", "/davdir2", nil, nil)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("[%s] 第二个 MKCOL 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	response, body = davDo(t, client, env.davBase, mode, "MOVE", "/davdir/改名.txt", nil,
		map[string]string{"Destination": env.davBase + "/davdir2/移动后.txt", "Overwrite": "T"})
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent {
		t.Fatalf("[%s] 跨目录 MOVE 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	if data, err := os.ReadFile(filepath.Join(env.root, "davdir2", "移动后.txt")); err != nil || string(data) != "webdav-content" {
		t.Fatalf("[%s] 跨目录 MOVE 内容不正确: %q, %v", mode, data, err)
	}

	// 访达垃圾文件：PUT 返回成功但不写入磁盘。
	response, body = davDo(t, client, env.davBase, mode, "PUT", "/._resource.txt", []byte("appledouble"), nil)
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent {
		t.Fatalf("[%s] PUT ._ 文件状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	if _, err := os.Stat(filepath.Join(env.root, "._resource.txt")); !os.IsNotExist(err) {
		t.Fatalf("[%s] ._ 文件被写入磁盘: %v", mode, err)
	}
	response, body = davDo(t, client, env.davBase, mode, "PUT", "/.DS_Store", []byte("new-junk"), nil)
	if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent {
		t.Fatalf("[%s] PUT .DS_Store 状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	if data, _ := os.ReadFile(filepath.Join(env.root, ".DS_Store")); string(data) != "junk" {
		t.Fatalf("[%s] .DS_Store 被覆盖: %q", mode, data)
	}

	response, body = davDo(t, client, env.davBase, mode, "DELETE", "/davdir2/移动后.txt", nil, nil)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("[%s] DELETE 文件状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	response, body = davDo(t, client, env.davBase, mode, "DELETE", "/davdir2", nil, nil)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("[%s] DELETE 文件夹状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}
	response, body = davDo(t, client, env.davBase, mode, "DELETE", "/davdir", nil, nil)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("[%s] DELETE 第一个文件夹状态码 = %d，响应: %s", mode, response.StatusCode, body)
	}

	// 越界访问：不得返回共享目录外的内容。
	for _, path := range []string{"/../secret.txt", "/../../etc/passwd"} {
		response, body = davDo(t, client, env.davBase, mode, "PROPFIND", path, nil, map[string]string{"Depth": "0"})
		if response.StatusCode == 207 || bytes.Contains(body, []byte("TOP-SECRET")) {
			t.Fatalf("[%s] WebDAV 越界 PROPFIND 未被拒绝: path=%s status=%d body=%s", mode, path, response.StatusCode, body)
		}
		response, body = davDo(t, client, env.davBase, mode, "GET", path, nil, nil)
		if response.StatusCode == http.StatusOK || bytes.Contains(body, []byte("TOP-SECRET")) {
			t.Fatalf("[%s] WebDAV 越界 GET 未被拒绝: path=%s status=%d body=%s", mode, path, response.StatusCode, body)
		}
	}
}

func davDo(t *testing.T, client *http.Client, base, mode, method, requestPath string, body []byte, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	newRequest := func(authorization string) *http.Request {
		request, err := http.NewRequest(method, base+requestPath, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		if authorization != "" {
			request.Header.Set("Authorization", authorization)
		}
		return request
	}

	if mode == "basic" {
		request := newRequest("")
		request.SetBasicAuth(testUser, testPassword)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(response.Body)
		response.Body.Close()
		return response, data
	}

	// Digest：先发一次未认证请求拿到 nonce，再按 RFC 2617 计算响应。
	probe := newRequest("")
	probeResponse, err := client.Do(probe)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, probeResponse.Body)
	probeResponse.Body.Close()
	if probeResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("Digest 探测状态码 = %d，want 401", probeResponse.StatusCode)
	}
	nonce := digestNonce(t, probeResponse)
	granted := newRequest(digestAuthorization(method, newRequest("").URL.RequestURI(), nonce))
	response, err := client.Do(granted)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		t.Fatalf("Digest 认证失败: %s", data)
	}
	return response, data
}

func digestNonce(t *testing.T, response *http.Response) string {
	t.Helper()
	for _, value := range response.Header.Values("WWW-Authenticate") {
		if !strings.HasPrefix(strings.ToLower(value), "digest ") {
			continue
		}
		for _, part := range strings.Split(value[len("Digest "):], ",") {
			pieces := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(pieces) != 2 {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(pieces[0]))
			paramValue := strings.Trim(strings.TrimSpace(pieces[1]), `"`)
			if key == "nonce" {
				return paramValue
			}
		}
	}
	t.Fatalf("缺少 Digest nonce: %v", response.Header.Values("WWW-Authenticate"))
	return ""
}

func digestAuthorization(method, uri, nonce string) string {
	ha1 := auth.DigestHA1(testUser, testPassword)
	ha2 := md5Text(method + ":" + uri)
	nc := "00000001"
	cnonce := "0123456789abcdef"
	response := md5Text(ha1 + ":" + nonce + ":" + nc + ":" + cnonce + ":auth:" + ha2)
	return fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s", qop=auth, nc=%s, cnonce="%s", response="%s"`,
		testUser, auth.DigestRealm, nonce, uri, nc, cnonce, response)
}

func md5Text(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

func TestSFTPListUploadDownloadRenameDeleteAndShellRejected(t *testing.T) {
	env := newTestEnvironment(t)
	clientConfig := &ssh.ClientConfig{
		User:            testUser,
		Auth:            []ssh.AuthMethod{ssh.Password(testPassword)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
	sshClient, err := ssh.Dial("tcp", env.sftpAddr, clientConfig)
	if err != nil {
		t.Fatalf("SFTP SSH 连接失败: %v", err)
	}
	defer sshClient.Close()

	ftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		t.Fatalf("SFTP 子系统失败: %v", err)
	}
	defer ftpClient.Close()

	entries, err := ftpClient.ReadDir("/")
	if err != nil {
		t.Fatalf("SFTP 列目录失败: %v", err)
	}
	found := false
	for _, entry := range entries {
		if entry.Name() == "顶层文件.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("SFTP 目录缺少顶层文件: %+v", entries)
	}

	upload, err := ftpClient.Create("/上传.txt")
	if err != nil {
		t.Fatalf("SFTP 创建上传文件失败: %v", err)
	}
	if _, err := upload.Write([]byte("sftp-content")); err != nil {
		t.Fatalf("SFTP 写入失败: %v", err)
	}
	if err := upload.Close(); err != nil {
		t.Fatalf("SFTP 关闭上传文件失败: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(env.root, "上传.txt")); err != nil || string(data) != "sftp-content" {
		t.Fatalf("SFTP 上传结果不正确: %q, %v", data, err)
	}

	download, err := ftpClient.Open("/上传.txt")
	if err != nil {
		t.Fatalf("SFTP 打开下载文件失败: %v", err)
	}
	data, err := io.ReadAll(download)
	download.Close()
	if err != nil || string(data) != "sftp-content" {
		t.Fatalf("SFTP 下载内容不正确: %q, %v", data, err)
	}

	if err := ftpClient.Rename("/上传.txt", "/改名.txt"); err != nil {
		t.Fatalf("SFTP 重命名失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.root, "改名.txt")); err != nil {
		t.Fatalf("SFTP 重命名后文件不存在: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.root, "上传.txt")); !os.IsNotExist(err) {
		t.Fatalf("SFTP 重命名后旧文件仍存在: %v", err)
	}

	if err := ftpClient.Mkdir("/sftp目录"); err != nil {
		t.Fatalf("SFTP 新建文件夹失败: %v", err)
	}
	if err := ftpClient.Remove("/改名.txt"); err != nil {
		t.Fatalf("SFTP 删除文件失败: %v", err)
	}
	if err := ftpClient.RemoveDirectory("/sftp目录"); err != nil {
		t.Fatalf("SFTP 删除文件夹失败: %v", err)
	}

	// FileZilla 的“交互式”登录使用 keyboard-interactive，同样只接受密码。
	interactiveConfig := *clientConfig
	interactiveConfig.Auth = []ssh.AuthMethod{ssh.KeyboardInteractive(
		func(name, instruction string, questions []string, echos []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for index := range answers {
				answers[index] = testPassword
			}
			return answers, nil
		})}
	interactiveClient, err := ssh.Dial("tcp", env.sftpAddr, &interactiveConfig)
	if err != nil {
		t.Fatalf("SFTP keyboard-interactive 登录失败: %v", err)
	}
	interactiveFTP, err := sftp.NewClient(interactiveClient)
	if err != nil {
		interactiveClient.Close()
		t.Fatalf("SFTP keyboard-interactive 子系统失败: %v", err)
	}
	if _, err := interactiveFTP.ReadDir("/"); err != nil {
		t.Fatalf("SFTP keyboard-interactive 列目录失败: %v", err)
	}
	interactiveFTP.Close()
	interactiveClient.Close()

	// 兼容只支持 ECDSA 主机密钥的客户端（FileZilla、ES 文件浏览器等）。
	ecdsaConfig := *clientConfig
	ecdsaConfig.HostKeyAlgorithms = []string{"ecdsa-sha2-nistp256"}
	ecdsaClient, err := ssh.Dial("tcp", env.sftpAddr, &ecdsaConfig)
	if err != nil {
		t.Fatalf("SFTP ECDSA 主机密钥连接失败: %v", err)
	}
	ecdsaFTP, err := sftp.NewClient(ecdsaClient)
	if err != nil {
		ecdsaClient.Close()
		t.Fatalf("SFTP ECDSA 子系统失败: %v", err)
	}
	if _, err := ecdsaFTP.ReadDir("/"); err != nil {
		t.Fatalf("SFTP ECDSA 列目录失败: %v", err)
	}
	ecdsaFTP.Close()
	ecdsaClient.Close()

	// 越界访问：根目录映射为共享文件夹，任何尝试都不得读到外部 secret。
	for _, path := range []string{"/../secret.txt", "/../../etc/passwd"} {
		handle, openErr := ftpClient.Open(path)
		if openErr != nil {
			continue
		}
		leaked, _ := io.ReadAll(handle)
		handle.Close()
		if bytes.Contains(leaked, []byte("TOP-SECRET")) || bytes.Contains(leaked, []byte("root:")) {
			t.Fatalf("SFTP 越界读取泄露内容: path=%s data=%q", path, leaked)
		}
	}

	// shell 必须被拒绝。
	session, err := sshClient.NewSession()
	if err == nil {
		shellErr := session.Shell()
		session.Close()
		if shellErr == nil {
			t.Fatal("SFTP 服务器接受了 shell 请求")
		}
	}
	// exec 必须被拒绝。
	session, err = sshClient.NewSession()
	if err == nil {
		execErr := session.Run("id")
		session.Close()
		if execErr == nil {
			t.Fatal("SFTP 服务器接受了 exec 请求")
		}
	}
	// 端口转发必须被拒绝。
	if listener, listenErr := sshClient.Listen("tcp", "127.0.0.1:0"); listenErr == nil {
		listener.Close()
		t.Fatal("SFTP 服务器接受了端口转发请求")
	} else if !strings.Contains(listenErr.Error(), "forward") && !strings.Contains(listenErr.Error(), "prohibited") {
		t.Logf("端口转发被拒绝（错误信息：%v）", listenErr)
	}

	// 主机密钥权限和类型。
	keyPath := filepath.Join(env.store.Dir(), "sftp-host-key")
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("主机密钥不存在: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("主机密钥权限 = %o，want 0600", info.Mode().Perm())
	}
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(keyData)
	if err != nil {
		t.Fatalf("主机密钥无法解析: %v", err)
	}
	publicKey, ok := signer.PublicKey().(ssh.CryptoPublicKey)
	if !ok {
		t.Fatalf("主机密钥不是 CryptoPublicKey")
	}
	if _, ok := publicKey.CryptoPublicKey().(ed25519.PublicKey); !ok {
		t.Fatalf("主机密钥不是 ed25519: %T", publicKey.CryptoPublicKey())
	}

	// ECDSA P-256 主机密钥用于兼容不支持 ed25519 的客户端。
	ecdsaKeyPath := filepath.Join(env.store.Dir(), "sftp-host-key-ecdsa")
	ecdsaInfo, err := os.Stat(ecdsaKeyPath)
	if err != nil {
		t.Fatalf("ECDSA 主机密钥不存在: %v", err)
	}
	if ecdsaInfo.Mode().Perm() != 0o600 {
		t.Fatalf("ECDSA 主机密钥权限 = %o，want 0600", ecdsaInfo.Mode().Perm())
	}
	ecdsaKeyData, err := os.ReadFile(ecdsaKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaSigner, err := ssh.ParsePrivateKey(ecdsaKeyData)
	if err != nil {
		t.Fatalf("ECDSA 主机密钥无法解析: %v", err)
	}
	if ecdsaSigner.PublicKey().Type() != "ecdsa-sha2-nistp256" {
		t.Fatalf("ECDSA 主机密钥类型 = %s", ecdsaSigner.PublicKey().Type())
	}

	rsaKeyPath := filepath.Join(env.store.Dir(), "sftp-host-key-rsa")
	rsaInfo, err := os.Stat(rsaKeyPath)
	if err != nil {
		t.Fatalf("RSA 主机密钥不存在: %v", err)
	}
	if rsaInfo.Mode().Perm() != 0o600 {
		t.Fatalf("RSA 主机密钥权限 = %o，want 0600", rsaInfo.Mode().Perm())
	}
	rsaKeyData, err := os.ReadFile(rsaKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	rsaSigner, err := ssh.ParsePrivateKey(rsaKeyData)
	if err != nil {
		t.Fatalf("RSA 主机密钥无法解析: %v", err)
	}
	if rsaSigner.PublicKey().Type() != "ssh-rsa" {
		t.Fatalf("RSA 主机密钥类型 = %s", rsaSigner.PublicKey().Type())
	}

	// 错误密码必须被拒绝。
	badConfig := *clientConfig
	badConfig.Auth = []ssh.AuthMethod{ssh.Password("wrong-password")}
	if badClient, dialErr := ssh.Dial("tcp", env.sftpAddr, &badConfig); dialErr == nil {
		badClient.Close()
		t.Fatal("错误密码竟然连接成功")
	}
}

func TestManagerPortConflictOnlyAffectsOneProtocol(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "share")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authService := auth.New(store)
	if err := authService.SetPassword(testUser, testPassword); err != nil {
		t.Fatal(err)
	}

	occupied, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	httpPort := occupied.Addr().(*net.TCPAddr).Port
	davPort := freePort(t)
	sftpPort := freePort(t)

	cfg := store.Snapshot()
	cfg.ShareEnabled = true
	cfg.SharePath = root
	cfg.Protocols.HTTP = config.Protocol{Enabled: true, Port: httpPort}
	cfg.Protocols.WebDAV = config.Protocol{Enabled: true, Port: davPort}
	cfg.Protocols.SFTP = config.Protocol{Enabled: true, Port: sftpPort}

	manager := protocols.New(authService, nil, store.Dir())
	t.Cleanup(manager.StopAll)

	statuses := manager.Apply(true, cfg)
	if statuses.HTTP.Status != protocols.StatusError {
		t.Fatalf("HTTP 端口被占用时应为 error: %+v", statuses.HTTP)
	}
	if !strings.Contains(statuses.HTTP.Reason, "已被占用") {
		t.Fatalf("HTTP 错误原因不明确: %q", statuses.HTTP.Reason)
	}
	if statuses.WebDAV.Status != protocols.StatusRunning || statuses.SFTP.Status != protocols.StatusRunning {
		t.Fatalf("其他协议不应受影响: %+v", statuses)
	}

	// 释放端口后再次 Apply，只需要重启之前失败的 HTTP。
	occupied.Close()
	statuses = manager.Apply(true, cfg)
	if statuses.HTTP.Status != protocols.StatusRunning {
		t.Fatalf("端口释放后 HTTP 应恢复运行: %+v", statuses.HTTP)
	}

	// 关闭共享总开关应停止全部协议并释放端口。
	statuses = manager.Apply(false, cfg)
	if statuses.HTTP.Status != protocols.StatusStopped || statuses.WebDAV.Status != protocols.StatusStopped || statuses.SFTP.Status != protocols.StatusStopped {
		t.Fatalf("共享关闭后协议未全部停止: %+v", statuses)
	}
	if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", davPort), 500*time.Millisecond); err == nil {
		conn.Close()
		t.Fatal("共享关闭后 WebDAV 端口仍在监听")
	}
}

func TestWebDAVRequiresAuthenticationAndRejectsBadPassword(t *testing.T) {
	env := newTestEnvironment(t)
	client := &http.Client{Timeout: 10 * time.Second}

	request, _ := http.NewRequest("PROPFIND", env.davBase+"/", nil)
	request.Header.Set("Depth", "0")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未认证 PROPFIND 状态码 = %d，want 401", response.StatusCode)
	}
	challenges := strings.Join(response.Header.Values("WWW-Authenticate"), "\n")
	if !strings.Contains(challenges, "Digest") || !strings.Contains(challenges, "Basic") {
		t.Fatalf("认证挑战应同时包含 Digest 和 Basic: %s", challenges)
	}
	if !strings.Contains(challenges, `realm="InnerShare"`) {
		t.Fatalf("Digest realm 不是 InnerShare: %s", challenges)
	}

	request, _ = http.NewRequest("PROPFIND", env.davBase+"/", nil)
	request.Header.Set("Depth", "0")
	request.SetBasicAuth(testUser, "wrong-password")
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误密码状态码 = %d，want 401", response.StatusCode)
	}

	// 浏览器直接打开 WebDAV 根地址时给出中文说明页，而不是 405。
	request, _ = http.NewRequest(http.MethodGet, env.davBase+"/", nil)
	request.Header.Set("Accept", "text/html,application/xhtml+xml")
	request.SetBasicAuth(testUser, testPassword)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !bytes.Contains(data, []byte("WebDAV")) {
		t.Fatalf("WebDAV 浏览器提示页不正确: status=%d body=%s", response.StatusCode, data)
	}
}
