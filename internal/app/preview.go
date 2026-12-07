package app

import (
	"context"
	"strings"
	"time"

	"com.innershare.app/internal/peer"
	"com.innershare.app/internal/preview"
)

// previewTimeout 是读取预览内容的总超时。图片上限 30 MB，局域网较慢时
// 需要比设备列表的 5 秒连接超时更充裕。
const previewTimeout = 60 * time.Second

// PreviewPeerFileInput 是预览远程文件的参数。
type PreviewPeerFileInput struct {
	PeerID string `json:"peerId"`
	Path   string `json:"path"`
}

// PreviewPeerFileView 是预览数据。成功时按 Kind 填充 DataURL 或 Text；
// 失败时 OK=false，并用 Code/Message 说明原因。
type PreviewPeerFileView struct {
	OK                 bool   `json:"ok"`
	Kind               string `json:"kind,omitempty"`
	Name               string `json:"name,omitempty"`
	Size               int64  `json:"size"`
	MimeType           string `json:"mimeType,omitempty"`
	DataURL            string `json:"dataUrl,omitempty"`
	Text               string `json:"text,omitempty"`
	Encoding           string `json:"encoding,omitempty"`
	Message            string `json:"message,omitempty"`
	Code               string `json:"code,omitempty"`
	TooLarge           bool   `json:"tooLarge,omitempty"`
	NeedsPassword      bool   `json:"needsPassword,omitempty"`
	CertificateChanged bool   `json:"certificateChanged,omitempty"`
	Fingerprint        string `json:"fingerprint,omitempty"`
}

// PreviewPeerFile 通过设备通道读取远程文件，返回图片 data URL、文本内容
// 或“不支持/文件过大”的提示。大小限制与编码识别由 internal/preview 负责。
func (s *Service) PreviewPeerFile(input PreviewPeerFileInput) PreviewPeerFileView {
	peerID := strings.TrimSpace(input.PeerID)
	if peerID == "" {
		return previewFailure(codeNotFound, "请选择要预览的文件")
	}
	device, ok := s.discovery.Find(peerID)
	if !ok {
		return previewFailure(codeNotFound, "设备不存在或已离线")
	}
	device, err := s.ensureDeviceID(device)
	if err != nil {
		return previewFailure(codeOffline, err.Error())
	}

	remotePath := strings.TrimSpace(input.Path)
	if remotePath == "" || remotePath == "/" {
		return previewFailure(codeNotFound, "请选择要预览的文件")
	}

	credentials, ok := s.session(device.ID)
	usedStoredPassword := false
	if !ok {
		username := s.peerUsername(device.ID)
		password, keyErr := s.storedPassword(device.ID)
		if keyErr != nil || password == "" {
			return PreviewPeerFileView{
				OK:            false,
				Code:          codeNeedsPassword,
				Message:       "请输入访问密码",
				NeedsPassword: true,
			}
		}
		credentials = peerCredentials{username: username, password: password}
		usedStoredPassword = true
	}

	client := peer.NewClient(device.Address, device.Port, credentials.username, credentials.password, s.trustedFingerprint(device))
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), previewTimeout)
	defer cancel()
	result, err := preview.Load(ctx, client, remotePath)
	if err != nil {
		return previewFailureFromPeer(s.handlePeerError(device, err, client.Fingerprint(), usedStoredPassword))
	}

	device.Online = true
	s.setSession(device.ID, credentials)
	return PreviewPeerFileView{
		OK:       true,
		Kind:     string(result.Kind),
		Name:     result.Name,
		Size:     result.Size,
		MimeType: result.MimeType,
		DataURL:  result.DataURL,
		Text:     result.Text,
		Encoding: result.Encoding,
		Message:  result.Message,
		TooLarge: result.TooLarge,
	}
}

func previewFailure(code, message string) PreviewPeerFileView {
	return PreviewPeerFileView{OK: false, Code: code, Message: message}
}

func previewFailureFromPeer(view PeerPathView) PreviewPeerFileView {
	return PreviewPeerFileView{
		OK:                 false,
		Code:               view.Code,
		Message:            view.Message,
		NeedsPassword:      view.NeedsPassword,
		CertificateChanged: view.CertificateChanged,
		Fingerprint:        view.Fingerprint,
	}
}
