package privatenet_test

import (
	"net"
	"testing"

	"com.innershare.app/internal/privatenet"
)

func TestIsAllowedIP(t *testing.T) {
	allowed := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"172.31.255.254",
		"192.168.1.20",
		"169.254.10.20",
		"::1",
		"fe80::1",
		"fc00::1",
		"fd12:3456::1",
	}
	for _, value := range allowed {
		if !privatenet.IsAllowedIP(net.ParseIP(value)) {
			t.Errorf("%s 应允许", value)
		}
	}

	denied := []string{
		"8.8.8.8",
		"1.1.1.1",
		"172.15.0.1",
		"172.32.0.1",
		"192.169.1.1",
		"2001:4860:4860::8888",
	}
	for _, value := range denied {
		if privatenet.IsAllowedIP(net.ParseIP(value)) {
			t.Errorf("%s 应拒绝", value)
		}
	}
	if privatenet.IsAllowedIP(nil) {
		t.Error("nil IP 应拒绝")
	}
}

func TestClientIP(t *testing.T) {
	if got := privatenet.ClientIP("192.168.1.5:5000"); got != "192.168.1.5" {
		t.Fatalf("ClientIP = %q", got)
	}
	if got := privatenet.ClientIP("[fe80::1]:5000"); got != "fe80::1" {
		t.Fatalf("IPv6 ClientIP = %q", got)
	}
	if got := privatenet.ClientIP("bad-address"); got != "bad-address" {
		t.Fatalf("无法解析时应原样返回: %q", got)
	}
}
