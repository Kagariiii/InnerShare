// Package discovery 使用 mDNS（Bonjour）在局域网内广播和发现其他 InnerShare。
//
// 共享开启时注册 _innershare._tcp 服务，共享关闭时注销；浏览始终运行，
// 因此即使本机没有开启共享，也能看到并连接其他设备。
//
// 在线判定：
//   - 收到 mDNS 广播后立即标记在线；
//   - 每 30 秒主动请求 /api/info，失败或对方报告“未共享”时标记离线；
//   - 90 秒既没有广播也没有成功探测时标记离线。
package discovery

import (
	"context"
	"net"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/zeroconf/v2"

	"com.innershare.app/internal/logx"
	"com.innershare.app/internal/peer"
	"com.innershare.app/internal/supervise"
)

const (
	// Service 是蓝图约定的 mDNS 服务类型。
	Service = "_innershare._tcp"
	// Domain 是 mDNS 本地域。
	Domain = "local."

	// OfflineAfter 是“没有收到广播也没有探测成功”的离线阈值。
	OfflineAfter = 90 * time.Second
	// probeInterval 是主动探测 /api/info 的间隔。
	probeInterval = 30 * time.Second
	// sweepInterval 是检查超时离线的间隔。
	sweepInterval = 10 * time.Second
	// dialTimeout 是挑选可连通 IPv4 时的单个地址超时。
	dialTimeout = 800 * time.Millisecond
	// advertiseTTL 让 mDNS 记录较快过期，便于设备关闭共享后及时消失。
	advertiseTTL = 60
	// browseRetryDelay 是 mDNS 搜索出错后的重试间隔（蓝图要求 10 秒）。
	browseRetryDelay = 10 * time.Second
)

// Device 是一台被发现的设备。
type Device struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	OS          string    `json:"os"`
	Version     string    `json:"version"`
	Fingerprint string    `json:"fingerprint"`
	Address     string    `json:"address"`
	Port        int       `json:"port"`
	Online      bool      `json:"online"`
	Manual      bool      `json:"manual"`
	LastSeen    time.Time `json:"lastSeen"`
}

// ManualPeer 是用户手动添加的设备。DeviceID/Name/OS/Fingerprint 是
// 添加或探测成功后缓存的识别信息。
type ManualPeer struct {
	Address     string
	Port        int
	DeviceID    string
	Name        string
	OS          string
	Fingerprint string
}

// Options 是发现管理器的依赖。
type Options struct {
	DeviceID    string
	DeviceName  string
	OSName      string
	Version     string
	Fingerprint string
	Logger      *logx.Logger
	// OnChange 在设备列表变化时调用，可能从后台 goroutine 触发。
	OnChange func([]Device)
	// OnManualPeerLearned 在手动添加的设备被探测到新身份信息时调用。
	OnManualPeerLearned func(ManualPeer)
}

type record struct {
	device    Device
	lastSeen  time.Time
	addresses []string
	manualKey string
}

// Manager 维护 mDNS 广播、搜索和在线设备列表。
type Manager struct {
	mu   sync.Mutex
	opts Options

	mdns   map[string]*record // deviceId -> record
	manual map[string]*record // address:port -> record

	browseCancel context.CancelFunc

	advertiser   *zeroconf.Server
	advertisedAt string

	notifyTimer *time.Timer
	lastEmitted string

	probeNow chan struct{}
	stopped  bool
}

// New 创建发现管理器。此时不会打开任何套接字，需要调用 Start。
func New(options Options) *Manager {
	if options.OSName == "" {
		options.OSName = CurrentOSName()
	}
	return &Manager{
		opts:     options,
		mdns:     map[string]*record{},
		manual:   map[string]*record{},
		probeNow: make(chan struct{}, 1),
	}
}

// CurrentOSName 返回蓝图要求的系统标识（mac / windows）。
func CurrentOSName() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	case "windows":
		return "windows"
	default:
		return runtime.GOOS
	}
}

// SetIdentity 更新广播使用的设备信息。若正在广播，会自动重新注册。
func (m *Manager) SetIdentity(id, name, osName, version string) {
	m.mu.Lock()
	changed := m.opts.DeviceID != id || m.opts.DeviceName != name || m.opts.OSName != osName || m.opts.Version != version
	m.opts.DeviceID = id
	m.opts.DeviceName = name
	m.opts.OSName = osName
	m.opts.Version = version
	port := 0
	if m.advertiser != nil {
		port = portFromSignature(m.advertisedAt)
	}
	m.mu.Unlock()
	if changed && port > 0 {
		if err := m.Advertise(port); err != nil {
			m.logWarn("更新 mDNS 广播失败：%v", err)
		}
	}
}

