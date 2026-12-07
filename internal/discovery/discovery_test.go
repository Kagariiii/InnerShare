package discovery

import (
	"context"
	"net"
	"testing"
	"time"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/config"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"
)

func TestParseTXT(t *testing.T) {
	values := parseTXT([]string{"id=abc", "name=书房的 Mac", "OS=mac", "ver=0.1.0", "fp=SHA256:AA", "broken"})
	if values["id"] != "abc" || values["name"] != "书房的 Mac" || values["os"] != "mac" {
		t.Fatalf("TXT 解析不正确: %+v", values)
	}
	if values["fp"] != "SHA256:AA" || values["ver"] != "0.1.0" {
		t.Fatalf("TXT 解析不正确: %+v", values)
	}
	if _, ok := values["broken"]; ok {
		t.Fatalf("没有等号的项应被忽略: %+v", values)
	}
}

func TestParseTXTUnescapesChinese(t *testing.T) {
	// miekg/dns 会把 UTF-8 字节转义成 \DDD。
	values := parseTXT([]string{`name=InnerShare \230\168\161\230\139\159 B`, "id=abc"})
	if values["name"] != "InnerShare 模拟 B" {
		t.Fatalf("中文名称未正确还原：%q", values["name"])
	}
	if values["id"] != "abc" {
		t.Fatalf("普通值不应受影响：%q", values["id"])
	}
	if unescapeDNSTXT(`a\\b`) != `a\b` {
		t.Fatalf("反斜杠转义处理不正确：%q", unescapeDNSTXT(`a\\b`))
	}
}

func TestDevicesMergeManualAndMDNS(t *testing.T) {
	manager := New(Options{DeviceID: "self"})
	now := time.Now()
	manager.mdns["device-a"] = &record{
		device:   Device{ID: "device-a", Name: "A", OS: "mac", Address: "192.168.1.10", Port: 45200, Online: true},
		lastSeen: now,
	}
	manager.manual = map[string]*record{
		// 和 mDNS 发现的是同一台设备，应合并为一项并标记为手动添加。
		"192.168.1.10:45200": {
			manualKey: "192.168.1.10:45200",
			device:    Device{ID: "device-a", Name: "A", OS: "mac", Address: "192.168.1.10", Port: 45200, Online: true, Manual: true},
			lastSeen:  now,
		},
		// 只手动添加、当前离线的设备。
		"10.0.0.9:45200": {
			manualKey: "10.0.0.9:45200",
			device:    Device{ID: "device-b", Name: "B", OS: "windows", Address: "10.0.0.9", Port: 45200, Manual: true},
		},
	}

	devices := manager.Devices()
	if len(devices) != 2 {
		t.Fatalf("应合并为 2 项，实际 %d 项: %+v", len(devices), devices)
	}
	if devices[0].ID != "device-a" || !devices[0].Online || !devices[0].Manual {
		t.Fatalf("在线设备应排在最前并标记为手动: %+v", devices[0])
	}
	if devices[1].ID != "device-b" || devices[1].Online {
		t.Fatalf("离线设备状态不正确: %+v", devices[1])
	}
}

func TestMarkOffline(t *testing.T) {
	manager := New(Options{DeviceID: "self"})
	manager.mdns["device-a"] = &record{
		device:   Device{ID: "device-a", Name: "A", Online: true},
		lastSeen: time.Now(),
	}
	manager.MarkOffline("device-a")
	if device, ok := manager.Find("device-a"); !ok || device.Online {
		t.Fatalf("设备应被标记为离线: %+v", device)
	}
}

func TestSweepMarksStaleDevicesOffline(t *testing.T) {
	manager := New(Options{DeviceID: "self"})
	manager.mdns["device-a"] = &record{
		device:   Device{ID: "device-a", Online: true},
		lastSeen: time.Now().Add(-OfflineAfter - time.Second),
	}
	manager.manual["10.0.0.9:45200"] = &record{
		manualKey: "10.0.0.9:45200",
		device:    Device{ID: "device-b", Online: true},
		lastSeen:  time.Now().Add(-OfflineAfter - time.Second),
	}
	manager.sweep()
	if manager.mdns["device-a"].device.Online {
		t.Fatal("超过 90 秒没有消息的 mDNS 设备应离线")
	}
	if manager.manual["10.0.0.9:45200"].device.Online {
		t.Fatal("超过 90 秒没有消息的手动设备应离线")
	}
}

func TestPickReachable(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()

	chosen := pickReachable([]string{"192.0.2.1", "127.0.0.1"}, port)
	if chosen != "127.0.0.1" {
		t.Fatalf("应选择能连通的 IPv4，实际：%q", chosen)
	}
}

func TestAddressRankPrefersPrivate(t *testing.T) {
	addresses := []string{"169.254.10.10", "172.16.0.5", "192.168.1.8"}
	sortAddressCandidates(addresses)
	if addresses[2] != "169.254.10.10" {
		t.Fatalf("链路本地地址应排最后: %v", addresses)
	}
	if addresses[0] != "172.16.0.5" && addresses[0] != "192.168.1.8" {
		t.Fatalf("私网地址应排在前面: %v", addresses)
	}
}

func TestProbeMarksOfflineWhenShareDisabledOrUnreachable(t *testing.T) {
	store, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	authService := auth.New(store)
	if err := authService.SetPassword("innershare", "password123"); err != nil {
		t.Fatal(err)
	}
	certificate, err := peer.LoadOrCreateCertificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	guard, err := fsguard.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server, err := peer.NewServer(peer.Options{
		Certificate: certificate,
		Auth:        authService,
		DeviceID:    "remote-device",
		DeviceName:  "远端设备",
		Version:     "0.1.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if err := server.Start(port, guard); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	manager := New(Options{DeviceID: "self"})
	manager.manual["127.0.0.1:45200"] = &record{
		manualKey: "127.0.0.1:45200",
		device:    Device{ID: "remote-device", Name: "远端设备", Address: "127.0.0.1", Port: port, Online: true, Manual: true},
		lastSeen:  time.Now(),
	}
	device := Device{ID: "remote-device", Name: "远端设备", Address: "127.0.0.1", Port: port}

	manager.probeDevice(context.Background(), device)
	if !manager.manual["127.0.0.1:45200"].device.Online {
		t.Fatal("共享开启且可连接时应保持在线")
	}

	server.SetEnabled(false)
	manager.probeDevice(context.Background(), device)
	if manager.manual["127.0.0.1:45200"].device.Online {
		t.Fatal("对方关闭共享后应标记离线")
	}

	server.SetEnabled(true)
	manager.probeDevice(context.Background(), device)
	if !manager.manual["127.0.0.1:45200"].device.Online {
		t.Fatal("重新开启共享后应恢复在线")
	}

	server.Stop()
	manager.probeDevice(context.Background(), device)
	if manager.manual["127.0.0.1:45200"].device.Online {
		t.Fatal("/api/info 探测失败后应标记离线")
	}
}
