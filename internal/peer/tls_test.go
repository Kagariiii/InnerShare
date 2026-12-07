package peer_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"com.innershare.app/internal/peer"
)

func TestLoadOrCreateCertificate(t *testing.T) {
	dir := t.TempDir()
	certificate, err := peer.LoadOrCreateCertificate(dir)
	if err != nil {
		t.Fatalf("生成证书失败: %v", err)
	}
	certPath := filepath.Join(dir, peer.CertFileName)
	keyPath := filepath.Join(dir, peer.KeyFileName)
	for _, path := range []string{certPath, keyPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("证书文件不存在: %s: %v", path, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s 权限 = %o，期望 600", path, info.Mode().Perm())
		}
	}

	leaf := certificate.TLSCertificate.Leaf
	if leaf == nil {
		t.Fatal("证书缺少 Leaf")
	}
	publicKey, ok := certificate.TLSCertificate.PrivateKey.(*ecdsa.PrivateKey)
	if !ok {
		t.Fatalf("私钥类型不是 ECDSA: %T", certificate.TLSCertificate.PrivateKey)
	}
	if publicKey.Curve != elliptic.P256() {
		t.Fatal("私钥必须使用 P-256 曲线")
	}
	validity := leaf.NotAfter.Sub(leaf.NotBefore)
	if validity < 9*365*24*time.Hour || validity > 11*365*24*time.Hour {
		t.Fatalf("证书有效期应约为 10 年，实际 %v", validity)
	}

	fingerprint := certificate.Fingerprint()
	if !strings.HasPrefix(fingerprint, "SHA256:") {
		t.Fatalf("指纹格式不正确: %s", fingerprint)
	}
	if len(strings.Split(strings.TrimPrefix(fingerprint, "SHA256:"), ":")) != 32 {
		t.Fatalf("指纹应为 32 个字节: %s", fingerprint)
	}

	// 再次加载应复用同一张证书，指纹不变。
	reloaded, err := peer.LoadOrCreateCertificate(dir)
	if err != nil {
		t.Fatalf("重新加载证书失败: %v", err)
	}
	if reloaded.Fingerprint() != fingerprint {
		t.Fatal("重新加载后证书指纹发生了变化")
	}
}

func TestCorruptCertificateRegenerated(t *testing.T) {
	dir := t.TempDir()
	first, err := peer.LoadOrCreateCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, peer.CertFileName), []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := peer.LoadOrCreateCertificate(dir)
	if err != nil {
		t.Fatalf("损坏证书后应自动重新生成: %v", err)
	}
	if second.Fingerprint() == first.Fingerprint() {
		t.Fatal("损坏证书重新生成后指纹应变化")
	}
}