// SetFingerprint 更新广播中的证书指纹。
func (m *Manager) SetFingerprint(fingerprint string) {
	m.mu.Lock()
	changed := m.opts.Fingerprint != fingerprint
	m.opts.Fingerprint = fingerprint
	port := 0
	if m.advertiser != nil {
		port = portFromSignature(m.advertisedAt)
	}
	m.mu.Unlock()
	if changed && port > 0 {
		if err := m.Advertise(port); err != nil {
			m.logWarn("更新 mDNS 指纹失败：%v", err)
		}
	}
}

// Start 开始持续搜索局域网内的同类设备，并启动在线探测和超时清理。
func (m *Manager) Start() {
	m.mu.Lock()
	if m.stopped || m.browseCancel != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.browseCancel = cancel
	m.mu.Unlock()

	// 外层循环负责 panic 恢复和自动重启；browseLoop 自身只在 ctx 结束时返回。
	supervise.Loop(m.opts.Logger, "mDNS 搜索", supervise.DefaultRestartDelay, ctx.Done(), func() {
		m.browseLoop(ctx)
	})
	supervise.Loop(m.opts.Logger, "设备在线探测", supervise.DefaultRestartDelay, ctx.Done(), func() {
		m.maintenanceLoop(ctx)
	})
}

// Stop 停止搜索并注销广播。
func (m *Manager) Stop() {
	m.mu.Lock()
	m.stopped = true
	cancel := m.browseCancel
	m.browseCancel = nil
	if m.notifyTimer != nil {
		m.notifyTimer.Stop()
		m.notifyTimer = nil
	}
	advertiser := m.advertiser
	m.advertiser = nil
	m.advertisedAt = ""
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if advertiser != nil {
		advertiser.Shutdown()
	}
}

// Advertise 在 mDNS 上注册本机服务。重复调用相同配置时不会重复注册。
func (m *Manager) Advertise(port int) error {
	if port <= 0 || port > 65535 {
		return &net.AddrError{Err: "端口号无效", Addr: strconv.Itoa(port)}
	}

	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return nil
	}
	id := m.opts.DeviceID
	name := m.opts.DeviceName
	osName := m.opts.OSName
	version := m.opts.Version
	fingerprint := m.opts.Fingerprint
	// 相同配置已经在广播时直接返回。
	if m.advertiser != nil && m.advertisedAt == advertiseSignature(id, name, osName, version, fingerprint, port) {
		m.mu.Unlock()
		return nil
	}
	previous := m.advertiser
	m.advertiser = nil
	m.advertisedAt = ""
	m.mu.Unlock()

	if previous != nil {
		previous.Shutdown()
	}

	if strings.TrimSpace(id) == "" {
		return nil
	}
	instance := "InnerShare-" + shortID(id)
	txt := []string{
		"id=" + id,
		"name=" + name,
		"os=" + osName,
		"ver=" + version,
	}
	if strings.TrimSpace(fingerprint) != "" {
		txt = append(txt, "fp="+fingerprint)
	}

	server, err := zeroconf.Register(instance, Service, Domain, port, txt, nil, zeroconf.TTL(advertiseTTL))
	if err != nil {
		return err
	}

	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		server.Shutdown()
		return nil
	}
	m.advertiser = server
	m.advertisedAt = advertiseSignature(id, name, osName, version, fingerprint, port)
	m.mu.Unlock()
	m.logInfo("已广播设备发现：%s (%s:%d)", name, id, port)
	return nil
}

// StopAdvertising 注销 mDNS 广播（关闭共享时调用）。搜索会继续进行。
func (m *Manager) StopAdvertising() {
	m.mu.Lock()
	advertiser := m.advertiser
	m.advertiser = nil
	m.advertisedAt = ""
	m.mu.Unlock()
	if advertiser != nil {
		advertiser.Shutdown()
		m.logInfo("已停止设备发现广播")
	}
}

// Advertising 报告当前是否正在广播。
func (m *Manager) Advertising() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.advertiser != nil
}

