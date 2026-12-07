// Package supervise 为后台 goroutine 提供统一的 panic 保护与自动重启。
//
// 长期运行的服务（mDNS 搜索、共享文件夹监控、传输调度等）中的 panic 不应该让
// 整个应用崩溃：这里捕获 panic、写入日志，并在服务应该继续运行时延迟重启。
package supervise

import (
	"fmt"
	"runtime/debug"
	"time"

	"com.innershare.app/internal/logx"
)

// DefaultRestartDelay 是服务异常退出后重新启动前的等待时间。
const DefaultRestartDelay = 2 * time.Second

// Go 在独立的 goroutine 中执行 fn，并捕获其中的 panic。
// 适用于一次性的后台工作；panic 后不会重启。
func Go(logger *logx.Logger, name string, fn func()) {
	go func() {
		defer Recover(logger, name)
		fn()
	}()
}

// Loop 在独立的 goroutine 中反复执行 fn，直到 done 被关闭。
//
// fn 正常返回时 Loop 结束（例如监控发现共享文件夹已经失效）；
// fn 发生 panic 时记录日志和堆栈，等待 delay 后重新启动，避免一次异常
// 让 mDNS 搜索或传输调度永久停止。
func Loop(logger *logx.Logger, name string, delay time.Duration, done <-chan struct{}, fn func()) {
	if delay <= 0 {
		delay = DefaultRestartDelay
	}
	go func() {
		for {
			select {
			case <-done:
				return
			default:
			}

			if panicked := run(logger, name, fn); !panicked {
				return
			}

			LogRestart(logger, name, delay)
			select {
			case <-done:
				return
			case <-time.After(delay):
			}
		}
	}()
}

// run 执行 fn 并报告是否发生了 panic。fn 正常返回时返回 false。
func run(logger *logx.Logger, name string, fn func()) (panicked bool) {
	defer func() {
		if value := recover(); value != nil {
			panicked = true
			logPanicValue(logger, name, value)
		}
	}()
	fn()
	return false
}

// Run 同步执行 fn，并把 panic 转换为错误。用于需要把异常反馈给调用方的工作。
func Run(logger *logx.Logger, name string, fn func()) (err error) {
	defer func() {
		if value := recover(); value != nil {
			logPanicValue(logger, name, value)
			err = fmt.Errorf("后台服务 %s 发生 panic：%v", name, value)
		}
	}()
	fn()
	return nil
}

// Recover 供 defer 使用：捕获 panic 并写入日志（包含堆栈）。
func Recover(logger *logx.Logger, name string) {
	if value := recover(); value != nil {
		logPanicValue(logger, name, value)
	}
}

// LogPanic 记录一次带 panic 值的服务异常。
func LogPanic(logger *logx.Logger, name string, value any) {
	if value != nil {
		logPanicValue(logger, name, value)
	}
}

// LogRestart 记录服务异常退出后即将自动重启。
func LogRestart(logger *logx.Logger, name string, delay time.Duration) {
	if logger != nil {
		logger.Warnf("后台服务 %s 异常退出，%s 后自动重启", name, delay)
	}
}

func logPanicValue(logger *logx.Logger, name string, value any) {
	message := fmt.Sprintf("后台服务 %s 发生 panic：%v\n%s", name, value, debug.Stack())
	if logger != nil {
		logger.Warnf("%s", message)
		return
	}
	fmt.Println(message)
}
