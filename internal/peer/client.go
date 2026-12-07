package peer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"com.innershare.app/internal/fsguard"
)

const (
	// DefaultTimeout 是连接其他设备时的总超时时间（蓝图：连接超时 5 秒）。
	DefaultTimeout = 5 * time.Second

	// KeyringService 是系统钥匙串中保存“记住的密码”的服务名。
	KeyringService = "InnerShare"

	maxResponseBody = 8 << 20
)

// Info 是 /api/info 返回的设备信息。ShareEnabled 是 InnerShare 扩展字段，
// 用于在不连接共享内容的情况下判断对方是否正在共享。
type Info struct {
	DeviceID     string `json:"deviceId"`
	DeviceName   string `json:"deviceName"`
	OS           string `json:"os"`
	AppVersion   string `json:"appVersion"`
	ShareEnabled bool   `json:"shareEnabled"`
}

// Entry 是 /api/list 返回的一个目录项。
type Entry struct {
	Name    string    `json:"name"`
	IsDir   bool      `json:"isDir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// ListResult 是一次目录浏览的结果。
type ListResult struct {
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
}

// RemoteError 是对方设备返回的带错误码错误。
type RemoteError struct {
	Status  int
	Code    string
	Message string
}

func (e *RemoteError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "对方设备返回错误：" + e.Code
}

// NetworkError 表示连接层面的失败（超时、无法连接、没有证书等）。
type NetworkError struct {
	Message string
	Timeout bool
}

func (e *NetworkError) Error() string { return e.Message }

// IsNetworkError 判断错误是否为连接层面的失败。
func IsNetworkError(err error) bool {
	var target *NetworkError
	return errors.As(err, &target)
}

// CertificateChangedError 表示实际证书与已信任/广播的指纹不一致。
type CertificateChangedError struct {
	Expected string
	Actual   string
}

func (e *CertificateChangedError) Error() string {
	return "设备的安全证书发生了变化"
}

// IsCertificateChanged 判断错误是否为证书变化。
func IsCertificateChanged(err error) bool {
	var target *CertificateChangedError
	return errors.As(err, &target)
}

// IsRemoteCode 判断错误是否带有指定错误码。
func IsRemoteCode(err error, code string) bool {
	var target *RemoteError
	return errors.As(err, &target) && target.Code == code
}

// FetchInfo 读取对方设备的公开信息，同时返回实际证书指纹。
// 该调用不需要认证，用于手动添加设备、发现探测和首次记录证书。
func FetchInfo(ctx context.Context, address string, port int) (Info, string, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()

	capture, transport := newTransport("")
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	endpoint := baseURL(address, port) + "/api/info"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Info{}, "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return Info{}, capture.fingerprint(), describeNetworkError(err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return Info{}, capture.fingerprint(), decodeRemoteError(response)
	}
	var info Info
	if err := decodeLimited(response.Body, &info); err != nil {
		return Info{}, capture.fingerprint(), fmt.Errorf("设备返回的信息格式不正确")
	}
	return info, capture.fingerprint(), nil
}

// List 调用对方设备的 /api/list。
//
// trustedFingerprint 非空时，TLS 握手完成后会校验证书指纹；不一致时返回
// *CertificateChangedError，并且不会发送用户名和密码。
func List(ctx context.Context, address string, port int, username, password, trustedFingerprint, path string) (ListResult, string, error) {
	ctx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()

	capture, transport := newTransport(trustedFingerprint)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	displayPath := path
	if displayPath == "" {
		displayPath = "/"
	}
	endpoint := baseURL(address, port) + "/api/list?path=" + url.QueryEscape(displayPath)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ListResult{}, "", err
	}
	request.SetBasicAuth(username, password)

	response, err := client.Do(request)
	if err != nil {
		return ListResult{}, capture.fingerprint(), describeNetworkError(err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return ListResult{}, capture.fingerprint(), decodeRemoteError(response)
	}
	var result ListResult
	if err := decodeLimited(response.Body, &result); err != nil {
		return ListResult{}, capture.fingerprint(), fmt.Errorf("设备返回的目录数据格式不正确")
	}
	if result.Entries == nil {
		result.Entries = []Entry{}
	}
	return result, capture.fingerprint(), nil
}

// FingerprintOfCertificate 计算证书 DER 的 SHA-256 指纹，格式与 Certificate.Fingerprint 一致。
func FingerprintOfCertificate(raw []byte) string {
	sum := sha256.Sum256(raw)
	parts := make([]string, len(sum))
	for index, value := range sum {
		parts[index] = strings.ToUpper(hex.EncodeToString([]byte{value}))
	}
	return "SHA256:" + strings.Join(parts, ":")
}

type fingerprintCapture struct {
	mu sync.Mutex
	fp string
}

func (c *fingerprintCapture) set(fp string) {
	c.mu.Lock()
	c.fp = fp
	c.mu.Unlock()
}

func (c *fingerprintCapture) fingerprint() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fp
}

// newTransport 创建一个“自己校验指纹”的 HTTP Transport。
// 证书是应用自签名的，因此关闭系统校验；握手完成后用 VerifyConnection
// 在发送 HTTP 请求（含 Basic 认证头）之前核对指纹。
func newTransport(trustedFingerprint string) (*fingerprintCapture, *http.Transport) {
	capture := &fingerprintCapture{}
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
		DialContext: (&net.Dialer{
			Timeout:   DefaultTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   DefaultTimeout,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       2 * time.Minute,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // 指纹在 VerifyConnection 中手工校验。
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 0 {
					return errors.New("设备没有提供证书")
				}
				actual := FingerprintOfCertificate(state.PeerCertificates[0].Raw)
				capture.set(actual)
				expected := strings.TrimSpace(trustedFingerprint)
				if expected != "" && !fingerprintsEqual(expected, actual) {
					return &CertificateChangedError{Expected: expected, Actual: actual}
				}
				return nil
			},
		},
	}
	return capture, transport
}

func fingerprintsEqual(left, right string) bool {
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

func baseURL(address string, port int) string {
	host := strings.TrimSpace(address)
	if port <= 0 || port > 65535 {
		port = 45200
	}
	return "https://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func decodeLimited(body io.Reader, target any) error {
	return json.NewDecoder(io.LimitReader(body, maxResponseBody)).Decode(target)
}

func decodeRemoteError(response *http.Response) error {
	var payload struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = decodeLimited(response.Body, &payload)
	message := strings.TrimSpace(payload.Message)
	switch payload.Code {
	case fsguard.CodeAuthFailed:
		if message == "" {
			message = "密码错误，请重新输入"
		}
	case fsguard.CodeLocked:
		if message == "" {
			message = "尝试次数过多，请稍后再试"
		}
	}
	if payload.Code == "" {
		payload.Code = fsguard.CodeInternal
	}
	if message == "" {
		message = fmt.Sprintf("对方设备返回错误（HTTP %d）", response.StatusCode)
	}
	return &RemoteError{Status: response.StatusCode, Code: payload.Code, Message: message}
}

// describeNetworkError 把底层网络错误转换为适合界面显示的中文提示。
func describeNetworkError(err error) error {
	if err == nil {
		return nil
	}
	var certErr *CertificateChangedError
	if errors.As(err, &certErr) {
		return certErr
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &NetworkError{Message: "连接超时，设备可能已离线", Timeout: true}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &NetworkError{Message: "连接超时，设备可能已离线", Timeout: true}
	}
	return &NetworkError{Message: "无法连接到该设备，请确认对方已开启共享"}
}

// Client 是访问一台远程设备设备通道的客户端。
//
// 每次文件操作可以单独创建一个 Client；传输任务各自使用独立的 Client，
// 这样取消某个任务不会影响其他正在进行的传输。
type Client struct {
	Address  string
	Port     int
	Username string
	Password string

	capture   *fingerprintCapture
	transport *http.Transport
	http      *http.Client
}

// NewClient 创建客户端。trustedFingerprint 非空时会在发送认证信息之前校验证书。
func NewClient(address string, port int, username, password, trustedFingerprint string) *Client {
	capture, transport := newTransport(trustedFingerprint)
	return &Client{
		Address:   address,
		Port:      port,
		Username:  username,
		Password:  password,
		capture:   capture,
		transport: transport,
		http:      &http.Client{Transport: transport},
	}
}

// Close 释放客户端连接。
func (c *Client) Close() {
	if c != nil && c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

// Fingerprint 返回最近一次 TLS 握手看到的证书指纹。
func (c *Client) Fingerprint() string {
	if c == nil || c.capture == nil {
		return ""
	}
	return c.capture.fingerprint()
}

// DownloadStream 是一次下载响应。
//
// Start 是本次响应实际开始的偏移，Total 是远程文件总大小（未知时为 -1）。
// Resumed 表示服务端接受了 Range、从断点继续。
type DownloadStream struct {
	Body    io.ReadCloser
	Start   int64
	Total   int64
	Resumed bool
}

// Close 关闭响应体。
func (s *DownloadStream) Close() error {
	if s == nil || s.Body == nil {
		return nil
	}
	return s.Body.Close()
}

// Download 请求下载远程文件。offset 大于 0 时发送 Range 请求头，供断点续传使用。
func (c *Client) Download(ctx context.Context, remotePath string, offset int64) (*DownloadStream, error) {
	query := url.Values{"path": {displayRemotePath(remotePath)}}
	request, err := c.newRequest(ctx, http.MethodGet, "/api/file", query, nil)
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, describeNetworkError(err)
	}

	if response.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		start, total, ok := parseContentRange(response.Header.Get("Content-Range"))
		_ = response.Body.Close()
		if ok && total >= 0 {
			start = total
			return &DownloadStream{
				Body:    io.NopCloser(bytes.NewReader(nil)),
				Start:   start,
				Total:   total,
				Resumed: true,
			}, nil
		}
		return nil, &RemoteError{Status: response.StatusCode, Code: fsguard.CodeInvalidName, Message: "远程文件不支持断点续传"}
	}
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
		err := decodeRemoteError(response)
		_ = response.Body.Close()
		return nil, err
	}

	stream := &DownloadStream{
		Body:  response.Body,
		Total: response.ContentLength,
	}
	if response.StatusCode == http.StatusPartialContent {
		if start, total, ok := parseContentRange(response.Header.Get("Content-Range")); ok {
			stream.Start = start
			stream.Total = total
			stream.Resumed = true
		} else {
			stream.Start = offset
			stream.Resumed = true
			if response.ContentLength >= 0 {
				stream.Total = offset + response.ContentLength
			}
		}
	}
	return stream, nil
}

// List 读取远程目录。客户端不限制总耗时，调用方应传入带超时的 Context。
func (c *Client) List(ctx context.Context, remotePath string) (ListResult, error) {
	query := url.Values{"path": {displayRemotePath(remotePath)}}
	request, err := c.newRequest(ctx, http.MethodGet, "/api/list", query, nil)
	if err != nil {
		return ListResult{}, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return ListResult{}, describeNetworkError(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ListResult{}, decodeRemoteError(response)
	}
	var result ListResult
	if err := decodeLimited(response.Body, &result); err != nil {
		return ListResult{}, errors.New("设备返回的目录数据格式不正确")
	}
	if result.Entries == nil {
		result.Entries = []Entry{}
	}
	return result, nil
}

// UploadResult 是上传成功后的结果。Name 是服务端最终使用的文件名。
type UploadResult struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Path string `json:"path"`
}

// Upload 以流式方式上传文件内容。size 小于 0 时不发送 Content-Length。
//
// conflict 决定服务端遇到同名文件时的处理策略：fail / overwrite / rename。
func (c *Client) Upload(ctx context.Context, remotePath string, body io.Reader, size int64, conflict fsguard.ConflictPolicy) (UploadResult, error) {
	if body == nil {
		return UploadResult{}, errors.New("上传内容为空")
	}
	query := url.Values{
		"path":     {displayRemotePath(remotePath)},
		"conflict": {string(conflict)},
	}
	request, err := c.newRequest(ctx, http.MethodPut, "/api/upload", query, body)
	if err != nil {
		return UploadResult{}, err
	}
	if size >= 0 {
		request.ContentLength = size
	}
	request.Header.Set("Content-Type", "application/octet-stream")

	response, err := c.http.Do(request)
	if err != nil {
		return UploadResult{}, describeNetworkError(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return UploadResult{}, decodeRemoteError(response)
	}
	var result UploadResult
	if err := decodeLimited(response.Body, &result); err != nil {
		return UploadResult{}, errors.New("设备返回的上传结果格式不正确")
	}
	return result, nil
}

// Mkdir 在远程创建文件夹。remotePath 是完整的目标路径。
func (c *Client) Mkdir(ctx context.Context, remotePath string) error {
	payload := map[string]string{"path": displayRemotePath(remotePath)}
	return c.postJSON(ctx, "/api/mkdir", payload, http.StatusCreated)
}

// Rename 在远程重命名项目。newName 只能是名称，不能包含路径。
func (c *Client) Rename(ctx context.Context, remotePath, newName string) error {
	payload := map[string]string{
		"path":    displayRemotePath(remotePath),
		"newName": newName,
	}
	return c.postJSON(ctx, "/api/rename", payload, http.StatusOK)
}

// Delete 删除远程项目，文件夹会被递归删除。
func (c *Client) Delete(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return errors.New("请选择要删除的项目")
	}
	display := make([]string, 0, len(paths))
	for _, item := range paths {
		display = append(display, displayRemotePath(item))
	}
	payload := map[string][]string{"paths": display}
	return c.postJSON(ctx, "/api/delete", payload, http.StatusOK)
}

func (c *Client) postJSON(ctx context.Context, apiPath string, payload any, wantStatus int) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := c.newRequest(ctx, http.MethodPost, apiPath, nil, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	response, err := c.http.Do(request)
	if err != nil {
		return describeNetworkError(err)
	}
	defer response.Body.Close()
	if response.StatusCode != wantStatus {
		return decodeRemoteError(response)
	}
	return nil
}

func (c *Client) newRequest(ctx context.Context, method, apiPath string, query url.Values, body io.Reader) (*http.Request, error) {
	endpoint := baseURL(c.Address, c.Port) + apiPath
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	request.SetBasicAuth(c.Username, c.Password)
	return request, nil
}

func displayRemotePath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return "/"
	}
	return "/" + strings.Trim(value, "/")
}

// parseContentRange 解析 "bytes 100-199/1000" 形式的 Content-Range。
func parseContentRange(value string) (start, total int64, ok bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(strings.ToLower(value), "bytes ") {
		return 0, 0, false
	}
	value = strings.TrimSpace(value[len("bytes "):])
	slash := strings.LastIndex(value, "/")
	if slash < 0 {
		return 0, 0, false
	}
	totalText := strings.TrimSpace(value[slash+1:])
	total = -1
	if totalText != "*" {
		parsed, err := strconv.ParseInt(totalText, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total = parsed
	}
	rangePart := strings.TrimSpace(value[:slash])
	dash := strings.Index(rangePart, "-")
	if dash < 0 {
		return 0, 0, false
	}
	parsedStart, err := strconv.ParseInt(strings.TrimSpace(rangePart[:dash]), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return parsedStart, total, true
}
