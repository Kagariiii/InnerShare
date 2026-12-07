package sftpshare

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

const (
	// HostKeyFile 是蓝图要求的 ed25519 主机密钥文件名。
	HostKeyFile = "sftp-host-key"
	// HostKeyECDSAFile 是兼容 FileZilla、ES 文件浏览器等旧客户端的 ECDSA 主机密钥。
	// 部分客户端不支持 ssh-ed25519，只提供 ecdsa-sha2-nistp256 / ssh-rsa。
	HostKeyECDSAFile = "sftp-host-key-ecdsa"
	// HostKeyRSAFile 是兼容更旧客户端的 RSA 主机密钥。
	HostKeyRSAFile = "sftp-host-key-rsa"
)

// LoadOrCreateHostKeys 读取或生成 SFTP 主机密钥。
// 始终保留 ed25519 主机密钥，并额外准备 ECDSA P-256，以兼容只支持
// ecdsa-sha2-nistp256 的 SFTP 客户端。新文件权限固定为 0600。
func LoadOrCreateHostKeys(dir string) ([]ssh.Signer, error) {
	edSigner, err := loadOrCreateKey(dir, HostKeyFile, generateEd25519)
	if err != nil {
		return nil, err
	}
	ecdsaSigner, err := loadOrCreateKey(dir, HostKeyECDSAFile, generateECDSA)
	if err != nil {
		return nil, err
	}
	rsaSigner, err := loadOrCreateKey(dir, HostKeyRSAFile, generateRSA)
	if err != nil {
		return nil, err
	}
	return []ssh.Signer{edSigner, ecdsaSigner, rsaSigner}, nil
}

func generateEd25519() (crypto.PrivateKey, error) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("无法生成 ed25519 主机密钥：%w", err)
	}
	return privateKey, nil
}

func generateECDSA() (crypto.PrivateKey, error) {
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("无法生成 ECDSA 主机密钥：%w", err)
	}
	return privateKey, nil
}

func generateRSA() (crypto.PrivateKey, error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("无法生成 RSA 主机密钥：%w", err)
	}
	return privateKey, nil
}

func loadOrCreateKey(dir, name string, generate func() (crypto.PrivateKey, error)) (ssh.Signer, error) {
	path := filepath.Join(dir, name)
	if data, err := os.ReadFile(path); err == nil {
		if signer, parseErr := ssh.ParsePrivateKey(data); parseErr == nil {
			_ = os.Chmod(path, 0o600)
			return signer, nil
		}
		// 文件损坏时重新生成；旧文件会被覆盖。
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("无法读取 SFTP 主机密钥 %s：%w", name, err)
	}

	privateKey, err := generate()
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "InnerShare SFTP host key")
	if err != nil {
		return nil, fmt.Errorf("无法编码 SFTP 主机密钥 %s：%w", name, err)
	}
	data := pem.EncodeToMemory(block)

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("无法创建配置目录：%w", err)
	}
	temp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return nil, fmt.Errorf("无法写入 SFTP 主机密钥 %s：%w", name, err)
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if err := temp.Chmod(0o600); err != nil {
		cleanup()
		return nil, err
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return nil, err
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return nil, err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return nil, err
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("无法保存 SFTP 主机密钥 %s：%w", name, err)
	}
	_ = os.Chmod(path, 0o600)

	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("SFTP 主机密钥 %s 无法使用：%w", name, err)
	}
	return signer, nil
}
