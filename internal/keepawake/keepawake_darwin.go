//go:build darwin

package keepawake

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"com.innershare.app/internal/logx"
)

type darwinPlatform struct {
	logger *logx.Logger

	mu      sync.Mutex
	cmd     *exec.Cmd
	done    chan error
	stopped bool
}

func newPlatform(logger *logx.Logger) platform {
	return &darwinPlatform{logger: logger}
}

func (p *darwinPlatform) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd != nil {
		return nil
	}
	cmd := exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	p.cmd = cmd
	p.done = done
	p.stopped = false
	go func() {
		err := cmd.Wait()
		done <- err
		p.mu.Lock()
		wasStopped := p.stopped
		if p.cmd == cmd {
			p.cmd = nil
			p.done = nil
		}
		p.mu.Unlock()
		if !wasStopped && err != nil && p.logger != nil {
			p.logger.Warnf("caffeinate 子进程意外退出：%v", err)
		}
	}()
	return nil
}

func (p *darwinPlatform) Stop() error {
	p.mu.Lock()
	cmd := p.cmd
	done := p.done
	if cmd == nil {
		p.mu.Unlock()
		return nil
	}
	p.cmd = nil
	p.done = nil
	p.stopped = true
	p.mu.Unlock()

	if cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		_ = cmd.Process.Kill()
	}
	if done == nil {
		return nil
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
	return nil
}

func (p *darwinPlatform) Close() error {
	return p.Stop()
}
