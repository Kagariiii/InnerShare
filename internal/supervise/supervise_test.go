package supervise

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestLoopRestartsAfterPanic(t *testing.T) {
	done := make(chan struct{})
	finished := make(chan struct{})
	var calls int32
	Loop(nil, "测试服务", 10*time.Millisecond, done, func() {
		if atomic.AddInt32(&calls, 1) == 1 {
			panic("第一次运行失败")
		}
		close(finished)
		<-done
	})
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("panic 后服务没有自动重启")
	}
	close(done)
	if atomic.LoadInt32(&calls) < 2 {
		t.Fatalf("fn 应至少运行两次：%d", calls)
	}
}

func TestRunConvertsPanicToError(t *testing.T) {
	err := Run(nil, "测试服务", func() { panic("boom") })
	if err == nil {
		t.Fatal("panic 应转换为错误")
	}
}
