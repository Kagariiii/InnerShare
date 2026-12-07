package netwatch

import (
	"sync"
	"testing"
	"time"
)

type addressSource struct {
	mu        sync.Mutex
	addresses []string
	calls     int
}

func (s *addressSource) set(addresses []string) {
	s.mu.Lock()
	s.addresses = addresses
	s.mu.Unlock()
}

func (s *addressSource) get() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return append([]string(nil), s.addresses...), nil
}

func (s *addressSource) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}

func TestWatcherDetectsAddressChange(t *testing.T) {
	source := &addressSource{addresses: []string{"192.168.1.5"}}
	changes := make(chan []string, 4)
	watcher := New(10*time.Millisecond, source.get, func(addresses []string) {
		changes <- addresses
	}, nil)
	watcher.Start()
	defer watcher.Stop()

	waitFor(t, time.Second, func() bool { return source.count() >= 1 })
	select {
	case got := <-changes:
		t.Fatalf("首次读取不应触发回调：%v", got)
	case <-time.After(50 * time.Millisecond):
	}

	source.set([]string{"172.16.0.9", "192.168.1.5"})
	select {
	case got := <-changes:
		if len(got) != 2 || got[0] != "172.16.0.9" || got[1] != "192.168.1.5" {
			t.Fatalf("回调地址不正确：%v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("地址变化后未触发回调")
	}

	// 相同地址不应重复触发。
	source.set([]string{"192.168.1.5", "172.16.0.9"})
	select {
	case got := <-changes:
		t.Fatalf("地址顺序归一后不应重复回调：%v", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestWatcherDetectsFirstAddressAfterOfflineStart(t *testing.T) {
	source := &addressSource{addresses: nil}
	changes := make(chan []string, 1)
	watcher := New(10*time.Millisecond, source.get, func(addresses []string) {
		changes <- addresses
	}, nil)
	watcher.Start()
	defer watcher.Stop()

	waitFor(t, time.Second, func() bool { return source.count() >= 1 })
	source.set([]string{"192.168.1.8"})
	select {
	case got := <-changes:
		if len(got) != 1 || got[0] != "192.168.1.8" {
			t.Fatalf("回调地址不正确：%v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("从无地址变为有地址时应触发回调")
	}
}

func TestWatcherStopIdempotent(t *testing.T) {
	source := &addressSource{addresses: []string{"192.168.1.5"}}
	watcher := New(10*time.Millisecond, source.get, nil, nil)
	watcher.Start()
	waitFor(t, time.Second, func() bool { return source.count() >= 1 })
	watcher.Stop()
	watcher.Stop()
}

func TestNormalize(t *testing.T) {
	got := normalize([]string{" 192.168.1.5 ", "10.0.0.1", "192.168.1.5", ""})
	if len(got) != 2 || got[0] != "10.0.0.1" || got[1] != "192.168.1.5" {
		t.Fatalf("归一化结果不正确：%v", got)
	}
}