// Refresh 在本机 IP 变化后重新注册 mDNS 广播、重启搜索并立即探测设备。
//
// 监听端口都绑定在 0.0.0.0，IP 变化不需要重启设备通道或可选协议。
func (m *Manager) Refresh() {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	advertiser := m.advertiser
	port := 0
	if advertiser != nil {
		port = portFromSignature(m.advertisedAt)
		m.advertiser = nil
		m.advertisedAt = ""
	}
	cancel := m.browseCancel
	m.browseCancel = nil
	m.mu.Unlock()

	if advertiser != nil {
		advertiser.Shutdown()
	}
	if cancel != nil {
		cancel()
	}
	if port > 0 {
		if err := m.Advertise(port); err != nil {
			m.logWarn("网络变化后重新广播失败：%v", err)
		}
	}
	m.triggerProbe()
	m.Start()
}

// SetManualPeers 替换手动添加的设备列表。保留已探测到的地址和在线状态。
func (m *Manager) SetManualPeers(peers []ManualPeer) {
	m.mu.Lock()
	previous := m.manual
	next := make(map[string]*record, len(peers))
	for _, item := range peers {
		address := strings.TrimSpace(item.Address)
		port := item.Port
		if port <= 0 {
			port = 45200
		}
		if address == "" {
			continue
		}
		key := manualKey(address, port)
		if old, ok := previous[key]; ok {
			old.manualKey = key
			old.device.Manual = true
			old.device.Address = address
			old.device.Port = port
			if item.DeviceID != "" {
				old.device.ID = item.DeviceID
			}
			if item.Name != "" {
				old.device.Name = item.Name
			}
			if item.OS != "" {
				old.device.OS = item.OS
			}
			if item.Fingerprint != "" {
				old.device.Fingerprint = item.Fingerprint
			}
			next[key] = old
			continue
		}
		id := item.DeviceID
		if id == "" {
			id = manualFallbackID(key)
		}
		next[key] = &record{
			manualKey: key,
			device: Device{
				ID:          id,
				Name:        firstNonEmpty(item.Name, address),
				OS:          item.OS,
				Fingerprint: item.Fingerprint,
				Address:     address,
				Port:        port,
				Online:      false,
				Manual:      true,
			},
		}
	}
	m.manual = next
	m.mu.Unlock()
	m.notify()
	m.triggerProbe()
}

// Devices 返回合并后的设备列表：同一台设备的手动条目会和 mDNS 发现合并为一项。
func (m *Manager) Devices() []Device {
	m.mu.Lock()
	devices := m.buildLocked()
	m.mu.Unlock()
	return devices
}

// Find 按 deviceId（或手动设备的回退 ID）查找设备。
func (m *Manager) Find(id string) (Device, bool) {
	for _, device := range m.Devices() {
		if device.ID == id {
			return device, true
		}
	}
	return Device{}, false
}

// MarkOffline 在连接失败时立即把设备标记为离线。
func (m *Manager) MarkOffline(id string) {
	m.mu.Lock()
	changed := false
	if rec, ok := m.mdns[id]; ok && rec.device.Online {
		rec.device.Online = false
		rec.lastSeen = time.Time{}
		changed = true
	}
	for _, rec := range m.manual {
		if rec.device.ID == id || manualFallbackID(rec.manualKey) == id {
			if rec.device.Online {
				rec.device.Online = false
				rec.lastSeen = time.Time{}
				changed = true
			}
		}
	}
	m.mu.Unlock()
	if changed {
		m.notify()
	}
}

// buildLocked 合并 mDNS 与手动设备。调用方必须持有 m.mu。
func (m *Manager) buildLocked() []Device {
	merged := make(map[string]Device, len(m.mdns)+len(m.manual))
	for _, rec := range m.mdns {
		merged[rec.device.ID] = rec.device
	}
	for _, rec := range m.manual {
		device := rec.device
		device.Manual = true
		if existing, ok := merged[device.ID]; ok && device.ID != "" && !strings.HasPrefix(device.ID, "manual:") {
			existing.Manual = true
			if existing.Address == "" {
				existing.Address = device.Address
				existing.Port = device.Port
			}
			if !existing.Online && device.Online {
				existing.Online = true
			}
			merged[device.ID] = existing
			continue
		}
		merged[device.ID] = device
	}
	devices := make([]Device, 0, len(merged))
	for _, device := range merged {
		if rec, ok := m.mdns[device.ID]; ok {
			device.LastSeen = rec.lastSeen
		}
		devices = append(devices, device)
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Online != devices[j].Online {
			return devices[i].Online
		}
		left := strings.ToLower(devices[i].Name)
		right := strings.ToLower(devices[j].Name)
		if left != right {
			return left < right
		}
		return devices[i].ID < devices[j].ID
	})
	return devices
}

