// Package autostart 管理登录时自动启动 InnerShare。
//
// macOS 使用 ~/Library/LaunchAgents/com.innershare.app.plist，
// Windows 使用 HKCU\Software\Microsoft\Windows\CurrentVersion\Run。
// 启动项统一带 --hidden 参数，登录后只出现在状态栏/托盘，不弹出窗口。
//
// 设置页的开关应以 IsEnabled 为准，而不是配置文件里的 autoStart：
// 用户可能在系统设置中删除启动项，或把程序移动到其他位置。
package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Label 是 macOS LaunchAgent 的标签和 Windows 注册表值的名称。
const Label = "com.innershare.app"

// HiddenArgument 是开机自启时附加的参数。
const HiddenArgument = "--hidden"

// Executable 返回当前进程对应的可执行文件绝对路径。
// 解析符号链接，避免启动项指向已失效的链接。
func Executable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, resolveErr := filepath.EvalSymlinks(abs); resolveErr == nil {
		abs = resolved
	}
	return filepath.Clean(abs), nil
}

// IsEnabled 检查系统中是否真实存在 InnerShare 的启动项。
func IsEnabled() (bool, error) {
	return platformIsEnabled()
}

// SetEnabled 写入或删除系统启动项。开启时使用当前可执行文件路径。
func SetEnabled(enabled bool) error {
	if !enabled {
		return platformDisable()
	}
	executable, err := Executable()
	if err != nil {
		return err
	}
	return platformEnable(executable)
}

// SyncPath 在启动项已开启但记录的路径与当前程序路径不同时自动更新。
// 返回启动项是否存在、是否更新以及错误。
func SyncPath() (enabled bool, updated bool, err error) {
	enabled, err = platformIsEnabled()
	if err != nil || !enabled {
		return enabled, false, err
	}
	recorded, recordedErr := platformRecordedExecutable()
	if recordedErr == nil && sameExecutable(recorded, mustExecutable()) {
		return true, false, nil
	}
	executable, err := Executable()
	if err != nil {
		return true, false, err
	}
	if err := platformEnable(executable); err != nil {
		return true, false, err
	}
	return true, true, nil
}

func mustExecutable() string {
	path, err := Executable()
	if err != nil {
		return ""
	}
	return path
}

// sameExecutable 比较两个可执行文件路径。Windows 路径不区分大小写。
func sameExecutable(left, right string) bool {
	left = filepath.Clean(strings.TrimSpace(left))
	right = filepath.Clean(strings.TrimSpace(right))
	if left == "" || right == "" || left == "." || right == "." {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

// escapeXML 转义写入 plist 的文本。
func escapeXML(value string) string {
	var builder strings.Builder
	for _, char := range value {
		switch char {
		case '&':
			builder.WriteString("&amp;")
		case '<':
			builder.WriteString("&lt;")
		case '>':
			builder.WriteString("&gt;")
		case '"':
			builder.WriteString("&quot;")
		case '\'':
			builder.WriteString("&apos;")
		default:
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

var errUnsupported = errors.New("当前系统不支持开机自启动")
