package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"com.innershare.app/internal/config"
	"com.innershare.app/internal/discovery"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"

	"github.com/zalando/go-keyring"
)

const (
	// 设备浏览相关的结果码。密码/锁定的错误码与设备通道接口保持一致。
	codeOffline          = "OFFLINE"
	codeNeedsPassword    = "PASSWORD_REQUIRED"
	codeCertificateDelta = "CERTIFICATE_CHANGED"
	codeNotFound         = "NOT_FOUND"
	defaultPeerPort      = 45200
)

// PeerDeviceView 是左侧“附近的设备”列表中的一项。
type PeerDeviceView struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	OS               string `json:"os"`
	Version          string `json:"version"`
	Fingerprint      string `json:"fingerprint"`
	Address          string `json:"address"`
	Port             int    `json:"port"`
	Online           bool   `json:"online"`
	Manual           bool   `json:"manual"`
	HasSavedPassword bool   `json:"hasSavedPassword"`
	Username         string `json:"username"`
}

// PeerEntryView 是远程目录中的一项，字段与静态界面保持一致。
type PeerEntryView struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	IsDir         bool   `json:"isDir"`
	Size          string `json:"size"`
	SizeBytes     int64  `json:"sizeBytes"`
	Modified      string `json:"modified"`
	ModifiedValue int64  `json:"modifiedValue"`
	Type          string `json:"type"`
}

