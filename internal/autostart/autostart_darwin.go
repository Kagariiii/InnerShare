//go:build darwin

package autostart

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func defaultLaunchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法确定用户主目录：%w", err)
	}
	return filepath.Join(home, "Library", "LaunchAgents", Label+".plist"), nil
}

// launchAgentPath 可在测试中替换，避免修改真实用户的登录项。
var launchAgentPath = defaultLaunchAgentPath

func platformIsEnabled() (bool, error) {
	path, err := launchAgentPath()
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	label, _, err := parseLaunchAgent(data)
	if err != nil {
		return false, fmt.Errorf("无法解析开机自启设置：%w", err)
	}
	return label == Label, nil
}

func platformEnable(executable string) error {
	path, err := launchAgentPath()
	if err != nil {
		return err
	}
	if strings.TrimSpace(executable) == "" {
		return errors.New("无法确定程序路径")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("无法创建 LaunchAgents 目录：%w", err)
	}
	content := launchAgentContent(executable)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".innershare-autostart-*.plist")
	if err != nil {
		return fmt.Errorf("无法写入开机自启设置：%w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.WriteString(content); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("无法保存开机自启设置：%w", err)
	}
	return nil
}

func platformDisable() error {
	path, err := launchAgentPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("无法删除开机自启设置：%w", err)
	}
	return nil
}

func platformRecordedExecutable() (string, error) {
	path, err := launchAgentPath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	label, args, err := parseLaunchAgent(data)
	if err != nil {
		return "", err
	}
	if label != Label {
		return "", errors.New("启动项不属于 InnerShare")
	}
	if len(args) == 0 {
		return "", errors.New("启动项没有记录程序路径")
	}
	return args[0], nil
}

// launchAgentContent 生成不含 KeepAlive 的 LaunchAgent plist。
// 不设置 KeepAlive 是刻意的：用户从托盘主动退出后，系统不应重新拉起程序。
func launchAgentContent(executable string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + escapeXML(Label) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + escapeXML(executable) + `</string>
		<string>` + HiddenArgument + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`
}

// parseLaunchAgent 读取 Label 和 ProgramArguments。
func parseLaunchAgent(data []byte) (string, []string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var label string
	var args []string
	lastKey := ""
	inProgramArguments := false
	arrayDepth := 0

	for {
		token, err := decoder.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return "", nil, err
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "key":
				var key string
				if err := decoder.DecodeElement(&key, &value); err != nil {
					return "", nil, err
				}
				lastKey = strings.TrimSpace(key)
			case "array":
				arrayDepth++
				if lastKey == "ProgramArguments" && arrayDepth == 1 {
					inProgramArguments = true
				}
			case "string":
				var text string
				if err := decoder.DecodeElement(&text, &value); err != nil {
					return "", nil, err
				}
				switch {
				case lastKey == "Label" && !inProgramArguments:
					label = text
				case inProgramArguments:
					args = append(args, text)
				}
			}
		case xml.EndElement:
			if value.Name.Local == "array" {
				if inProgramArguments {
					inProgramArguments = false
				}
				if arrayDepth > 0 {
					arrayDepth--
				}
			}
		}
	}
	return label, args, nil
}
