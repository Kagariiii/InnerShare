package peer_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"
)

// TestStressFileCycle 连续执行 list/upload/download/delete，观察 goroutine 和
// 内存是否持续增长。默认跳过，避免普通测试耗时 10 分钟。
//
// 运行完整 10 分钟：
//
//	INNERSHARE_STRESS_TEST=1 go test ./internal/peer -run TestStressFileCycle -v -timeout 20m
//
// 可用 INNERSHARE_STRESS_DURATION=1m 指定较短时长做冒烟检查。
func TestStressFileCycle(t *testing.T) {
	if os.Getenv("INNERSHARE_STRESS_TEST") != "1" {
		t.Skip("设置 INNERSHARE_STRESS_TEST=1 后运行压力测试")
	}
	duration := 10 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("INNERSHARE_STRESS_DURATION")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			t.Fatalf("INNERSHARE_STRESS_DURATION 无效：%q", raw)
		}
		duration = parsed
	}

	env := newTestEnvironment(t)
	payload := bytes.Repeat([]byte("InnerShare 压力测试数据 0123456789\n"), 8*1024) // 约 256 KB

	runtime.GC()
	var baselineMem runtime.MemStats
	runtime.ReadMemStats(&baselineMem)
	baselineGoroutines := runtime.NumGoroutine()
	t.Logf("初始状态：goroutines=%d heap=%.1f MB", baselineGoroutines, float64(baselineMem.HeapAlloc)/(1<<20))

	deadline := time.Now().Add(duration)
	sampleTicker := time.NewTicker(30 * time.Second)
	defer sampleTicker.Stop()
	iterations := 0
	maxGoroutines := baselineGoroutines
	var maxHeap uint64
	nextSample := time.Now().Add(30 * time.Second)

	for time.Now().Before(deadline) {
		iterations++
		name := fmt.Sprintf("/压力测试-%06d.bin", iterations)
		if err := stressCycle(env.port, env.certificate.Fingerprint(), name, payload); err != nil {
			t.Fatalf("第 %d 轮失败：%v", iterations, err)
		}

		if time.Now().After(nextSample) {
			select {
			case <-sampleTicker.C:
			default:
			}
			runtime.GC()
			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)
			goroutines := runtime.NumGoroutine()
			if goroutines > maxGoroutines {
				maxGoroutines = goroutines
			}
			if stats.HeapAlloc > maxHeap {
				maxHeap = stats.HeapAlloc
			}
			t.Logf("第 %d 轮：goroutines=%d heap=%.1f MB", iterations, goroutines, float64(stats.HeapAlloc)/(1<<20))
			nextSample = time.Now().Add(30 * time.Second)
		}
	}

	// 停止服务与所有连接，等待后台 goroutine 退出。
	env.server.Stop()
	settled := false
	var finalGoroutines int
	for i := 0; i < 60; i++ {
		runtime.GC()
		finalGoroutines = runtime.NumGoroutine()
		if finalGoroutines <= baselineGoroutines+8 {
			settled = true
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	var finalMem runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&finalMem)

	t.Logf("压力测试结束：%d 轮，耗时 %s", iterations, duration)
	t.Logf("goroutines：初始 %d，峰值 %d，停止服务后 %d", baselineGoroutines, maxGoroutines, finalGoroutines)
	t.Logf("堆内存：初始 %.1f MB，峰值 %.1f MB，结束后 %.1f MB",
		float64(baselineMem.HeapAlloc)/(1<<20),
		float64(maxHeap)/(1<<20),
		float64(finalMem.HeapAlloc)/(1<<20))

	if !settled {
		t.Fatalf("停止服务后 goroutine 未回落：初始 %d，最终 %d", baselineGoroutines, finalGoroutines)
	}
	if maxGoroutines > baselineGoroutines+32 {
		t.Fatalf("运行期间 goroutine 增长过多：初始 %d，峰值 %d", baselineGoroutines, maxGoroutines)
	}
	if finalMem.HeapAlloc > baselineMem.HeapAlloc+64<<20 {
		t.Fatalf("堆内存增长过多：初始 %d，结束 %d", baselineMem.HeapAlloc, finalMem.HeapAlloc)
	}
}

func stressCycle(port int, fingerprint, remotePath string, payload []byte) error {
	client := peer.NewClient("127.0.0.1", port, "innershare", "password123", fingerprint)
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := client.List(ctx, "/"); err != nil {
		return fmt.Errorf("list：%w", err)
	}
	if _, err := client.Upload(ctx, remotePath, bytes.NewReader(payload), int64(len(payload)), fsguard.ConflictOverwrite); err != nil {
		return fmt.Errorf("upload：%w", err)
	}
	stream, err := client.Download(ctx, remotePath, 0)
	if err != nil {
		return fmt.Errorf("download：%w", err)
	}
	written, copyErr := io.Copy(io.Discard, stream.Body)
	closeErr := stream.Close()
	if copyErr != nil {
		return fmt.Errorf("download 读取：%w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("download 关闭：%w", closeErr)
	}
	if written != int64(len(payload)) {
		return fmt.Errorf("下载大小不一致：%d != %d", written, len(payload))
	}
	if err := client.Delete(ctx, []string{remotePath}); err != nil {
		return fmt.Errorf("delete：%w", err)
	}
	return nil
}
