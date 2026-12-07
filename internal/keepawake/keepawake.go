// Package keepawake 在共享开启时阻止系统自动睡眠。
//
// macOS 使用 caffeinate -i -w <本进程 PID> 子进程；Windows 在专用的、
// 锁定到系统线程的 goroutine 中调用 SetThreadExecutionState。共享关闭、
// 设置关闭或程序退出时必须恢复系统默认行为。
package keepawake

import (
	"sync"

	"com.innershare.app/internal/logx"
)

// platform 是各系统上的具体实现。
type platform interface {
	// Start 开始阻止系统睡眠。
	Start() error
	// Stop 恢复正常睡眠行为。
	Stop() error
	// Close 释放实现占用的资源。
	Close() error
}

// Controller 管理阻止睡眠状态，可安全地在多个 goroutine 中调用。
type Controller struct {
	mu       sync.Mutex
	logger   *logx.Logger
	platform platform
	enabled  bool
	closed   bool
}

// New 创建控制器。此时不会产生任何系统副作用，直到 SetEnabled(true)。
func New(logger *logx.Logger) *Controller {
	return &Controller{logger: logger, platform: newPlatform(logger)}
}

// newWithPlatform 供测试注入假实现。
func newWithPlatform(logger *logx.Logger, impl platform) *Controller {
	return &Controller{logger: logger, platform: impl}
}

// SetEnabled 打开或关闭“阻止睡眠”。重复设置相同状态不会重复创建资源。
func (c *Controller) SetEnabled(enabled bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	if c.enabled == enabled {
		return nil
	}
	if enabled {
		if err := c.platform.Start(); err != nil {
			return err
		}
		c.enabled = true
		c.logInfo("已阻止系统自动睡眠")
		return nil
	}
	if err := c.platform.Stop(); err != nil {
		return err
	}
	c.enabled = false
	c.logInfo("已恢复系统自动睡眠")
	return nil
}

// Enabled 报告当前是否正在阻止睡眠。
func (c *Controller) Enabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

// Close 停止阻止睡眠并释放平台资源。可以重复调用。
func (c *Controller) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	var stopErr error
	if c.enabled {
		stopErr = c.platform.Stop()
		c.enabled = false
	}
	if err := c.platform.Close(); stopErr == nil {
		stopErr = err
	}
	return stopErr
}

func (c *Controller) logInfo(format string, args ...any) {
	if c.logger != nil {
		c.logger.Infof(format, args...)
	}
}

func (c *Controller) logWarn(format string, args ...any) {
	if c.logger != nil {
		c.logger.Warnf(format, args...)
	}
}
