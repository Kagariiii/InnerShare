// Package peer 实现 InnerShare 设备之间的 HTTPS 设备通道。
//
// 本包只负责服务端：自签名证书、HTTPS 接口、认证、来源 IP 限制和日志。
// 设备发现与客户端连接在后续步骤实现。
package peer

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// CertFileName 与 KeyFileName 与蓝图第二部分第 2 节保持一致。
	CertFileName = "peer-cert.pem"
	KeyFileName  = "peer-key.pem"
)

// Certificate 是设备通道使用的自签名证书。
type Certificate struct {
	// TLSCertificate 可直接放入 tls.Config.Certificates。
	TLSCertificate tls.Certificate
	CertPath       string
	KeyPath        string
}

// LoadOrCreateCertificate 读取配置目录中的证书；不存在或损坏时重新生成。
// 证书使用 ECDSA P-256，自签名，有效期 10 年；私钥文件权限为 0600。
func LoadOrCreateCertificate(dir string) (*Certificate, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("证书目录不能为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("无法创建证书目录：%w", err)
	}
	certPath := filepath.Join(dir, CertFileName)
	keyPath := filepath.Join(dir, KeyFileName)

	cert, loadErr := loadCertificate(certPath, keyPath)
	if loadErr != nil {
		cert, loadErr = generateCertificate(dir, certPath, keyPath)
		if loadErr != nil {
			return nil, loadErr
		}
	}

	// 无论文件是新建还是旧文件，都收紧到仅当前用户可读写。
	if err := os.Chmod(certPath, 0o600); err != nil {
		return nil, fmt.Errorf("无法设置证书文件权限：%w", err)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		return nil, fmt.Errorf("无法设置证书私钥权限：%w", err)
	}

	return &Certificate{TLSCertificate: cert, CertPath: certPath, KeyPath: keyPath}, nil
}

func loadCertificate(certPath, keyPath string) (tls.Certificate, error) {
	if _, err := os.Stat(certPath); err != nil {
		return tls.Certificate{}, err
	}
	if _, err := os.Stat(keyPath); err != nil {
		return tls.Certificate{}, err
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, err
	}
	if cert.Leaf == nil && len(cert.Certificate) > 0 {
		leaf, parseErr := x509.ParseCertificate(cert.Certificate[0])
		if parseErr != nil {
			return tls.Certificate{}, parseErr
		}
		cert.Leaf = leaf
	}
	if cert.Leaf == nil {
		return tls.Certificate{}, errors.New("证书内容为空")
	}
	// 证书已过期或将在 24 小时内过期时重新生成。
	if time.Now().Add(24 * time.Hour).After(cert.Leaf.NotAfter) {
		return tls.Certificate{}, errors.New("证书已过期")
	}
	return cert, nil
}

func generateCertificate(dir, certPath, keyPath string) (tls.Certificate, error) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("无法生成证书私钥：%w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("无法生成证书序列号：%w", err)
	}
	hostname, _ := os.Hostname()
	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		hostname = "InnerShare"
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "InnerShare " + hostname, Organization: []string{"InnerShare"}},
		Issuer:                pkix.Name{CommonName: "InnerShare " + hostname, Organization: []string{"InnerShare"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost", hostname},
		IPAddresses:           localCertificateIPs(),
		SignatureAlgorithm:    x509.ECDSAWithSHA256,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("无法生成自签名证书：%w", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(privateKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("无法编码证书私钥：%w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := writePrivateFile(certPath, certPEM); err != nil {
		return tls.Certificate{}, err
	}
	if err := writePrivateFile(keyPath, keyPEM); err != nil {
		return tls.Certificate{}, err
	}

	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  privateKey,
		Leaf:        leaf,
	}, nil
}

// writePrivateFile 以 0600 权限原子写入文件。
func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".innershare-cert-*")
	if err != nil {
		return fmt.Errorf("无法创建证书临时文件：%w", err)
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if err := temp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("无法写入证书文件：%w", err)
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("无法保存证书文件：%w", err)
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

// Fingerprint 返回证书 DER 的 SHA-256 指纹，格式类似
// "SHA256:AB:CD:..."，用于首次连接时记住并校验设备。
func (c *Certificate) Fingerprint() string {
	if c == nil || len(c.TLSCertificate.Certificate) == 0 {
		return ""
	}
	sum := sha256.Sum256(c.TLSCertificate.Certificate[0])
	parts := make([]string, len(sum))
	for index, value := range sum {
		parts[index] = strings.ToUpper(hex.EncodeToString([]byte{value}))
	}
	return "SHA256:" + strings.Join(parts, ":")
}

// localCertificateIPs 收集本机非回环 IP，写入证书 SAN，方便调试工具识别。
func localCertificateIPs() []net.IP {
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	interfaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	seen := map[string]bool{}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch value := addr.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
				continue
			}
			if seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			ips = append(ips, ip)
		}
	}
	return ips
}
