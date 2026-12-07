package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"com.innershare.app/internal/logx"
)

// TestStartRefreshStop 使用真实 mDNS 套接字验证开始搜索、网络变化后刷新、
// 停止时不会 panic 或卡住。需要本机允许“本地网络”访问，默认跳过。
func TestStartRefreshStop(t *testing.T) {
	if os.Getenv("INNERSHARE_MDNS_TEST") != "1" {
		t.Skip("设置 INNERSHARE_MDNS_TEST=1 后运行 mDNS 生命周期检查")
	}
	dir := t.TempDir()
	logger, err := logx.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	manager := New(Options{
		DeviceID:   "11111111-2222-3333-4444-555555555555",
		DeviceName: "生命周期测试",
		OSName:     "mac",
		Version:    "0.1.0",
		Logger:     logger,
	})
	manager.Start()
	time.Sleep(700 * time.Millisecond)
	manager.Refresh()
	time.Sleep(700 * time.Millisecond)
	manager.Stop()

	data, err := os.ReadFile(filepath.Join(dir, "innershare.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "panic") {
		t.Fatalf("mDNS 生命周期中出现 panic：\n%s", data)
	}
}
