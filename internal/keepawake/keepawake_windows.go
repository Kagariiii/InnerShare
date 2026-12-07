//go:build windows

package keepawake

import (
	"errors"
	"runtime"
	"sync"
	"syscall"

	"com.innershare.app/internal/logx"
)

const (
	esSystemRequired = 0x00000001
	esContinuous     = 0x80000000
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	setThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")
)

type executionRequest struct {
	enabled bool
	reply   chan error
}

// windowsPlatform 在一个专用且锁定到系统线程的 goroutine 中调用
// SetThreadExecutionState。该 API 只作用于调用它的线程，普通 goroutine
// 可能在调用之间切换到其他系统线程，因此必须 LockOSThread。
type windowsPlatform struct {
	logger *logx.Logger

	mu       sync.Mutex
	closed   bool
	requests chan executionRequest
	done     chan struct{}
}

func newPlatform(logger *logx.Logger) platform {
	p := &windowsPlatform{
		logger:   logger,
		requests: make(chan executionRequest),
		done:     make(chan struct{}),
	}
	go p.loop()
	return p
}

func (p *windowsPlatform) loop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(p.done)
	for request := range p.requests {
		flags := uintptr(esContinuous)
		if request.enabled {
			flags |= esSystemRequired
		}
		result, _, callErr := setThreadExecutionState.Call(flags)
		var err error
		if result == 0 {
			if callErr != nil && !errors.Is(callErr, syscall.Errno(0)) {
				err = callErr
			} else {
				err = errors.New("SetThreadExecutionState 调用失败")
			}
		}
		request.reply <- err
	}
	// 退出前恢复系统默认行为。
	_, _, _ = setThreadExecutionState.Call(uintptr(esContinuous))
}

func (p *windowsPlatform) set(enabled bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("阻止睡眠服务已关闭")
	}

	request := executionRequest{enabled: enabled, reply: make(chan error, 1)}
	select {
	case p.requests <- request:
	case <-p.done:
		return errors.New("阻止睡眠服务已关闭")
	}
	select {
	case err := <-request.reply:
		return err
	case <-p.done:
		return errors.New("阻止睡眠服务已关闭")
	}
}

func (p *windowsPlatform) Start() error { return p.set(true) }

func (p *windowsPlatform) Stop() error { return p.set(false) }

func (p *windowsPlatform) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	close(p.requests)
	p.mu.Unlock()
	<-p.done
	return nil
}
