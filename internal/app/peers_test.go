package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"com.innershare.app/internal/auth"
	"com.innershare.app/internal/config"
	"com.innershare.app/internal/discovery"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"

	"github.com/zalando/go-keyring"
)

type remotePeer struct {
	port        int
	fingerprint string
	root        string
}

func startRemotePeer(t *testing.T) remotePeer {
	t.Helper()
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
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "子目录"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "说明.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	guard, err := fsguard.New(root)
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
	port := freeTCPPort(t)
	if err := server.Start(port, guard); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return remotePeer{port: port, fingerprint: certificate.Fingerprint(), root: root}
}

// attachFakeKeyring 让测试不访问真实的系统钥匙串。
func attachFakeKeyring(service *Service, secrets map[string]string) {
	service.keyringGet = func(_, user string) (string, error) {
		if value, ok := secrets[user]; ok {
			return value, nil
		}
		return "", keyring.ErrNotFound
	}
	service.keyringSet = func(_, user, password string) error {
		secrets[user] = password
		return nil
	}
	service.keyringDelete = func(_, user string) error {
		if _, ok := secrets[user]; !ok {
			return keyring.ErrNotFound
		}
		delete(secrets, user)
		return nil
	}
}

func useFakeKeyring(service *Service) map[string]string {
	secrets := map[string]string{}
	attachFakeKeyring(service, secrets)
	return secrets
}

func newPeerService(t *testing.T, manual discovery.ManualPeer) (*Service, *config.Store, map[string]string) {
	t.Helper()
	service, store := newTestService(t)
	secrets := useFakeKeyring(service)
	service.discovery.SetManualPeers([]discovery.ManualPeer{manual})
	return service, store, secrets
}

func TestConnectPeerAndBrowse(t *testing.T) {
	remote := startRemotePeer(t)
	service, store, secrets := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device",
		Name: "远端设备", OS: "mac", Fingerprint: remote.fingerprint,
	})

	result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123", Remember: true})
	if !result.OK {
		t.Fatalf("连接失败：%+v", result)
	}
	if result.Path != "/" || len(result.Entries) != 2 {
		t.Fatalf("根目录结果不正确：%+v", result.Entries)
	}
	if !result.Entries[0].IsDir || result.Entries[0].Name != "子目录" {
		t.Fatalf("文件夹应排在前面：%+v", result.Entries)
	}
	if secrets["remote-device"] != "password123" {
		t.Fatalf("勾选记住密码后应写入钥匙串：%+v", secrets)
	}

	known := store.Snapshot().KnownPeers["remote-device"]
	if known.CertFingerprint != remote.fingerprint || known.Username != "innershare" {
		t.Fatalf("首次连接应记录证书指纹和用户名：%+v", known)
	}

	sub := service.ListPeerDir(ListPeerDirInput{PeerID: "remote-device", Path: "/子目录"})
	if !sub.OK || len(sub.Entries) != 0 {
		t.Fatalf("浏览子目录失败：%+v", sub)
	}

	// 新服务实例（相当于重启应用）没有内存会话，应使用钥匙串里的密码。
	restarted := NewService(store, auth.New(store), nil)
	attachFakeKeyring(restarted, secrets)
	restarted.discovery.SetManualPeers([]discovery.ManualPeer{{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device", Name: "远端设备",
	}})
	again := restarted.ListPeerDir(ListPeerDirInput{PeerID: "remote-device", Path: "/"})
	if !again.OK {
		t.Fatalf("重启后应使用记住的密码直接浏览：%+v", again)
	}
}

func TestConnectPeerWrongPassword(t *testing.T) {
	remote := startRemotePeer(t)
	service, _, secrets := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device", Name: "远端设备",
	})

	result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "wrong-password", Remember: true})
	if result.OK {
		t.Fatal("错误密码不应连接成功")
	}
	if result.Code != fsguard.CodeAuthFailed || !result.NeedsPassword {
		t.Fatalf("应提示密码错误并允许重输：%+v", result)
	}
	if len(secrets) != 0 {
		t.Fatalf("密码错误时不应保存密码：%+v", secrets)
	}
}