func (m *Manager) browseLoop(ctx context.Context) {
	for ctx.Err() == nil {
		entries := make(chan *zeroconf.ServiceEntry, 32)
		done := make(chan struct{})
		stopConsume := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-stopConsume:
					return
				case entry, ok := <-entries:
					if !ok {
						return
					}
					if entry != nil {
						m.safeHandleMDNS(entry)
					}
				}
			}
		}()

		// zeroconf 在 context 取消时会自行关闭 entries；查询在早期失败时则可能
		// 不关闭。因此用独立的 stopConsume 结束消费 goroutine，避免依赖关闭行为。
		err := zeroconf.Browse(ctx, Service, Domain, entries, zeroconf.SelectIPTraffic(zeroconf.IPv4))
		close(stopConsume)
		<-done
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			m.logWarn("mDNS 搜索暂停，%s 后重试：%v", browseRetryDelay, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(browseRetryDelay):
		}
	}
}

// safeHandleMDNS 隔离单条 mDNS 记录的解析异常，避免一条坏记录终止搜索循环。
func (m *Manager) safeHandleMDNS(entry *zeroconf.ServiceEntry) {
	defer supervise.Recover(m.opts.Logger, "mDNS 记录处理")
	m.handleMDNS(entry)
}

func (m *Manager) handleMDNS(entry *zeroconf.ServiceEntry) {
	txt := parseTXT(entry.Text)
	id := strings.TrimSpace(txt["id"])
	m.mu.Lock()
	selfID := m.opts.DeviceID
	m.mu.Unlock()
	if id == "" || id == selfID {
		return
	}
	port := entry.Port
	if port <= 0 {
		return
	}
	var addresses []string
	seen := map[string]bool{}
	for _, ip := range entry.AddrIPv4 {
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
			continue
		}
		text := ip.String()
		if seen[text] {
			continue
		}
		seen[text] = true
		addresses = append(addresses, text)
	}
	sortAddressCandidates(addresses)
	if len(addresses) == 0 {
		// 有些响应只带 TXT/SRV，没有 A 记录。保留已有地址，等待后续响应。
		m.mu.Lock()
		_, ok := m.mdns[id]
		m.mu.Unlock()
		if !ok {
			return
		}
	}

	now := time.Now()
	m.mu.Lock()
	rec, ok := m.mdns[id]
	if !ok {
		rec = &record{device: Device{ID: id}}
		m.mdns[id] = rec
	}
	rec.lastSeen = now
	rec.device.Online = true
	rec.device.Name = firstNonEmpty(txt["name"], entry.Instance, id)
	rec.device.OS = txt["os"]
	rec.device.Version = txt["ver"]
	rec.device.Fingerprint = txt["fp"]
	rec.device.Port = port
	if len(addresses) > 0 {
		rec.addresses = addresses
		if rec.device.Address == "" || !contains(addresses, rec.device.Address) {
			rec.device.Address = addresses[0]
		}
	}
	m.mu.Unlock()

	if !ok {
		m.logInfo("发现设备：%s (%s, %s:%d)", rec.device.Name, id, rec.device.Address, port)
	}
	m.notify()

	// 在后台选择真正能连通的 IPv4，避免阻塞 mDNS 循环。
	if len(addresses) > 0 {
		supervise.Go(m.opts.Logger, "选择设备地址", func() {
			if reachable := pickReachable(addresses, port); reachable != "" {
				m.mu.Lock()
				if rec, ok := m.mdns[id]; ok && rec.device.Online {
					rec.device.Address = reachable
				}
				m.mu.Unlock()
				m.notify()
			}
		})
	}
}

func (m *Manager) maintenanceLoop(ctx context.Context) {
	probeTicker := time.NewTicker(probeInterval)
	sweepTicker := time.NewTicker(sweepInterval)
	defer probeTicker.Stop()
	defer sweepTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-probeTicker.C:
			m.probeAll(ctx)
		case <-m.probeNow:
			m.probeAll(ctx)
		case <-sweepTicker.C:
			m.sweep()
		}
	}
}

