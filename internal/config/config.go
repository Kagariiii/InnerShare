// Package config 负责 InnerShare 配置文件的读写、默认值与损坏恢复。
//
// 配置保存在系统配置目录下的 InnerShare/config.json：
//   - macOS:   ~/Library/Application Support/InnerShare/config.json
//   - Windows: %APPDATA%\InnerShare\config.json
//
// 保存时先写同目录临时文件，再原子替换目标文件，权限固定为 0600。
// 配置损坏或无法解析时，先把原文件改名为 config.broken-时间.json 保留，
// 再以默认值启动，并通过 TakeWarning 向界面提示一次。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	appDirName     = "InnerShare"
	configFileName = "config.json"
	dirPermission  = 0o700
	filePermission = 0o600

	FloatingTopCenter    = "top-center"
	FloatingBottomCenter = "bottom-center"
	FloatingTopLeft      = "top-left"
	FloatingTopRight     = "top-right"
	FloatingBottomLeft   = "bottom-left"
	FloatingBottomRight  = "bottom-right"
)

// Protocol 是某个可选协议的配置。
type Protocol struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
}

// Protocols 是三个可选协议的配置集合。
type Protocols struct {
	HTTP   Protocol `json:"http"`
	WebDAV Protocol `json:"webdav"`
	SFTP   Protocol `json:"sftp"`
}