// ConnectPeerInput 是点击设备后连接所需的参数。
type ConnectPeerInput struct {
	PeerID   string `json:"peerId"`
	Username string `json:"username"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

// ListPeerDirInput 是浏览远程目录的参数。
type ListPeerDirInput struct {
	PeerID string `json:"peerId"`
	Path   string `json:"path"`
}

// PeerPathView 是连接/浏览的统一结果。失败时 OK=false，并用 Code/Message 说明原因。
type PeerPathView struct {
	OK                 bool            `json:"ok"`
	Device             PeerDeviceView  `json:"device"`
	Path               string          `json:"path"`
	Entries            []PeerEntryView `json:"entries"`
	Code               string          `json:"code,omitempty"`
	Message            string          `json:"message,omitempty"`
	NeedsPassword      bool            `json:"needsPassword,omitempty"`
	CertificateChanged bool            `json:"certificateChanged,omitempty"`
	Fingerprint        string          `json:"fingerprint,omitempty"`
}

// CertificateAlert 是推送给前端的证书变化事件。
type CertificateAlert struct {
	DeviceID    string `json:"deviceId"`
	DeviceName  string `json:"deviceName"`
	Fingerprint string `json:"fingerprint"`
	Advertised  string `json:"advertised,omitempty"`
}

type peerCredentials struct {
	username string
	password string
}

type peerState struct {
	mu        sync.Mutex
	passwords map[string]bool // deviceId -> 系统钥匙串中是否保存了密码
	sessions  map[string]peerCredentials
}

func newPeerState() peerState {
	return peerState{
		passwords: map[string]bool{},
		sessions:  map[string]peerCredentials{},
	}
}

// ListDevices 返回当前局域网内可见的设备（包括手动添加的设备）。
func (s *Service) ListDevices() []PeerDeviceView {
	return s.deviceViews(s.discovery.Devices())
}

// AddManualPeer 解析 IP[:端口]，调用 /api/info 识别设备后保存到 manualPeers。
func (s *Service) AddManualPeer(input string) (PeerDeviceView, error) {
	address, port, err := parseManualAddress(input)
	if err != nil {
		return PeerDeviceView{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), peer.DefaultTimeout)
	defer cancel()
	info, fingerprint, err := peer.FetchInfo(ctx, address, port)
	if err != nil {
		return PeerDeviceView{}, errors.New("无法连接到该地址，请确认对方已开启共享")
	}
	cfg := s.store.Snapshot()
	if strings.TrimSpace(info.DeviceID) == "" {
		return PeerDeviceView{}, errors.New("该地址不是可识别的 InnerShare 设备")
	}
	if info.DeviceID == cfg.DeviceID {
		return PeerDeviceView{}, errors.New("这是本机设备，无需手动添加")
	}

	entry := config.ManualPeer{
		Address:     address,
		Port:        port,
		DeviceID:    info.DeviceID,
		Name:        strings.TrimSpace(info.DeviceName),
		OS:          osLabel(info.OS),
		Fingerprint: fingerprint,
	}
	if entry.Name == "" {
		entry.Name = address
	}

	err = s.store.Update(func(current *config.Config) error {
		next := make([]config.ManualPeer, 0, len(current.ManualPeers)+1)
		for _, existing := range current.ManualPeers {
			sameDevice := existing.DeviceID != "" && existing.DeviceID == entry.DeviceID
			sameAddress := existing.Address == entry.Address && existing.Port == entry.Port
			if sameDevice || sameAddress {
				continue
			}
			next = append(next, existing)
		}
		current.ManualPeers = append(next, entry)
		return nil
	})
	if err != nil {
		return PeerDeviceView{}, err
	}

	s.discovery.SetManualPeers(s.manualPeers())
	s.logInfo("手动添加设备：%s (%s:%d)", entry.Name, entry.Address, entry.Port)

	device := discovery.Device{
		ID:          info.DeviceID,
		Name:        entry.Name,
		OS:          entry.OS,
		Version:     info.AppVersion,
		Fingerprint: fingerprint,
		Address:     address,
		Port:        port,
		Online:      info.ShareEnabled,
		Manual:      true,
	}
	return s.deviceView(device), nil
}

// RemoveManualPeer 从 manualPeers 中移除设备。若同一台设备仍被 mDNS 发现，
// 它会继续以“自动发现”的形式显示。
func (s *Service) RemoveManualPeer(peerID string) (bool, error) {
	peerID = strings.TrimSpace(peerID)
	if peerID == "" {
		return false, errors.New("请选择要移除的设备")
	}
	removed := false
	err := s.store.Update(func(current *config.Config) error {
		next := make([]config.ManualPeer, 0, len(current.ManualPeers))
		for _, existing := range current.ManualPeers {
			id := existing.DeviceID
			if id == "" {
				id = "manual:" + net.JoinHostPort(existing.Address, strconv.Itoa(existing.Port))
			}
			addressID := net.JoinHostPort(existing.Address, strconv.Itoa(existing.Port))
			if id == peerID || addressID == peerID {
				removed = true
				continue
			}
			next = append(next, existing)
		}
		current.ManualPeers = next
		return nil
	})
	if err != nil {
		return false, err
	}
	if !removed {
		return false, nil
	}
	s.discovery.SetManualPeers(s.manualPeers())
	s.logInfo("已移除手动添加的设备：%s", peerID)
	return true, nil
}

// ConnectPeer 连接设备并读取共享根目录。
func (s *Service) ConnectPeer(input ConnectPeerInput) PeerPathView {
	device, ok := s.discovery.Find(strings.TrimSpace(input.PeerID))
	if !ok {
		return peerFailure(codeNotFound, "设备不存在或已离线")
	}
	device, err := s.ensureDeviceID(device)
	if err != nil {
		return peerFailure(codeOffline, err.Error())
	}

	username := strings.TrimSpace(input.Username)
	if username == "" {
		username = s.peerUsername(device.ID)
	}

	password := input.Password
	usedStoredPassword := false
	if password == "" {
		if stored, keyErr := s.storedPassword(device.ID); keyErr == nil && stored != "" {
			password = stored
			usedStoredPassword = true
		}
	}
	if password == "" {
		return PeerPathView{
			OK:            false,
			Device:        s.deviceView(device),
			Code:          codeNeedsPassword,
			Message:       "请输入访问密码",
			NeedsPassword: true,
		}
	}

	trusted := s.trustedFingerprint(device)
	result, actualFingerprint, err := peer.List(context.Background(), device.Address, device.Port, username, password, trusted, "/")
	if err != nil {
		return s.handlePeerError(device, err, actualFingerprint, usedStoredPassword)
	}

	device.Online = true
	s.recordKnownPeer(device, actualFingerprint, username)
	s.setSession(device.ID, peerCredentials{username: username, password: password})

	if input.Remember {
		if keyErr := s.keyringSet(peer.KeyringService, device.ID, password); keyErr != nil {
			s.logWarn("无法把密码保存到系统钥匙串：%v", keyErr)
		} else {
			s.setPasswordCached(device.ID, true)
		}
	} else {
		s.forgetStoredPassword(device.ID)
	}

	s.logInfo("已连接设备：%s (%s:%d)", device.Name, device.Address, device.Port)
	s.notifyFloatingDevices()
	return PeerPathView{
		OK:      true,
		Device:  s.deviceView(device),
		Path:    displayPeerPath(result.Path),
		Entries: peerEntries(result.Entries, s.store.Snapshot().IgnoreDSStore),
	}
}

// ListPeerDir 读取远程设备指定目录。若没有内存中的会话，会尝试使用钥匙串中的密码。
func (s *Service) ListPeerDir(input ListPeerDirInput) PeerPathView {
	device, ok := s.discovery.Find(strings.TrimSpace(input.PeerID))
	if !ok {
		return peerFailure(codeNotFound, "设备不存在或已离线")
	}
	device, err := s.ensureDeviceID(device)
	if err != nil {
		return failureFor(s.deviceView(device), codeOffline, err.Error())
	}

	credentials, ok := s.session(device.ID)
	usedStoredPassword := false
	if !ok {
		username := s.peerUsername(device.ID)
		password, keyErr := s.storedPassword(device.ID)
		if keyErr != nil || password == "" {
			return needsPasswordFailure(s.deviceView(device), codeNeedsPassword, "请输入访问密码")
		}
		credentials = peerCredentials{username: username, password: password}
		usedStoredPassword = true
	}

	path := strings.TrimSpace(input.Path)
	if path == "" {
		path = "/"
	}
	trusted := s.trustedFingerprint(device)
	result, actualFingerprint, err := peer.List(context.Background(), device.Address, device.Port, credentials.username, credentials.password, trusted, path)
	if err != nil {
		return s.handlePeerError(device, err, actualFingerprint, usedStoredPassword)
	}

	device.Online = true
	s.setSession(device.ID, credentials)
	return PeerPathView{
		OK:      true,
		Device:  s.deviceView(device),
		Path:    displayPeerPath(result.Path),
		Entries: peerEntries(result.Entries, s.store.Snapshot().IgnoreDSStore),
	}
}

// ForgetPeerPassword 删除系统钥匙串中保存的密码，并清除当前浏览会话。
func (s *Service) ForgetPeerPassword(peerID string) error {
	peerID = strings.TrimSpace(peerID)
	if peerID == "" {
		return errors.New("请选择要忘记密码的设备")
	}
	if err := s.keyringDelete(peer.KeyringService, peerID); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("无法删除已保存的密码：%v", err)
	}
	s.setPasswordCached(peerID, false)
	s.clearSession(peerID)
	s.logInfo("已忘记设备密码：%s", peerID)
	s.notifyFloatingDevices()
	return nil
}

// DisconnectPeer 清除当前设备的浏览会话，但保留钥匙串中的密码。
func (s *Service) DisconnectPeer(peerID string) error {
	peerID = strings.TrimSpace(peerID)
	if peerID == "" {
		return errors.New("请选择要断开连接的设备")
	}
	s.clearSession(peerID)
	s.logInfo("已断开设备连接：%s", peerID)
	s.notifyFloatingDevices()
	return nil
}

// TrustPeerCertificate 在用户确认后更新已信任的证书指纹。
func (s *Service) TrustPeerCertificate(peerID, fingerprint string) error {
	peerID = strings.TrimSpace(peerID)
	fingerprint = strings.TrimSpace(fingerprint)
	if peerID == "" {
		return errors.New("设备信息不完整，无法更新证书")
	}
	if !validFingerprint(fingerprint) {
		return errors.New("证书指纹格式不正确")
	}
	device, _ := s.discovery.Find(peerID)
	err := s.store.Update(func(current *config.Config) error {
		entry := current.KnownPeers[peerID]
		if entry.Name == "" {
			entry.Name = device.Name
		}
		entry.CertFingerprint = fingerprint
		current.KnownPeers[peerID] = entry
		return nil
	})
	if err != nil {
		return err
	}
	s.logInfo("已更新设备证书指纹：%s", peerID)
	return nil
}

// handlePeerError 把设备通道错误转换为界面结果，并在必要时更新设备状态。
func (s *Service) handlePeerError(device discovery.Device, err error, actualFingerprint string, usedStoredPassword bool) PeerPathView {
	var changed *peer.CertificateChangedError
	if errors.As(err, &changed) {
		s.emitCertificateAlert(device, changed.Actual, changed.Expected)
		fingerprint := firstNonEmptyString(changed.Actual, actualFingerprint)
		return PeerPathView{
			OK:                 false,
			Device:             s.deviceView(device),
			Code:               codeCertificateDelta,
			Message:            "设备的安全证书发生了变化，请确认是否继续信任",
			CertificateChanged: true,
			Fingerprint:        fingerprint,
			Entries:            []PeerEntryView{},
		}
	}

	var remote *peer.RemoteError
	if errors.As(err, &remote) {
		switch remote.Code {
		case fsguard.CodeAuthFailed:
			if usedStoredPassword {
				s.forgetStoredPassword(device.ID)
			}
			return PeerPathView{
				OK:            false,
				Device:        s.deviceView(device),
				Code:          fsguard.CodeAuthFailed,
				Message:       firstNonEmptyString(remote.Message, "密码错误，请重新输入"),
				NeedsPassword: true,
			}
		case fsguard.CodeLocked:
			return failureFor(s.deviceView(device), fsguard.CodeLocked, remote.Message)
		case fsguard.CodeShareDisabled:
			return failureFor(s.deviceView(device), fsguard.CodeShareDisabled, firstNonEmptyString(remote.Message, "对方已关闭共享"))
		default:
			return failureFor(s.deviceView(device), remote.Code, remote.Message)
		}
	}

	if peer.IsNetworkError(err) {
		s.discovery.MarkOffline(device.ID)
		return failureFor(s.deviceView(device), codeOffline, firstNonEmptyString(err.Error(), "设备已离线"))
	}

	// 可能是证书没有提供、TLS 协议错误或返回内容异常。不要静默当成密码问题。
	s.discovery.MarkOffline(device.ID)
	return failureFor(s.deviceView(device), codeOffline, firstNonEmptyString(err.Error(), "无法连接到该设备"))
}

func (s *Service) emitCertificateAlert(device discovery.Device, actual, advertised string) {
	if s.app == nil {
		return
	}
	s.app.Event.Emit("peer:certificate-changed", CertificateAlert{
		DeviceID:    device.ID,
		DeviceName:  device.Name,
		Fingerprint: actual,
		Advertised:  advertised,
	})
}

func (s *Service) deviceViews(devices []discovery.Device) []PeerDeviceView {
	views := make([]PeerDeviceView, 0, len(devices))
	for _, device := range devices {
		views = append(views, s.deviceView(device))
	}
	return views
}

func (s *Service) deviceView(device discovery.Device) PeerDeviceView {
	cfg := s.store.Snapshot()
	username := ""
	if known, ok := cfg.KnownPeers[device.ID]; ok {
		username = known.Username
	}
	return PeerDeviceView{
		ID:               device.ID,
		Name:             device.Name,
		OS:               device.OS,
		Version:          device.Version,
		Fingerprint:      device.Fingerprint,
		Address:          device.Address,
		Port:             device.Port,
		Online:           device.Online,
		Manual:           device.Manual,
		HasSavedPassword: s.hasStoredPassword(device.ID),
		Username:         username,
	}
}

// onDiscoveredDevices 是发现管理器的列表变化回调，通过 Wails 事件推送给前端。
func (s *Service) onDiscoveredDevices(devices []discovery.Device) {
	if s.app == nil {
		return
	}
	s.app.Event.Emit("peers:changed", s.deviceViews(devices))
	s.app.Event.Emit("floating:devices", s.ListFloatingDevices())
}

// onManualPeerLearned 把探测到的设备身份写回 manualPeers，便于重启后直接显示名称。
func (s *Service) onManualPeerLearned(learned discovery.ManualPeer) {
	_ = s.store.Update(func(current *config.Config) error {
		for index := range current.ManualPeers {
			entry := &current.ManualPeers[index]
			if entry.Address != learned.Address || entry.Port != learned.Port {
				continue
			}
			entry.DeviceID = learned.DeviceID
			entry.Name = learned.Name
			entry.OS = learned.OS
			if learned.Fingerprint != "" {
				entry.Fingerprint = learned.Fingerprint
			}
			return nil
		}
		return nil
	})
}

func (s *Service) manualPeers() []discovery.ManualPeer {
	cfg := s.store.Snapshot()
	peers := make([]discovery.ManualPeer, 0, len(cfg.ManualPeers))
	for _, entry := range cfg.ManualPeers {
		peers = append(peers, discovery.ManualPeer{
			Address:     entry.Address,
			Port:        entry.Port,
			DeviceID:    entry.DeviceID,
			Name:        entry.Name,
			OS:          entry.OS,
			Fingerprint: entry.Fingerprint,
		})
	}
	return peers
}

// ensureDeviceID 处理旧配置中手动设备没有缓存 deviceId 的情况。
func (s *Service) ensureDeviceID(device discovery.Device) (discovery.Device, error) {
	if !strings.HasPrefix(device.ID, "manual:") {
		return device, nil
	}
	if strings.TrimSpace(device.Address) == "" {
		return device, errors.New("设备地址无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), peer.DefaultTimeout)
	defer cancel()
	info, fingerprint, err := peer.FetchInfo(ctx, device.Address, device.Port)
	if err != nil {
		s.discovery.MarkOffline(device.ID)
		return device, errors.New("设备已离线")
	}
	if strings.TrimSpace(info.DeviceID) == "" {
		return device, errors.New("无法识别该设备")
	}
	device.ID = info.DeviceID
	device.Name = firstNonEmptyString(info.DeviceName, device.Name)
	device.OS = osLabel(info.OS)
	device.Version = info.AppVersion
	device.Online = info.ShareEnabled
	if device.Fingerprint == "" {
		device.Fingerprint = fingerprint
	}
	_ = s.store.Update(func(current *config.Config) error {
		for index := range current.ManualPeers {
			entry := &current.ManualPeers[index]
			if entry.Address == device.Address && entry.Port == device.Port {
				entry.DeviceID = info.DeviceID
				entry.Name = firstNonEmptyString(info.DeviceName, entry.Name)
				entry.OS = device.OS
				if entry.Fingerprint == "" {
					entry.Fingerprint = fingerprint
				}
				return nil
			}
		}
		return nil
	})
	s.discovery.SetManualPeers(s.manualPeers())
	return device, nil
}

func (s *Service) trustedFingerprint(device discovery.Device) string {
	cfg := s.store.Snapshot()
	if known, ok := cfg.KnownPeers[device.ID]; ok {
		if fingerprint := strings.TrimSpace(known.CertFingerprint); fingerprint != "" {
			return fingerprint
		}
	}
	return strings.TrimSpace(device.Fingerprint)
}

func (s *Service) peerUsername(deviceID string) string {
	cfg := s.store.Snapshot()
	if known, ok := cfg.KnownPeers[deviceID]; ok && strings.TrimSpace(known.Username) != "" {
		return known.Username
	}
	if strings.TrimSpace(cfg.Username) != "" {
		return cfg.Username
	}
	return "innershare"
}

func (s *Service) recordKnownPeer(device discovery.Device, fingerprint, username string) {
	err := s.store.Update(func(current *config.Config) error {
		entry := current.KnownPeers[device.ID]
		entry.Name = firstNonEmptyString(device.Name, entry.Name)
		entry.Username = username
		if fingerprint != "" {
			entry.CertFingerprint = fingerprint
		}
		current.KnownPeers[device.ID] = entry
		for index := range current.ManualPeers {
			manual := &current.ManualPeers[index]
			if manual.Address == device.Address && manual.Port == device.Port {
				manual.DeviceID = device.ID
				manual.Name = firstNonEmptyString(device.Name, manual.Name)
			}
		}
		return nil
	})
	if err != nil {
		s.logWarn("无法保存已知设备信息：%v", err)
	}
}

func (s *Service) hasStoredPassword(deviceID string) bool {
	if strings.TrimSpace(deviceID) == "" || strings.HasPrefix(deviceID, "manual:") {
		return false
	}
	s.peers.mu.Lock()
	cached, ok := s.peers.passwords[deviceID]
	s.peers.mu.Unlock()
	if ok {
		return cached
	}
	password, err := s.keyringGet(peer.KeyringService, deviceID)
	saved := err == nil && password != ""
	s.setPasswordCached(deviceID, saved)
	return saved
}

func (s *Service) storedPassword(deviceID string) (string, error) {
	password, err := s.keyringGet(peer.KeyringService, deviceID)
	if err != nil {
		s.setPasswordCached(deviceID, false)
		return "", err
	}
	s.setPasswordCached(deviceID, password != "")
	return password, nil
}

func (s *Service) forgetStoredPassword(deviceID string) {
	if err := s.keyringDelete(peer.KeyringService, deviceID); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		s.logWarn("无法删除已保存的密码：%v", err)
		return
	}
	s.setPasswordCached(deviceID, false)
}

func (s *Service) setPasswordCached(deviceID string, saved bool) {
	s.peers.mu.Lock()
	s.peers.passwords[deviceID] = saved
	s.peers.mu.Unlock()
}

func (s *Service) setSession(deviceID string, credentials peerCredentials) {
	s.peers.mu.Lock()
	s.peers.sessions[deviceID] = credentials
	s.peers.mu.Unlock()
}

func (s *Service) session(deviceID string) (peerCredentials, bool) {
	s.peers.mu.Lock()
	defer s.peers.mu.Unlock()
	credentials, ok := s.peers.sessions[deviceID]
	return credentials, ok
}

func (s *Service) clearSession(deviceID string) {
	s.peers.mu.Lock()
	delete(s.peers.sessions, deviceID)
	s.peers.mu.Unlock()
}

func peerEntries(entries []peer.Entry, ignoreDSStore bool) []PeerEntryView {
	views := make([]PeerEntryView, 0, len(entries))
	for _, entry := range entries {
		if ignoreDSStore && fsguard.IsIgnoredName(entry.Name) {
			continue
		}
		views = append(views, PeerEntryView{
			ID:            entry.Name,
			Name:          entry.Name,
			IsDir:         entry.IsDir,
			Size:          formatPeerSize(entry),
			SizeBytes:     entry.Size,
			Modified:      formatPeerTime(entry.ModTime),
			ModifiedValue: entry.ModTime.Unix(),
			Type:          peerEntryType(entry.Name),
		})
	}
	return views
}

func formatPeerSize(entry peer.Entry) string {
	if entry.IsDir {
		return "—"
	}
	size := entry.Size
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(size)
	for _, suffix := range units {
		value /= unit
		if value < unit {
			if value >= 100 {
				return fmt.Sprintf("%.0f %s", value, suffix)
			}
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
	}
	return fmt.Sprintf("%.0f PB", value/unit)
}

func formatPeerTime(value time.Time) string {
	if value.IsZero() {
		return "—"
	}
	local := value.Local()
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case day.Equal(today):
		return "今天 " + local.Format("15:04")
	case day.Equal(today.AddDate(0, 0, -1)):
		return "昨天 " + local.Format("15:04")
	default:
		return local.Format("2006/01/02 15:04")
	}
}

func peerEntryType(name string) string {
	extension := ""
	if index := strings.LastIndex(name, "."); index >= 0 {
		extension = strings.ToLower(name[index+1:])
	}
	switch extension {
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "heic":
		return "image"
	case "txt":
		return "text"
	case "md", "markdown":
		return "markdown"
	default:
		return "other"
	}
}

func displayPeerPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return "/"
	}
	return "/" + strings.Trim(value, "/")
}

func parseManualAddress(input string) (string, int, error) {
	value := strings.TrimSpace(input)
	if value == "" {
		return "", 0, errors.New("请输入设备的 IP 地址")
	}
	lower := strings.ToLower(value)
	for _, prefix := range []string{"https://", "http://"} {
		if strings.HasPrefix(lower, prefix) {
			value = value[len(prefix):]
			lower = lower[len(prefix):]
		}
	}
	if strings.ContainsAny(value, "/?#") {
		return "", 0, errors.New("请输入 IP 地址，不要包含路径")
	}

	host := value
	port := defaultPeerPort
	if strings.Contains(value, ":") {
		parsedHost, parsedPort, err := net.SplitHostPort(value)
		if err != nil {
			return "", 0, errors.New("地址格式不正确，例如 192.168.1.20 或 192.168.1.20:45200")
		}
		host = parsedHost
		number, convErr := strconv.Atoi(parsedPort)
		if convErr != nil || number < 1 || number > 65535 {
			return "", 0, errors.New("端口必须在 1–65535 之间")
		}
		port = number
	}
	host = strings.TrimSpace(host)
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil {
		return "", 0, errors.New("请输入有效的 IPv4 地址，例如 192.168.1.20 或 192.168.1.20:45200")
	}
	return ip.To4().String(), port, nil
}

func validFingerprint(value string) bool {
	const prefix = "SHA256:"
	if !strings.HasPrefix(value, prefix) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(value, prefix), ":")
	if len(parts) != 32 {
		return false
	}
	for _, part := range parts {
		if len(part) != 2 {
			return false
		}
		for _, char := range part {
			if !((char >= '0' && char <= '9') || (char >= 'A' && char <= 'F') || (char >= 'a' && char <= 'f')) {
				return false
			}
		}
	}
	return true
}

func osLabel(osName string) string {
	switch strings.ToLower(strings.TrimSpace(osName)) {
	case "mac", "darwin", "macos":
		return "mac"
	case "windows", "win":
		return "windows"
	default:
		return strings.ToLower(strings.TrimSpace(osName))
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func peerFailure(code, message string) PeerPathView {
	return PeerPathView{OK: false, Code: code, Message: message, Entries: []PeerEntryView{}}
}

func failureFor(device PeerDeviceView, code, message string) PeerPathView {
	return PeerPathView{OK: false, Device: device, Code: code, Message: message, Entries: []PeerEntryView{}}
}

func needsPasswordFailure(device PeerDeviceView, code, message string) PeerPathView {
	return PeerPathView{
		OK:            false,
		Device:        device,
		Code:          code,
		Message:       message,
		NeedsPassword: true,
		Entries:       []PeerEntryView{},
	}
}
