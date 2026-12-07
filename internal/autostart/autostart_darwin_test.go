//go:build darwin

package autostart

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func useTempLaunchAgent(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "com.innershare.app.plist")
	previous := launchAgentPath
	launchAgentPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { launchAgentPath = previous })
	return path
}

func TestLaunchAgentEnableDisable(t *testing.T) {
	path := useTempLaunchAgent(t)

	if enabled, err := IsEnabled(); err != nil || enabled {
		t.Fatalf("初始状态应为未开启：enabled=%v err=%v", enabled, err)
	}
	if err := SetEnabled(true); err != nil {
		t.Fatalf("写入启动项失败：%v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{
		"<string>" + Label + "</string>",
		"<key>RunAtLoad</key>",
		"<true/>",
		HiddenArgument,
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("plist 缺少 %q：\n%s", want, content)
		}
	}
	if strings.Contains(content, "KeepAlive") {
		t.Fatal("不应写入 KeepAlive，否则用户主动退出后会被系统重新拉起")
	}
	if output, err := exec.Command("plutil", "-lint", path).CombinedOutput(); err != nil {
		t.Fatalf("plutil 校验失败：%v\n%s", err, output)
	}

	enabled, err := IsEnabled()
	if err != nil || !enabled {
		t.Fatalf("写入后 IsEnabled 应为 true：enabled=%v err=%v", enabled, err)
	}
	recorded, err := platformRecordedExecutable()
	if err != nil {
		t.Fatal(err)
	}
	current, err := Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !sameExecutable(recorded, current) {
		t.Fatalf("记录的路径不是当前程序：%q != %q", recorded, current)
	}

	enabled, updated, err := SyncPath()
	if err != nil || !enabled || updated {
		t.Fatalf("路径未变化时不应更新：enabled=%v updated=%v err=%v", enabled, updated, err)
	}

	if err := SetEnabled(false); err != nil {
		t.Fatalf("删除启动项失败：%v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("删除后 plist 仍存在：%v", err)
	}
	if enabled, err := IsEnabled(); err != nil || enabled {
		t.Fatalf("删除后应为未开启：enabled=%v err=%v", enabled, err)
	}
}

func TestLaunchAgentSyncUpdatesMovedPath(t *testing.T) {
	path := useTempLaunchAgent(t)
	moved := filepath.Join(t.TempDir(), "Applications", "InnerShare.app", "Contents", "MacOS", "innershare")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(moved, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := platformEnable(moved); err != nil {
		t.Fatal(err)
	}

	enabled, updated, err := SyncPath()
	if err != nil || !enabled || !updated {
		t.Fatalf("程序移动后应自动更新：enabled=%v updated=%v err=%v", enabled, updated, err)
	}
	recorded, err := platformRecordedExecutable()
	if err != nil {
		t.Fatal(err)
	}
	current, err := Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !sameExecutable(recorded, current) {
		t.Fatalf("更新后仍不是当前路径：%q != %q", recorded, current)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("plist 应存在：%v", err)
	}
}

func TestLaunchAgentEscapesXML(t *testing.T) {
	useTempLaunchAgent(t)
	odd := "/tmp/InnerShare & <test>"
	if err := platformEnable(odd); err != nil {
		t.Fatal(err)
	}
	recorded, err := platformRecordedExecutable()
	if err != nil {
		t.Fatal(err)
	}
	if recorded != odd {
		t.Fatalf("XML 转义后路径不一致：%q != %q", recorded, odd)
	}
}