func TestConnectPeerCertificateChangeRequiresTrust(t *testing.T) {
	remote := startRemotePeer(t)
	service, store, _ := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device", Name: "远端设备",
	})
	if result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123", Remember: false}); !result.OK {
		t.Fatalf("首次连接失败：%+v", result)
	}

	wrong := "SHA256:" + strings.Repeat("AA:", 31) + "AA"
	if err := store.Update(func(cfg *config.Config) error {
		entry := cfg.KnownPeers["remote-device"]
		entry.CertFingerprint = wrong
		cfg.KnownPeers["remote-device"] = entry
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	changed := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123", Remember: false})
	if changed.OK || !changed.CertificateChanged {
		t.Fatalf("证书变化时应要求用户确认：%+v", changed)
	}
	if changed.Fingerprint != remote.fingerprint {
		t.Fatalf("应返回实际证书指纹：%+v", changed)
	}
	if store.Snapshot().KnownPeers["remote-device"].CertFingerprint != wrong {
		t.Fatal("用户确认前不应更新证书指纹")
	}

	if err := service.TrustPeerCertificate("remote-device", changed.Fingerprint); err != nil {
		t.Fatal(err)
	}
	trusted := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123", Remember: false})
	if !trusted.OK {
		t.Fatalf("信任新证书后应能连接：%+v", trusted)
	}
	if store.Snapshot().KnownPeers["remote-device"].CertFingerprint != remote.fingerprint {
		t.Fatal("信任后应更新证书指纹")
	}
}

func TestForgetPeerPassword(t *testing.T) {
	remote := startRemotePeer(t)
	service, _, secrets := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device", Name: "远端设备",
	})
	result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123", Remember: true})
	if !result.OK {
		t.Fatalf("连接失败：%+v", result)
	}
	if !service.ListDevices()[0].HasSavedPassword {
		t.Fatal("勾选记住密码后应显示已保存密码")
	}
	if err := service.ForgetPeerPassword("remote-device"); err != nil {
		t.Fatal(err)
	}
	if len(secrets) != 0 {
		t.Fatalf("忘记密码后钥匙串应为空：%+v", secrets)
	}
	if service.ListDevices()[0].HasSavedPassword {
		t.Fatal("忘记密码后不应再显示已保存密码")
	}
	needsPassword := service.ListPeerDir(ListPeerDirInput{PeerID: "remote-device", Path: "/"})
	if needsPassword.OK || !needsPassword.NeedsPassword {
		t.Fatalf("忘记密码后浏览应要求重新输入：%+v", needsPassword)
	}
}

func TestDisconnectPeerKeepsSavedPassword(t *testing.T) {
	remote := startRemotePeer(t)
	service, _, secrets := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device", Name: "远端设备",
	})
	result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123", Remember: true})
	if !result.OK {
		t.Fatalf("连接失败：%+v", result)
	}
	if _, ok := service.session("remote-device"); !ok {
		t.Fatal("连接后应有会话")
	}

	if err := service.DisconnectPeer("remote-device"); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.session("remote-device"); ok {
		t.Fatal("断开连接后应清除会话")
	}
	if len(secrets) != 1 || !service.ListDevices()[0].HasSavedPassword {
		t.Fatal("断开连接不应删除钥匙串中保存的密码")
	}
	if result := service.ListPeerDir(ListPeerDirInput{PeerID: "remote-device", Path: "/"}); !result.OK {
		t.Fatalf("使用已保存密码重新连接应成功：%+v", result)
	}
}

