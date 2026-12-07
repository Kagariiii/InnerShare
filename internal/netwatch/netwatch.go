// Package netwatch 检测本机局域网 IP 变化。
//
// 每 5 秒读取一次本机非回环 IPv4 地址；列表发生变化（例如切换 Wi‑Fi、
// DHCP 续约、网线插拔）时调用回调，让上层重新注册 mDNS 广播、刷新界面上的
// 连接地址并重新探测设备。服务监听 0.0.0.0，因此不需要重启监听。
package netwatch

import (
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"com.innershare.app/internal/logx"
)

// Interval 是默认的检查间隔。
const Interval = 5 * time.Second

// Source 返回当前本机局域网地址。
type Source func() ([]string, error)

// Watcher 周期检查地址列表并在变化时回调。
type Watcher struct {
	interval time.Duration
	source   Source
	onChange func([]string)
	logger   *logx.Logger

	mu      sync.Mutex
	last    string
	first   bool
	started bool
	stopped bool
	stop    chan struct{}
	done    chan struct{}
}

// New 创建地址监听器。source 为 nil 时使用 LocalAddresses。
func New(interval time.Duration, source Source, onChange func([]string), logger *logx.Logger) *Watcher {
	if interval <= 0 {
		interval = Interval
	}
	if source == nil {
		source = LocalAddresses
	}
	return &Watcher{
		interval: interval,
		source:   source,
		onChange: onChange,
		logger:   logger,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
}

// Start 启动周期检查。重复调用不会启动多个 goroutine。
func (w *Watcher) Start() {
	w.mu.Lock()
	if w.started || w.stopped {
		w.mu.Unlock()
		return
	}
	w.started = true
	w.mu.Unlock()
	go w.run()
}

// Stop 停止检查并等待 goroutine 退出。可以重复调用。
func (w *Watcher) Stop() {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	w.stopped = true
	started := w.started
	w.mu.Unlock()
	close(w.stop)
	if started {
		<-w.done
	}
}

func (w *Watcher) run() {
	defer close(w.done)
	// 首次读取只记录基线，不触发回调，避免启动时重复刷新。
	w.poll(false)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-ticker.C:
			w.poll(true)
		}
	}
}

func (w *Watcher) poll(notify bool) {
	addresses, err := w.source()
	if err != nil {
		if w.logger != nil {
			w.logger.Warnf("读取本机网络地址失败：%v", err)
		}
		return
	}
	addresses = normalize(addresses)
	key := strings.Join(addresses, ",")

	w.mu.Lock()
	previous := w.last
	first := !w.first
	w.last = key
	w.first = true
	w.mu.Unlock()

	if !notify || first || previous == key {
		return
	}
	if w.logger != nil {
		w.logger.Infof("本机网络地址变化：%s → %s", printable(previous), printable(key))
	}
	if w.onChange != nil {
		func() {
			defer func() {
				if value := recover(); value != nil && w.logger != nil {
					w.logger.Warnf("网络变化回调发生 panic：%v", value)
				}
			}()
			w.onChange(addresses)
		}()
	}
}

// LocalAddresses 返回本机所有已启用、非回环的 IPv4 地址，去重并排序。
func LocalAddresses() ([]string, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var addresses []string
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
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
			default:
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsUnspecified() {
				continue
			}
			text := ip4.String()
			if seen[text] {
				continue
			}
			seen[text] = true
			addresses = append(addresses, text)
		}
	}
	sort.Strings(addresses)
	return addresses, nil
}

func normalize(addresses []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(addresses))
	for _, address := range addresses {
		address = strings.TrimSpace(address)
		if address == "" || seen[address] {
			continue
		}
		seen[address] = true
		result = append(result, address)
	}
	sort.Strings(result)
	return result
}

func printable(key string) string {
	if key == "" {
		return "无"
	}
	return key
}
