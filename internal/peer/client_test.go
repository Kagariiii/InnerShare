package peer_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"
)

func TestFetchInfo(t *testing.T) {
	env := newTestEnvironment(t)
	if err := os.WriteFile(filepath.Join(env.root, "说明.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	info, fingerprint, err := peer.FetchInfo(context.Background(), "127.0.0.1", env.port)
	if err != nil {
		t.Fatalf("FetchInfo 失败: %v", err)
	}
	if info.DeviceID != "test-device-id" || info.DeviceName != "测试设备" {
		t.Fatalf("设备信息不正确: %+v", info)
	}
	if !info.ShareEnabled {
		t.Fatal("共享已开启时 shareEnabled 应为 true")
	}
	if fingerprint != env.certificate.Fingerprint() {
		t.Fatalf("证书指纹不一致: %s != %s", fingerprint, env.certificate.Fingerprint())
	}
}

func TestListPeerDirectory(t *testing.T) {
	env := newTestEnvironment(t)
	if err := os.Mkdir(filepath.Join(env.root, "子目录"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.root, "a.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, fingerprint, err := peer.List(context.Background(), "127.0.0.1", env.port, "innershare", "password123", env.certificate.Fingerprint(), "/")
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if fingerprint != env.certificate.Fingerprint() {
		t.Fatalf("返回的证书指纹不一致: %s", fingerprint)
	}
	if result.Path != "/" || len(result.Entries) != 2 {
		t.Fatalf("目录结果不正确: %+v", result)
	}
	if !result.Entries[0].IsDir || result.Entries[0].Name != "子目录" {
		t.Fatalf("文件夹应排在前面: %+v", result.Entries)
	}
}

func TestListRejectsWrongPassword(t *testing.T) {
	env := newTestEnvironment(t)
	_, _, err := peer.List(context.Background(), "127.0.0.1", env.port, "innershare", "wrong-password", "", "/")
	if err == nil {
		t.Fatal("错误密码应返回错误")
	}
	if !peer.IsRemoteCode(err, fsguard.CodeAuthFailed) {
		t.Fatalf("应返回 AUTH_FAILED，实际：%v", err)
	}
}

func TestListDetectsCertificateChange(t *testing.T) {
	env := newTestEnvironment(t)
	wrong := "SHA256:" + strings.Repeat("AA:", 31) + "AA"
	_, actual, err := peer.List(context.Background(), "127.0.0.1", env.port, "innershare", "password123", wrong, "/")
	if err == nil {
		t.Fatal("证书指纹不一致时应返回错误")
	}
	if !peer.IsCertificateChanged(err) {
		t.Fatalf("应返回证书变化错误，实际：%v", err)
	}
	var changed *peer.CertificateChangedError
	if !errors.As(err, &changed) {
		t.Fatalf("错误类型不正确：%T", err)
	}
	if changed.Actual != env.certificate.Fingerprint() || changed.Expected != wrong {
		t.Fatalf("证书变化错误的指纹不正确: %+v", changed)
	}
	if actual != env.certificate.Fingerprint() {
		t.Fatalf("应返回实际证书指纹: %s", actual)
	}
}

func TestListAndFetchInfoNetworkError(t *testing.T) {
	port := freePort(t) // 监听已经关闭，连接会被拒绝。
	if _, _, err := peer.FetchInfo(context.Background(), "127.0.0.1", port); err == nil || !peer.IsNetworkError(err) {
		t.Fatalf("无法连接时应返回 NetworkError，实际：%v", err)
	}
	if _, _, err := peer.List(context.Background(), "127.0.0.1", port, "innershare", "password123", "", "/"); err == nil || !peer.IsNetworkError(err) {
		t.Fatalf("无法连接时应返回 NetworkError，实际：%v", err)
	}
}
