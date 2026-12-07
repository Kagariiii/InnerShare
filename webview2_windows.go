//go:build windows

package main

import (
	"strings"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

// ensureWebView2 在创建任何窗口之前检查 WebView2 Runtime。
//
// Wails 在缺少 WebView2 时会直接退出；使用 -H windowsgui 打包后
// 双击运行看不到任何提示。这里先弹出一个原生消息框说明原因。
func ensureWebView2(app *application.App) bool {
	info := app.Env.Info()
	version, _ := info.PlatformInfo["WebView2"].(string)
	if strings.TrimSpace(version) != "" {
		return true
	}

	message := "InnerShare 无法启动：未检测到 Microsoft Edge WebView2 Runtime。\r\n\r\n" +
		"请先安装 WebView2 Runtime，然后重新打开 InnerShare。\r\n\r\n" +
		"推荐方法：打开“命令提示符”或 PowerShell，运行：\r\n" +
		"winget install Microsoft.EdgeWebView2Runtime\r\n\r\n" +
		"也可以访问：\r\n" +
		"https://developer.microsoft.com/microsoft-edge/webview2/"
	title := "InnerShare 需要 WebView2"

	textPtr, textErr := windows.UTF16PtrFromString(message)
	titlePtr, titleErr := windows.UTF16PtrFromString(title)
	if textErr != nil || titleErr != nil {
		return false
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")
	const mbIconError = 0x00000010
	_, _, _ = messageBox.Call(
		0,
		uintptr(unsafe.Pointer(textPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		mbIconError,
	)
	return false
}
