package keepawake

import (
	"errors"
	"sync"
	"testing"
)

type fakePlatform struct {
	mu     sync.Mutex
	starts int
	stops  int
	closed bool
	fail   error
}

func (f *fakePlatform) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.starts++
	return nil
}

func (f *fakePlatform) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	return nil
}

func (f *fakePlatform) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func TestControllerIdempotent(t *testing.T) {
	impl := &fakePlatform{}
	controller := newWithPlatform(nil, impl)
	defer controller.Close()

	if err := controller.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := controller.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !controller.Enabled() {
		t.Fatal("应处于已开启状态")
	}
	impl.mu.Lock()
	if impl.starts != 1 {
		t.Fatalf("重复开启不应重复启动：%d", impl.starts)
	}
	impl.mu.Unlock()

	if err := controller.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	impl.mu.Lock()
	if impl.stops != 1 {
		t.Fatalf("关闭应恢复一次：%d", impl.stops)
	}
	impl.mu.Unlock()
	if controller.Enabled() {
		t.Fatal("应处于已关闭状态")
	}
}

func TestControllerStartFailureKeepsDisabled(t *testing.T) {
	impl := &fakePlatform{fail: errors.New("失败")}
	controller := newWithPlatform(nil, impl)
	defer controller.Close()
	if err := controller.SetEnabled(true); err == nil {
		t.Fatal("启动失败应返回错误")
	}
	if controller.Enabled() {
		t.Fatal("启动失败后不应显示为已开启")
	}
}

func TestControllerCloseStops(t *testing.T) {
	impl := &fakePlatform{}
	controller := newWithPlatform(nil, impl)
	if err := controller.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := controller.Close(); err != nil {
		t.Fatal(err)
	}
	impl.mu.Lock()
	defer impl.mu.Unlock()
	if impl.stops != 1 || !impl.closed {
		t.Fatalf("Close 应停止并释放：stops=%d closed=%v", impl.stops, impl.closed)
	}
}
