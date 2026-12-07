//go:build windows

package autostart

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`

func platformIsEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false, fmt.Errorf("无法读取开机自启设置：%w", err)
	}
	defer key.Close()
	value, _, err := key.GetStringValue("InnerShare")
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("无法读取开机自启设置：%w", err)
	}
	return strings.TrimSpace(value) != "", nil
}

func platformEnable(executable string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("无法打开开机自启注册表项：%w", err)
	}
	defer key.Close()
	value := `"` + executable + `" ` + HiddenArgument
	if err := key.SetStringValue("InnerShare", value); err != nil {
		return fmt.Errorf("无法保存开机自启设置：%w", err)
	}
	return nil
}

func platformDisable() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("无法打开开机自启注册表项：%w", err)
	}
	defer key.Close()
	if err := key.DeleteValue("InnerShare"); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("无法删除开机自启设置：%w", err)
	}
	return nil
}

func platformRecordedExecutable() (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue("InnerShare")
	if err != nil {
		return "", err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("开机自启设置为空")
	}
	// 注册表值形如 "C:\Program Files\InnerShare\InnerShare.exe" --hidden。
	if value[0] == '"' {
		if end := strings.IndexByte(value[1:], '"'); end >= 0 {
			return value[1 : end+1], nil
		}
	}
	if space := strings.IndexAny(value, " \t"); space >= 0 {
		return value[:space], nil
	}
	return value, nil
}
