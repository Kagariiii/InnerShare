package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"com.innershare.app/internal/fsguard"
)

func addTestTask(m *Manager, run func(context.Context, *task) error) *task {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sequence++
	id := fmt.Sprintf("test-%d", m.sequence)
	ctx, cancel := context.WithCancel(context.Background())
	item := &task{
		id:         id,
		direction:  DirectionUpload,
		name:       id,
		status:     StatusQueued,
		conflict:   fsguard.ConflictFail,
		ctx:        ctx,
		cancel:     cancel,
		run:        run,
		lastSample: time.Now(),
	}
	m.tasks[id] = item
	m.order = append(m.order, id)
	m.queue = append(m.queue, item)
	m.cond.Broadcast()
	return item
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return condition()
}

func TestUniqueLocalPath(t *testing.T) {
	dir := t.TempDir()
	if got := UniqueLocalPath(dir, "报告.pdf"); got != filepath.Join(dir, "报告.pdf") {
		t.Fatalf("无冲突时应保持原名：%s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "报告.pdf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := UniqueLocalPath(dir, "报告.pdf"); got != filepath.Join(dir, "报告 (1).pdf") {
		t.Fatalf("应生成 报告 (1).pdf：%s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "报告 (1).pdf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := UniqueLocalPath(dir, "报告.pdf"); got != filepath.Join(dir, "报告 (2).pdf") {
		t.Fatalf("应生成 报告 (2).pdf：%s", got)
	}
	// 未完成的下载临时文件也会占用名称，避免两个任务写同一个临时文件。
	if got := UniqueLocalPath(dir, "新文件.bin"); got != filepath.Join(dir, "新文件.bin") {
		t.Fatalf("无冲突时应保持原名：%s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "新文件.bin"+DownloadTempSuffix), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := UniqueLocalPath(dir, "新文件.bin"); got != filepath.Join(dir, "新文件 (1).bin") {
		t.Fatalf("存在临时文件时应生成新名称：%s", got)
	}
}

func TestManagerRunsAtMostThree(t *testing.T) {
	manager := NewManager(nil)
	defer manager.Close()

	var mu sync.Mutex
	current := 0
	maximum := 0
	totalRuns := 0
	started := make(chan struct{}, 16)
	release := make(chan struct{})
	run := func(ctx context.Context, _ *task) error {
		mu.Lock()
		current++
		totalRuns++
		if current > maximum {
			maximum = current
		}
		mu.Unlock()
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		mu.Lock()
		current--
		mu.Unlock()
		return nil
	}
	for index := 0; index < 6; index++ {
		addTestTask(manager, run)
	}

	for index := 0; index < MaxRunning; index++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("只有 %d 个任务开始运行", index)
		}
	}
	select {
	case <-started:
		t.Fatal("第 4 个任务不应同时开始运行")
	case <-time.After(120 * time.Millisecond):
	}

	close(release)
	if !waitFor(t, 3*time.Second, func() bool { return manager.PendingCount() == 0 }) {
		t.Fatalf("任务未全部完成，剩余 %d", manager.PendingCount())
	}
	mu.Lock()
	defer mu.Unlock()
	if maximum != MaxRunning {
		t.Fatalf("最大并发数应为 %d，实际 %d", MaxRunning, maximum)
	}
	if totalRuns != 6 {
		t.Fatalf("应运行 6 个任务，实际 %d", totalRuns)
	}
}

func TestManagerCancelQueuedTask(t *testing.T) {
	manager := NewManager(nil)
	defer manager.Close()

	started := make(chan struct{}, 8)
	release := make(chan struct{})
	blocking := func(ctx context.Context, _ *task) error {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}
	var queued *task
	for index := 0; index < MaxRunning; index++ {
		addTestTask(manager, blocking)
	}
	for index := 0; index < MaxRunning; index++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("正在运行的任务未启动")
		}
	}
	queued = addTestTask(manager, blocking)
	if !manager.Cancel(queued.id) {
		t.Fatal("应能取消排队中的任务")
	}
	if manager.PendingCount() != MaxRunning {
		t.Fatalf("排队任务取消后不应计入未完成数量：%d", manager.PendingCount())
	}
	queued.mu.Lock()
	status := queued.status
	queued.mu.Unlock()
	if status != StatusCanceled {
		t.Fatalf("排队任务状态应为已取消，实际：%s", status)
	}
	close(release)
	if !waitFor(t, 3*time.Second, func() bool { return manager.PendingCount() == 0 }) {
		t.Fatal("运行中的任务未结束")
	}
	select {
	case <-started:
		t.Fatal("已取消的排队任务不应开始运行")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestManagerRetryFailedTask(t *testing.T) {
	manager := NewManager(nil)
	defer manager.Close()

	var attempts atomic.Int32
	run := func(context.Context, *task) error {
		if attempts.Add(1) == 1 {
			return errors.New("第一次失败")
		}
		return nil
	}
	item := addTestTask(manager, run)
	if !waitFor(t, 2*time.Second, func() bool {
		item.mu.Lock()
		defer item.mu.Unlock()
		return item.status == StatusFailed
	}) {
		t.Fatal("任务应失败")
	}
	item.mu.Lock()
	message := item.errText
	item.mu.Unlock()
	if message != "第一次失败" {
		t.Fatalf("失败原因不正确：%s", message)
	}

	if !manager.Retry(item.id) {
		t.Fatal("失败任务应可重试")
	}
	if !waitFor(t, 2*time.Second, func() bool {
		item.mu.Lock()
		defer item.mu.Unlock()
		return item.status == StatusCompleted
	}) {
		item.mu.Lock()
		status := item.status
		errText := item.errText
		item.mu.Unlock()
		t.Fatalf("重试后应完成，实际 %s（%s）", status, errText)
	}
	if attempts.Load() != 2 {
		t.Fatalf("应运行两次，实际 %d 次", attempts.Load())
	}
}
