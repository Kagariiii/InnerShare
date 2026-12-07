// Package privatenet 限制网络服务只接受蓝图允许的局域网私有地址来源。
//
// 允许的来源：10.0.0.0/8、172.16.0.0/12、192.168.0.0/16、169.254.0.0/16、
// 127.0.0.0/8，以及 IPv6 的 ::1、fe80::/10、fc00::/7。其他来源的连接会被
// 直接关闭，不会进入 HTTP/SSH 协议处理。
package privatenet

import (
	"net"
	"strings"
)

// Listener 包装 net.Listener，丢弃非私有地址来源的连接。
type Listener struct {
	net.Listener
}

// Wrap 返回只接受私有地址来源的 Listener。
func Wrap(listener net.Listener) net.Listener {
	if listener == nil {
		return nil
	}
	return &Listener{Listener: listener}
}

// Accept 循环接受连接，直到拿到一个私有地址来源的连接。
func (l *Listener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if IsAllowedAddr(conn.RemoteAddr()) {
			return conn, nil
		}
		_ = conn.Close()
	}
}

// IsAllowedAddr 判断连接来源地址是否允许访问。
func IsAllowedAddr(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		host = addr.String()
	}
	return IsAllowedIP(net.ParseIP(host))
}

// IsAllowedIP 判断 IP 是否属于蓝图允许的私有来源。
func IsAllowedIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4.IsLoopback() ||
			ip4[0] == 10 ||
			(ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) ||
			(ip4[0] == 192 && ip4[1] == 168) ||
			(ip4[0] == 169 && ip4[1] == 254)
	}
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return true
	}
	// fc00::/7 唯一本地地址。
	return len(ip) == net.IPv6len && (ip[0]&0xfe) == 0xfc
}

// ClientIP 从 RemoteAddr 中取出 IP 文本，供认证失败计数和日志使用。
func ClientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		return strings.TrimSpace(remoteAddr)
	}
	return host
}