// ManualPeer 是用户手动添加的设备地址，以及添加时识别到的设备信息。
// Name/OS/DeviceID/Fingerprint 是缓存，便于在设备离线或重启后仍能显示。
type ManualPeer struct {
	Address     string `json:"address"`
	Port        int    `json:"port"`
	DeviceID    string `json:"deviceId,omitempty"`
	Name        string `json:"name,omitempty"`
	OS          string `json:"os,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// KnownPeer 是已连接过、需要记住信息的设备。
type KnownPeer struct {
	Name            string `json:"name"`
	CertFingerprint string `json:"certFingerprint"`
	Username        string `json:"username"`
}

// Config 是 config.json 的完整结构。字段顺序与蓝图第二部分第 2 节保持一致。
// 明文密码永远不会写入这里，只保存 bcrypt 哈希和 WebDAV Digest 所需的 HA1。
type Config struct {
	DeviceID         string               `json:"deviceId"`
	DeviceName       string               `json:"deviceName"`
	SharePath        string               `json:"sharePath"`
	ShareEnabled     bool                 `json:"shareEnabled"`
	Username         string               `json:"username"`
	PasswordBcrypt   string               `json:"passwordBcrypt"`
	WebDAVDigestHA1  string               `json:"webdavDigestHA1"`
	Protocols        Protocols            `json:"protocols"`
	PeerPort         int                  `json:"peerPort"`
	KeepAwake        bool                 `json:"keepAwake"`
	AutoStart        bool                 `json:"autoStart"`
	FloatingEnabled  bool                 `json:"floatingEnabled"`
	FloatingPosition string               `json:"floatingPosition"`
	IgnoreDSStore    bool                 `json:"ignoreDSStore"`
	DownloadDir      string               `json:"downloadDir"`
	ManualPeers      []ManualPeer         `json:"manualPeers"`
	KnownPeers       map[string]KnownPeer `json:"knownPeers"`
}

// Store 提供并发安全的配置读取、修改与保存。
type Store struct {
	mu      sync.RWMutex
	dir     string
	path    string
	cfg     Config
	warning string
}

// Default 返回首次运行使用的默认配置。
func Default() Config {
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "InnerShare"
	}
	hostname = strings.TrimSpace(hostname)
	if utf8.RuneCountInString(hostname) > 40 {
		hostname = string([]rune(hostname)[:40])
	}

	downloadDir := ""
	if home, err := os.UserHomeDir(); err == nil {
		downloadDir = filepath.Join(home, "Downloads")
	}

	return Config{
		DeviceID:         uuid.NewString(),
		DeviceName:       hostname,
		Username:         "innershare",
		Protocols:        Protocols{HTTP: Protocol{Port: 45280}, WebDAV: Protocol{Port: 45281}, SFTP: Protocol{Port: 45222}},
		PeerPort:         45200,
		KeepAwake:        true,
		FloatingEnabled:  true,
		FloatingPosition: "top-center",
		IgnoreDSStore:    true,
		DownloadDir:      downloadDir,
		ManualPeers:      []ManualPeer{},
		KnownPeers:       map[string]KnownPeer{},
	}
}

// Dir 返回当前用户的 InnerShare 配置目录。
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("无法确定系统配置目录：%w", err)
	}
	return filepath.Join(base, appDirName), nil
}

// Load 使用系统默认配置目录打开配置。
func Load() (*Store, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	return Open(dir)
}

// Open 从指定目录打开配置。目录不存在时会自动创建。
// 配置文件损坏时会备份原文件、写入默认配置，并记录一次性提示。
func Open(dir string) (*Store, error) {
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, dirPermission); err != nil {
		return nil, fmt.Errorf("无法创建配置目录：%w", err)
	}
	// 即使目录之前以更宽松的权限存在，也收紧到仅当前用户可访问。
	_ = os.Chmod(dir, dirPermission)

	store := &Store{
		dir:  dir,
		path: filepath.Join(dir, configFileName),
	}

	data, readErr := os.ReadFile(store.path)
	switch {
	case readErr == nil:
		cfg, parseErr := decode(data)
		if parseErr == nil {
			normalize(&cfg)
			store.cfg = cfg
			if err := os.Chmod(store.path, filePermission); err != nil {
				return nil, fmt.Errorf("无法设置配置文件权限：%w", err)
			}
			return store, nil
		}
		backup, backupErr := backupBrokenFile(store.path)
		store.warning = corruptionWarning(backup, backupErr)
	case errors.Is(readErr, os.ErrNotExist):
		// 首次运行，不提示任何错误。
	default:
		backup, backupErr := backupBrokenFile(store.path)
		store.warning = corruptionWarning(backup, backupErr)
	}

	store.cfg = Default()
	if err := store.saveLocked(); err != nil {
		return nil, fmt.Errorf("无法写入默认配置：%w", err)
	}
	return store, nil
}

func decode(data []byte) (Config, error) {
	var cfg Config
	if len(strings.TrimSpace(string(data))) == 0 {
		return cfg, errors.New("配置文件为空")
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return cfg, err
	}
	if _, exists := fields["floatingEnabled"]; !exists {
		cfg.FloatingEnabled = true
	}
	if _, exists := fields["ignoreDSStore"]; !exists {
		cfg.IgnoreDSStore = true
	}
	return cfg, nil
}

// normalize 补齐旧版本配置中缺失的关键字段，避免出现空 deviceId 或 0 端口。
func normalize(cfg *Config) {
	defaults := Default()
	if strings.TrimSpace(cfg.DeviceID) == "" {
		cfg.DeviceID = defaults.DeviceID
	}
	if strings.TrimSpace(cfg.DeviceName) == "" {
		cfg.DeviceName = defaults.DeviceName
	}
	if strings.TrimSpace(cfg.Username) == "" {
		cfg.Username = defaults.Username
	}
	if cfg.PeerPort == 0 {
		cfg.PeerPort = defaults.PeerPort
	}
	if cfg.Protocols.HTTP.Port == 0 {
		cfg.Protocols.HTTP.Port = defaults.Protocols.HTTP.Port
	}
	if cfg.Protocols.WebDAV.Port == 0 {
		cfg.Protocols.WebDAV.Port = defaults.Protocols.WebDAV.Port
	}
	if cfg.Protocols.SFTP.Port == 0 {
		cfg.Protocols.SFTP.Port = defaults.Protocols.SFTP.Port
	}
	if strings.TrimSpace(cfg.DownloadDir) == "" {
		cfg.DownloadDir = defaults.DownloadDir
	}
	if strings.TrimSpace(cfg.FloatingPosition) == "" {
		cfg.FloatingPosition = defaults.FloatingPosition
	}
	if !validFloatingPosition(cfg.FloatingPosition) {
		cfg.FloatingPosition = defaults.FloatingPosition
	}
	if cfg.ManualPeers == nil {
		cfg.ManualPeers = []ManualPeer{}
	}
	if cfg.KnownPeers == nil {
		cfg.KnownPeers = map[string]KnownPeer{}
	}
}

func validFloatingPosition(position string) bool {
	switch position {
	case FloatingTopCenter, FloatingBottomCenter, FloatingTopLeft, FloatingTopRight, FloatingBottomLeft, FloatingBottomRight:
		return true
	default:
		return false
	}
}

func backupBrokenFile(path string) (string, error) {
	dir := filepath.Dir(path)
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	stamp := time.Now().Format("20060102-150405")
	candidate := filepath.Join(dir, fmt.Sprintf("%s.broken-%s.json", base, stamp))
	for i := 1; ; i++ {
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			break
		}
		candidate = filepath.Join(dir, fmt.Sprintf("%s.broken-%s-%d.json", base, stamp, i))
	}
	if err := os.Rename(path, candidate); err != nil {
		return "", err
	}
	return candidate, nil
}

func corruptionWarning(backup string, backupErr error) string {
	if backupErr != nil {
		return "配置文件无法读取，已使用默认设置启动；旧文件无法备份，请在配置目录中检查。"
	}
	return fmt.Sprintf("配置文件无法读取，已使用默认设置启动。原文件已保留为 %s。", filepath.Base(backup))
}

// TakeWarning 返回并清除加载时产生的一次性提示。
func (s *Store) TakeWarning() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	warning := s.warning
	s.warning = ""
	return warning
}

// Dir 返回配置文件所在目录。
func (s *Store) Dir() string {
	return s.dir
}

// Path 返回 config.json 的完整路径。
func (s *Store) Path() string {
	return s.path
}

// Snapshot 返回当前配置的深拷贝。
func (s *Store) Snapshot() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clone(s.cfg)
}

// Update 在配置副本上执行修改，校验通过后原子保存。
// 保存失败时内存中的配置保持原样。
func (s *Store) Update(fn func(*Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := clone(s.cfg)
	if err := fn(&next); err != nil {
		return err
	}
	previous := s.cfg
	s.cfg = next
	if err := s.saveLocked(); err != nil {
		s.cfg = previous
		return err
	}
	return nil
}

// Credentials 返回当前用户名、bcrypt 哈希和 WebDAV HA1。
func (s *Store) Credentials() (username, bcryptHash, digestHA1 string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Username, s.cfg.PasswordBcrypt, s.cfg.WebDAVDigestHA1
}

// SetCredentials 原子更新用户名与密码相关字段，并落盘。
func (s *Store) SetCredentials(username, bcryptHash, digestHA1 string) error {
	return s.Update(func(cfg *Config) error {
		cfg.Username = username
		cfg.PasswordBcrypt = bcryptHash
		cfg.WebDAVDigestHA1 = digestHA1
		return nil
	})
}

// saveLocked 先写入同目录临时文件，再原子替换 config.json。
// 调用方必须持有写锁。
func (s *Store) saveLocked() error {
	if err := os.MkdirAll(s.dir, dirPermission); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(s.dir, ".config-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(filePermission); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	// 某些平台在替换后会保留旧文件权限，这里再确认一次。
	_ = os.Chmod(s.path, filePermission)
	return nil
}

func clone(src Config) Config {
	dst := src
	dst.ManualPeers = make([]ManualPeer, len(src.ManualPeers))
	copy(dst.ManualPeers, src.ManualPeers)
	if src.KnownPeers != nil {
		dst.KnownPeers = make(map[string]KnownPeer, len(src.KnownPeers))
		for key, value := range src.KnownPeers {
			dst.KnownPeers[key] = value
		}
	}
	return dst
}