func (m *Manager) sweep() {
	now := time.Now()
	m.mu.Lock()
	changed := false
	for _, rec := range m.mdns {
		if rec.device.Online && now.Sub(rec.lastSeen) > OfflineAfter {
			rec.device.Online = false
			changed = true
		}
	}
	for _, rec := range m.manual {
		if rec.device.Online && now.Sub(rec.lastSeen) > OfflineAfter {
			rec.device.Online = false
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.logInfo("设备超时离线")
		m.notify()
	}
}

func (m *Manager) probeAll(ctx context.Context) {
	devices := m.Devices()
	if len(devices) == 0 {
		return
	}
	limit := make(chan struct{}, 4)
	var wait sync.WaitGroup
	for _, device := range devices {
		device := device
		if strings.TrimSpace(device.Address) == "" {
			continue
		}
		wait.Add(1)
		limit <- struct{}{}
		go func() {
			defer wait.Done()
			defer func() { <-limit }()
			defer supervise.Recover(m.opts.Logger, "设备探测")
			m.probeDevice(ctx, device)
		}()
	}
	wait.Wait()
}

func (m *Manager) probeDevice(ctx context.Context, device Device) {
	if ctx.Err() != nil {
		return
	}
	info, _, err := peer.FetchInfo(ctx, device.Address, device.Port)
	if err != nil {
		m.mu.Lock()
		changed := false
		if rec, ok := m.mdns[device.ID]; ok && rec.device.Online {
			rec.device.Online = false
			changed = true
		}
		for _, rec := range m.manual {
			if rec.device.ID == device.ID && rec.device.Online {
				rec.device.Online = false
				changed = true
			}
		}
		m.mu.Unlock()
		if changed {
			m.logInfo("设备离线：%s (%s:%d)：%v", device.Name, device.Address, device.Port, err)
			m.notify()
		}
		return
	}

	if info.DeviceID != "" && info.DeviceID != device.ID && !strings.HasPrefix(device.ID, "manual:") {
		// 这个地址现在属于另一台设备，旧的 mDNS 记录已经不可信。
		m.mu.Lock()
		delete(m.mdns, device.ID)
		m.mu.Unlock()
		m.notify()
		return
	}

	now := time.Now()
	learned := ManualPeer{}
	learnedChanged := false
	changed := false

	m.mu.Lock()
	if rec, ok := m.mdns[device.ID]; ok {
		rec.lastSeen = now
		rec.device.Online = info.ShareEnabled
		if info.DeviceName != "" {
			rec.device.Name = info.DeviceName
		}
		if info.AppVersion != "" {
			rec.device.Version = info.AppVersion
		}
		if info.OS != "" {
			rec.device.OS = osLabel(info.OS)
		}
		changed = true
	}
	for key, rec := range m.manual {
		if rec.device.ID != device.ID && manualFallbackID(key) != device.ID {
			continue
		}
		previousID := rec.device.ID
		previousName := rec.device.Name
		previousOS := rec.device.OS
		rec.lastSeen = now
		rec.device.Online = info.ShareEnabled
		if info.DeviceName != "" {
			rec.device.Name = info.DeviceName
		}
		if info.AppVersion != "" {
			rec.device.Version = info.AppVersion
		}
		if info.OS != "" {
			rec.device.OS = osLabel(info.OS)
		}
		if info.DeviceID != "" && rec.device.ID != info.DeviceID {
			rec.device.ID = info.DeviceID
		}
		if rec.device.ID != previousID || rec.device.Name != previousName || rec.device.OS != previousOS {
			learnedChanged = true
		}
		learned = ManualPeer{
			Address:     rec.device.Address,
			Port:        rec.device.Port,
			DeviceID:    rec.device.ID,
			Name:        rec.device.Name,
			OS:          rec.device.OS,
			Fingerprint: rec.device.Fingerprint,
		}
		changed = true
	}
	m.mu.Unlock()

	if learnedChanged && m.opts.OnManualPeerLearned != nil {
		m.opts.OnManualPeerLearned(learned)
	}
	if changed {
		if !info.ShareEnabled {
			m.logInfo("设备已关闭共享：%s", info.DeviceName)
		}
		m.notify()
	}
}

func (m *Manager) triggerProbe() {
	select {
	case m.probeNow <- struct{}{}:
	default:
	}
}

func (m *Manager) notify() {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	if m.notifyTimer != nil {
		m.notifyTimer.Stop()
	}
	m.notifyTimer = time.AfterFunc(200*time.Millisecond, m.emit)
	m.mu.Unlock()
}

func (m *Manager) emit() {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.notifyTimer = nil
	devices := m.buildLocked()
	signature := deviceSignature(devices)
	changed := signature != m.lastEmitted
	m.lastEmitted = signature
	callback := m.opts.OnChange
	m.mu.Unlock()
	if changed && callback != nil {
		callback(devices)
	}
}

func (m *Manager) logInfo(format string, args ...any) {
	if m.opts.Logger != nil {
		m.opts.Logger.Infof(format, args...)
	}
}

func (m *Manager) logWarn(format string, args ...any) {
	if m.opts.Logger != nil {
		m.opts.Logger.Warnf(format, args...)
	}
}

func parseTXT(values []string) map[string]string {
	result := make(map[string]string, len(values))
	for _, value := range values {
		key, rest, ok := strings.Cut(value, "=")
		if !ok {
			continue
		}
		result[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(unescapeDNSTXT(rest))
	}
	return result
}

// unescapeDNSTXT 还原 miekg/dns 在解包 TXT 时对非 ASCII 字节和特殊字符做的转义。
// 例如中文 UTF-8 字节会变成 8q；不还原会显示为乱码。
func unescapeDNSTXT(value string) string {
	if !strings.Contains(value, "\\") {
		return value
	}
	var builder strings.Builder
	builder.Grow(len(value))
	for index := 0; index < len(value); index++ {
		if value[index] != '\\' || index+1 >= len(value) {
			builder.WriteByte(value[index])
			continue
		}
		if index+3 < len(value) && isDigit(value[index+1]) && isDigit(value[index+2]) && isDigit(value[index+3]) {
			number := int(value[index+1]-'0')*100 + int(value[index+2]-'0')*10 + int(value[index+3]-'0')
			builder.WriteByte(byte(number))
			index += 3
			continue
		}
		builder.WriteByte(value[index+1])
		index++
	}
	return builder.String()
}

func isDigit(char byte) bool { return char >= '0' && char <= '9' }

func manualKey(address string, port int) string {
	return net.JoinHostPort(strings.TrimSpace(address), strconv.Itoa(port))
}

func manualFallbackID(key string) string {
	return "manual:" + key
}

func shortID(id string) string {
	compact := strings.ReplaceAll(id, "-", "")
	if len(compact) > 8 {
		compact = compact[:8]
	}
	if compact == "" {
		compact = "device"
	}
	return compact
}

func advertiseSignature(id, name, osName, version, fingerprint string, port int) string {
	return strings.Join([]string{id, name, osName, version, fingerprint, strconv.Itoa(port)}, "\x00")
}

func deviceSignature(devices []Device) string {
	var builder strings.Builder
	for _, device := range devices {
		builder.WriteString(device.ID)
		builder.WriteByte('|')
		builder.WriteString(device.Name)
		builder.WriteByte('|')
		builder.WriteString(device.OS)
		builder.WriteByte('|')
		builder.WriteString(device.Version)
		builder.WriteByte('|')
		builder.WriteString(device.Fingerprint)
		builder.WriteByte('|')
		builder.WriteString(device.Address)
		builder.WriteByte('|')
		builder.WriteString(strconv.Itoa(device.Port))
		builder.WriteByte('|')
		if device.Online {
			builder.WriteByte('1')
		} else {
			builder.WriteByte('0')
		}
		builder.WriteByte('|')
		if device.Manual {
			builder.WriteByte('1')
		} else {
			builder.WriteByte('0')
		}
		builder.WriteByte('\n')
	}
	return builder.String()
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

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// sortAddressCandidates 优先尝试常见局域网地址，其次链路本地地址。
func sortAddressCandidates(addresses []string) {
	sort.SliceStable(addresses, func(i, j int) bool {
		return addressRank(addresses[i]) < addressRank(addresses[j])
	})
}

func addressRank(address string) int {
	ip := net.ParseIP(address)
	if ip == nil {
		return 3
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return 4
	}
	switch {
	case ip4[0] == 192 && ip4[1] == 168:
		return 0
	case ip4[0] == 10:
		return 0
	case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
		return 1
	case ip4[0] == 169 && ip4[1] == 254:
		return 2
	default:
		return 1
	}
}

// pickReachable 按优先级依次尝试 IPv4，返回第一个能建立 TCP 连接的地址。
// 顺序尝试可以避免并发时随机选中 VPN/代理网卡等次要地址。
func pickReachable(addresses []string, port int) string {
	for _, address := range addresses {
		conn, err := net.DialTimeout("tcp4", net.JoinHostPort(address, strconv.Itoa(port)), dialTimeout)
		if err != nil {
			continue
		}
		_ = conn.Close()
		return address
	}
	return ""
}

// portFromSignature 从广播签名中取出端口（签名的最后一个字段）。
func portFromSignature(signature string) int {
	parts := strings.Split(signature, "\x00")
	if len(parts) < 6 {
		return 0
	}
	number, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return 0
	}
	return number
}
