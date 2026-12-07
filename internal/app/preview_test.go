package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"com.innershare.app/internal/discovery"
	"com.innershare.app/internal/preview"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestPreviewPeerFileTextAndMarkdown(t *testing.T) {
	remote := startRemotePeer(t)
	service, _, _ := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device",
		Name: "远端设备", OS: "mac", Fingerprint: remote.fingerprint,
	})
	connected := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123"})
	if !connected.OK {
		t.Fatalf("连接失败：%+v", connected)
	}

	if err := os.WriteFile(filepath.Join(remote.root, "中文.txt"), []byte("UTF-8 中文内容"), 0o600); err != nil {
		t.Fatal(err)
	}
	view := service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "remote-device", Path: "/中文.txt"})
	if !view.OK || view.Kind != "text" || view.Text != "UTF-8 中文内容" || view.Encoding != "UTF-8" {
		t.Fatalf("UTF-8 文本预览不正确：%+v", view)
	}

	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("GBK 中文内容"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remote.root, "旧格式.txt"), gbk, 0o600); err != nil {
		t.Fatal(err)
	}
	view = service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "remote-device", Path: "/旧格式.txt"})
	if !view.OK || view.Text != "GBK 中文内容" || view.Encoding != "GB18030" {
		t.Fatalf("GBK 文本预览不正确：%+v", view)
	}

	markdown := "# 标题\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n- [x] 完成\n"
	if err := os.WriteFile(filepath.Join(remote.root, "说明.md"), []byte(markdown), 0o600); err != nil {
		t.Fatal(err)
	}
	view = service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "remote-device", Path: "/说明.md"})
	if !view.OK || view.Kind != "markdown" || view.Text != markdown {
		t.Fatalf("Markdown 预览不正确：%+v", view)
	}
}

func TestPreviewPeerFileImagesAndLimits(t *testing.T) {
	remote := startRemotePeer(t)
	service, _, _ := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device",
		Name: "远端设备", OS: "mac", Fingerprint: remote.fingerprint,
	})
	if result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123"}); !result.OK {
		t.Fatalf("连接失败：%+v", result)
	}

	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A}
	if err := os.WriteFile(filepath.Join(remote.root, "截图.png"), png, 0o600); err != nil {
		t.Fatal(err)
	}
	view := service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "remote-device", Path: "/截图.png"})
	if !view.OK || view.Kind != "image" || view.MimeType != "image/png" || !strings.HasPrefix(view.DataURL, "data:image/png;base64,") {
		t.Fatalf("图片预览不正确：%+v", view)
	}

	large, err := os.Create(filepath.Join(remote.root, "大图.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := large.Truncate(preview.MaxImageSize + 1); err != nil {
		large.Close()
		t.Fatal(err)
	}
	large.Close()
	view = service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "remote-device", Path: "/大图.png"})
	if !view.OK || !view.TooLarge || view.Message != preview.MessageTooLarge || view.DataURL != "" {
		t.Fatalf("超大图片应提示下载后查看：%+v", view)
	}

	if err := os.WriteFile(filepath.Join(remote.root, "文档.pdf"), []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	view = service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "remote-device", Path: "/文档.pdf"})
	if !view.OK || view.Kind != "pdf" || view.MimeType != "application/pdf" || !strings.HasPrefix(view.DataURL, "data:application/pdf;base64,") {
		t.Fatalf("PDF 预览数据不正确：%+v", view)
	}
}

func TestPreviewPeerFileErrors(t *testing.T) {
	remote := startRemotePeer(t)
	service, _, _ := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device",
		Name: "远端设备", OS: "mac", Fingerprint: remote.fingerprint,
	})
	if result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123"}); !result.OK {
		t.Fatalf("连接失败：%+v", result)
	}

	view := service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "remote-device", Path: "/不存在.txt"})
	if view.OK || view.Code != "NOT_FOUND" {
		t.Fatalf("不存在的文件应返回 NOT_FOUND：%+v", view)
	}

	view = service.PreviewPeerFile(PreviewPeerFileInput{PeerID: "missing-device", Path: "/a.txt"})
	if view.OK || view.Code != codeNotFound {
		t.Fatalf("不存在的设备应返回 NOT_FOUND：%+v", view)
	}
}
