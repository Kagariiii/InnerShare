package peer_test

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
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
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"
)

type testEnvironment struct {
	server      *peer.Server
	store       *config.Store
	certificate *peer.Certificate
	root        string
	base        string
	port        int
	client      *http.Client
}

func newTestEnvironment(t *testing.T) *testEnvironment {
	t.Helper()
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.New(store).SetPassword("innershare", "password123"); err != nil {
		t.Fatal(err)
	}
	certificate, err := peer.LoadOrCreateCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	guard, err := fsguard.New(root)
	if err != nil {
		t.Fatal(err)
	}
	server, err := peer.NewServer(peer.Options{
		Certificate: certificate,
		Auth:        auth.New(store),
		DeviceID:    "test-device-id",
		DeviceName:  "测试设备",
		Version:     "0.1.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	if err := server.Start(port, guard); err != nil {
		t.Fatalf("启动测试服务端失败: %v", err)
	}
	t.Cleanup(server.Stop)

	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	return &testEnvironment{
		server:      server,
		store:       store,
		certificate: certificate,
		root:        root,
		base:        fmt.Sprintf("https://127.0.0.1:%d", port),
		port:        port,
		client:      client,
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

func (e *testEnvironment) request(t *testing.T, method, endpoint string, body io.Reader, withAuth bool) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequest(method, e.base+endpoint, body)
	if err != nil {
		t.Fatal(err)
	}
	if withAuth {
		request.SetBasicAuth("innershare", "password123")
	}
	response, err := e.client.Do(request)
	if err != nil {
		t.Fatalf("%s %s 请求失败: %v", method, endpoint, err)
	}
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return response, data
}

func decodeError(t *testing.T, data []byte) map[string]string {
	t.Helper()
	var payload map[string]string
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("错误响应不是 JSON: %s", string(data))
	}
	return payload
}

func TestPeerServerIntegration(t *testing.T) {
	env := newTestEnvironment(t)

	// 1. /api/info 不需要认证，共享关闭时也应保留。
	response, data := env.request(t, http.MethodGet, "/api/info", nil, false)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("info 状态码 = %d，响应: %s", response.StatusCode, data)
	}
	var info map[string]any
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatal(err)
	}
	if info["deviceId"] != "test-device-id" || info["deviceName"] != "测试设备" || info["appVersion"] != "0.1.0" {
		t.Fatalf("info 内容不正确: %+v", info)
	}
	if info["os"] == "" {
		t.Fatal("info 应包含 os")
	}

	// 2. 错误密码返回 AUTH_FAILED。
	request, _ := http.NewRequest(http.MethodGet, env.base+"/api/list?path=/", nil)
	request.SetBasicAuth("innershare", "wrong-password")
	badResponse, err := env.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	badBody, _ := io.ReadAll(badResponse.Body)
	badResponse.Body.Close()
	if badResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误密码状态码 = %d", badResponse.StatusCode)
	}
	if payload := decodeError(t, badBody); payload["code"] != fsguard.CodeAuthFailed {
		t.Fatalf("错误密码 code = %q", payload["code"])
	}

	// 准备列表数据。
	if err := os.MkdirAll(filepath.Join(env.root, "子目录"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.root, "已有.txt"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.root, ".innershare-upload-hidden.part"), []byte("temp"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. list 返回目录内容，且不包含 .part。
	response, data = env.request(t, http.MethodGet, "/api/list?path=/", nil, true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("list 状态码 = %d，响应: %s", response.StatusCode, data)
	}
	var listPayload struct {
		Path    string          `json:"path"`
		Entries []fsguard.Entry `json:"entries"`
	}
	if err := json.Unmarshal(data, &listPayload); err != nil {
		t.Fatal(err)
	}
	if listPayload.Path != "/" || len(listPayload.Entries) != 2 {
		t.Fatalf("list 内容不正确: %+v", listPayload)
	}
	if listPayload.Entries[0].Name != "子目录" || !listPayload.Entries[0].IsDir {
		t.Fatalf("文件夹应排在前面: %+v", listPayload.Entries)
	}
	for _, entry := range listPayload.Entries {
		if strings.HasSuffix(entry.Name, ".part") {
			t.Fatalf("列表不应包含 .part: %s", entry.Name)
		}
	}

	// 4. 流式上传。
	uploadEndpoint := "/api/upload?path=" + url.QueryEscape("/hello world.txt") + "&conflict=fail"
	response, data = env.request(t, http.MethodPut, uploadEndpoint, strings.NewReader("hello world"), true)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("upload 状态码 = %d，响应: %s", response.StatusCode, data)
	}
	uploaded, err := os.ReadFile(filepath.Join(env.root, "hello world.txt"))
	if err != nil || string(uploaded) != "hello world" {
		t.Fatalf("上传文件内容不正确: %q, %v", uploaded, err)
	}

	// 再次上传同名文件，fail 策略应返回 EXISTS，并保留原文件。
	response, data = env.request(t, http.MethodPut, uploadEndpoint, strings.NewReader("again"), true)
	if response.StatusCode != http.StatusConflict || decodeError(t, data)["code"] != fsguard.CodeExists {
		t.Fatalf("重复上传应返回 EXISTS: %d %s", response.StatusCode, data)
	}
	if content, _ := os.ReadFile(filepath.Join(env.root, "hello world.txt")); string(content) != "hello world" {
		t.Fatalf("失败的上传不应改变原文件: %q", content)
	}

	// 5. 下载与 Range。
	response, data = env.request(t, http.MethodGet, "/api/file?path="+url.QueryEscape("/hello world.txt"), nil, true)
	if response.StatusCode != http.StatusOK || string(data) != "hello world" {
		t.Fatalf("下载失败: %d %q", response.StatusCode, data)
	}
	request, _ = http.NewRequest(http.MethodGet, env.base+"/api/file?path="+url.QueryEscape("/hello world.txt"), nil)
	request.SetBasicAuth("innershare", "password123")
	request.Header.Set("Range", "bytes=0-4")
	rangeResponse, err := env.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	rangeBody, _ := io.ReadAll(rangeResponse.Body)
	rangeResponse.Body.Close()
	if rangeResponse.StatusCode != http.StatusPartialContent || string(rangeBody) != "hello" {
		t.Fatalf("Range 下载失败: %d %q", rangeResponse.StatusCode, rangeBody)
	}
	if rangeResponse.Header.Get("Content-Range") != "bytes 0-4/11" {
		t.Fatalf("Content-Range 不正确: %s", rangeResponse.Header.Get("Content-Range"))
	}

	// 6. mkdir。
	response, data = env.request(t, http.MethodPost, "/api/mkdir", bytes.NewBufferString(`{"path":"/新文件夹"}`), true)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("mkdir 状态码 = %d，响应: %s", response.StatusCode, data)
	}
	if info, err := os.Stat(filepath.Join(env.root, "新文件夹")); err != nil || !info.IsDir() {
		t.Fatalf("mkdir 未创建文件夹: %v", err)
	}

	// 7. rename。
	response, data = env.request(t, http.MethodPost, "/api/rename",
		bytes.NewBufferString(`{"path":"/hello world.txt","newName":"renamed.txt"}`), true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("rename 状态码 = %d，响应: %s", response.StatusCode, data)
	}
	if _, err := os.Stat(filepath.Join(env.root, "renamed.txt")); err != nil {
		t.Fatalf("rename 后文件不存在: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.root, "hello world.txt")); !os.IsNotExist(err) {
		t.Fatal("rename 后旧文件仍存在")
	}

	// 8. delete（文件与文件夹）。
	response, data = env.request(t, http.MethodPost, "/api/delete",
		bytes.NewBufferString(`{"paths":["/renamed.txt","/新文件夹"]}`), true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("delete 状态码 = %d，响应: %s", response.StatusCode, data)
	}
	if _, err := os.Stat(filepath.Join(env.root, "renamed.txt")); !os.IsNotExist(err) {
		t.Fatal("delete 后文件仍存在")
	}
	if _, err := os.Stat(filepath.Join(env.root, "新文件夹")); !os.IsNotExist(err) {
		t.Fatal("delete 后文件夹仍存在")
	}

	// 9. 越界路径。
	response, data = env.request(t, http.MethodGet, "/api/list?path="+url.QueryEscape("/../"), nil, true)
	if response.StatusCode != http.StatusForbidden || decodeError(t, data)["code"] != fsguard.CodeOutsideShare {
		t.Fatalf("越界列表应返回 OUTSIDE_SHARE: %d %s", response.StatusCode, data)
	}
	response, data = env.request(t, http.MethodPut, "/api/upload?path="+url.QueryEscape("/../evil.txt"), strings.NewReader("evil"), true)
	if response.StatusCode != http.StatusForbidden || decodeError(t, data)["code"] != fsguard.CodeOutsideShare {
		t.Fatalf("越界上传应返回 OUTSIDE_SHARE: %d %s", response.StatusCode, data)
	}

	// 10. 关闭共享后只保留 /api/info。
	env.server.SetEnabled(false)
	response, data = env.request(t, http.MethodGet, "/api/list?path=/", nil, true)
	if response.StatusCode != http.StatusForbidden || decodeError(t, data)["code"] != fsguard.CodeShareDisabled {
		t.Fatalf("关闭共享后 list 应返回 SHARE_DISABLED: %d %s", response.StatusCode, data)
	}
	response, _ = env.request(t, http.MethodGet, "/api/info", nil, false)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("关闭共享后 info 仍应返回 200，实际 %d", response.StatusCode)
	}
	env.server.SetEnabled(true)
}

func TestPeerServerUploadConflictRename(t *testing.T) {
	env := newTestEnvironment(t)
	if err := os.WriteFile(filepath.Join(env.root, "同名.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	endpoint := "/api/upload?path=" + url.QueryEscape("/同名.txt") + "&conflict=rename"
	response, data := env.request(t, http.MethodPut, endpoint, strings.NewReader("two"), true)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("rename 上传失败: %d %s", response.StatusCode, data)
	}
	if _, err := os.Stat(filepath.Join(env.root, "同名 (1).txt")); err != nil {
		t.Fatalf("rename 上传未生成新文件: %v", err)
	}

	response, data = env.request(t, http.MethodGet, "/api/list?path=/"+url.QueryEscape(".."), nil, true)
	if response.StatusCode == http.StatusOK {
		t.Fatalf(".. 路径不应返回 200: %s", data)
	}
}
