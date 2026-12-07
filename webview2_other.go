//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// ensureWebView2 只在 Windows 上需要检查 WebView2 Runtime。
func ensureWebView2(*application.App) bool { return true }