func TestAddAndRemoveManualPeer(t *testing.T) {
	remote := startRemotePeer(t)
	service, store := newTestService(t)
	useFakeKeyring(service)

	view, err := service.AddManualPeer("127.0.0.1:" + strconv.Itoa(remote.port))
	if err != nil {
		t.Fatalf("手动添加失败：%v", err)
	}
	if view.ID != "remote-device" || view.Name != "远端设备" || !view.Manual || !view.Online {
		t.Fatalf("手动添加返回的设备信息不正确：%+v", view)
	}
	if len(store.Snapshot().ManualPeers) != 1 {
		t.Fatalf("手动设备应保存到配置：%+v", store.Snapshot().ManualPeers)
	}

	// 重复添加同一地址不会产生重复项。
	if _, err := service.AddManualPeer("127.0.0.1:" + strconv.Itoa(remote.port)); err != nil {
		t.Fatal(err)
	}
	if len(store.Snapshot().ManualPeers) != 1 {
		t.Fatalf("不应重复保存手动设备：%+v", store.Snapshot().ManualPeers)
	}

	removed, err := service.RemoveManualPeer("remote-device")
	if err != nil || !removed {
		t.Fatalf("移除手动设备失败：%v %v", removed, err)
	}
	if len(store.Snapshot().ManualPeers) != 0 {
		t.Fatalf("手动设备应被移除：%+v", store.Snapshot().ManualPeers)
	}
}

func TestAddManualPeerConnectionFailure(t *testing.T) {
	service, _ := newTestService(t)
	useFakeKeyring(service)
	port := freeTCPPort(t)
	_, err := service.AddManualPeer("127.0.0.1:" + strconv.Itoa(port))
	if err == nil || err.Error() != "无法连接到该地址，请确认对方已开启共享" {
		t.Fatalf("连接失败提示不正确：%v", err)
	}
}

func TestParseManualAddress(t *testing.T) {
	cases := []struct {
		input string
		host  string
		port  int
		bad   bool
	}{
		{"192.168.1.20", "192.168.1.20", 45200, false},
		{"192.168.1.20:45201", "192.168.1.20", 45201, false},
		{"https://192.168.1.20:9000", "192.168.1.20", 9000, false},
		{" 127.0.0.1 ", "127.0.0.1", 45200, false},
		{"", "", 0, true},
		{"example.com", "", 0, true},
		{"192.168.1.20:0", "", 0, true},
		{"192.168.1.20:70000", "", 0, true},
		{"192.168.1.20/path", "", 0, true},
		{"::1", "", 0, true},
	}
	for _, item := range cases {
		host, port, err := parseManualAddress(item.input)
		if item.bad {
			if err == nil {
				t.Errorf("%q 应被拒绝", item.input)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q 解析失败：%v", item.input, err)
			continue
		}
		if host != item.host || port != item.port {
			t.Errorf("%q 解析为 %s:%d，期望 %s:%d", item.input, host, port, item.host, item.port)
		}
	}
}

func TestValidFingerprint(t *testing.T) {
	valid := "SHA256:" + strings.Repeat("AB:", 31) + "AB"
	if !validFingerprint(valid) {
		t.Fatal("合法指纹不应被拒绝")
	}
	for _, bad := range []string{"", "AB", "SHA256:ZZ", "SHA256:" + strings.Repeat("AB:", 30)} {
		if validFingerprint(bad) {
			t.Fatalf("非法指纹不应通过：%q", bad)
		}
	}
}

func TestPeerEntryFormatting(t *testing.T) {
	if formatPeerSize(peer.Entry{Size: 2048}) != "2.0 KB" {
		t.Fatalf("大小格式化不正确：%s", formatPeerSize(peer.Entry{Size: 2048}))
	}
	if formatPeerSize(peer.Entry{IsDir: true}) != "—" {
		t.Fatal("文件夹大小应显示为 —")
	}
	if peerEntryType("照片.JPG") != "image" || peerEntryType("说明.md") != "markdown" || peerEntryType("a.zip") != "other" {
		t.Fatal("文件类型判断不正确")
	}
	if displayPeerPath("foo/bar") != "/foo/bar" || displayPeerPath("") != "/" {
		t.Fatal("路径显示格式不正确")
	}
}
