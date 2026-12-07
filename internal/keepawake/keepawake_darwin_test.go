//go:build darwin

package keepawake

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestCaffeinateBlocksSleep 需要真实系统断言，默认跳过。
// 运行方式：INNERSHARE_PMSET_TEST=1 go test ./internal/keepawake -run TestCaffeinateBlocksSleep -v
func TestCaffeinateBlocksSleep(t *testing.T) {
	if os.Getenv("INNERSHARE_PMSET_TEST") != "1" {
		t.Skip("设置 INNERSHARE_PMSET_TEST=1 后运行系统睡眠断言检查")
	}
	impl := newPlatform(nil).(*darwinPlatform)
	if err := impl.Start(); err != nil {
		t.Fatalf("启动 caffeinate 失败：%v", err)
	}
	t.Cleanup(func() { _ = impl.Stop() })

	impl.mu.Lock()
	cmd := impl.cmd
	impl.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		t.Fatal("caffeinate 进程未启动")
	}
	pid := cmd.Process.Pid

	time.Sleep(300 * time.Millisecond)
	before := pmsetAssertions(t)
	if !strings.Contains(before, fmt.Sprintf("%d(caffeinate)", pid)) &&
		!strings.Contains(before, "caffeinate") {
		t.Fatalf("pmset 中看不到 caffeinate 断言：\n%s", before)
	}

	if err := impl.Stop(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	after := pmsetAssertions(t)
	if strings.Contains(after, fmt.Sprintf("%d(caffeinate)", pid)) {
		t.Fatalf("停止后 pmset 仍显示 caffeinate 断言：\n%s", after)
	}
}

func pmsetAssertions(t *testing.T) string {
	t.Helper()
	output, err := exec.Command("pmset", "-g", "assertions").CombinedOutput()
	if err != nil {
		t.Skipf("无法读取 pmset 断言：%v", err)
	}
	return string(output)
}
