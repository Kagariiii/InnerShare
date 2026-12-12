//go:build windows

package dragwatch

import (
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	gaRoot           = 2
	wmNCHitTest      = 0x0084
	htClient         = 1
	smtoAbortIfHung  = 0x0002
	hitTestTimeoutMS = 100
)

var (
	procWindowFromPoint    = user32.NewProc("WindowFromPoint")
	procGetAncestor        = user32.NewProc("GetAncestor")
	procSendMessageTimeout = user32.NewProc("SendMessageTimeoutW")
)

// 下面的缓冲区放在包级变量里，保证地址不会因为栈增长而失效。
// 只在 Run 所在的 goroutine 中使用。
var (
	classNameBuf  [256]uint16
	imagePathBuf  [windows.MAX_PATH]uint16
	hitTestResult uintptr
)

// explorerClasses 是资源管理器窗口（CabinetWClass）和桌面（Progman、WorkerW）的窗口类名，小写比较。
var explorerClasses = map[string]bool{
	"cabinetwclass": true,
	"progman":       true,
	"workerw":       true,
}

// isExplorerClientPoint 判断屏幕坐标是否落在资源管理器顶层窗口的客户区内。
// 标题栏、边框等非客户区返回 false，所以拖动窗口本身不会触发。
func isExplorerClientPoint(x, y int32) bool {
	// POINT 按值传参，64 位下 x 在低 32 位，y 在高 32 位。
	pointArg := uintptr(uint32(x)) | uintptr(uint32(y))<<32
	hwnd, _, _ := procWindowFromPoint.Call(pointArg)
	if hwnd == 0 {
		return false
	}
	root, _, _ := procGetAncestor.Call(hwnd, gaRoot)
	if root == 0 {
		return false
	}
	if !explorerClasses[strings.ToLower(windowClassName(windows.HWND(root)))] {
		return false
	}
	if !isExplorerProcess(windows.HWND(root)) {
		return false
	}
	return isClientHit(root, x, y)
}

func windowClassName(hwnd windows.HWND) string {
	n, err := windows.GetClassName(hwnd, &classNameBuf[0], int32(len(classNameBuf)))
	if err != nil || n == 0 {
		return ""
	}
	return windows.UTF16ToString(classNameBuf[:n])
}

func isExplorerProcess(hwnd windows.HWND) bool {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)

	size := uint32(len(imagePathBuf))
	if err := windows.QueryFullProcessImageName(process, 0, &imagePathBuf[0], &size); err != nil {
		return false
	}
	return strings.EqualFold(filepath.Base(windows.UTF16ToString(imagePathBuf[:size])), "explorer.exe")
}

// isClientHit 用带超时的 WM_NCHITTEST 询问窗口该点是否属于客户区。
// 目标窗口卡死时最多等待 hitTestTimeoutMS，之后视为不在客户区。
func isClientHit(hwnd uintptr, x, y int32) bool {
	lParam := uintptr(uint16(x)) | uintptr(uint16(y))<<16
	hitTestResult = 0
	ok, _, _ := procSendMessageTimeout.Call(hwnd, wmNCHitTest, 0, lParam,
		smtoAbortIfHung, hitTestTimeoutMS, uintptr(unsafe.Pointer(&hitTestResult)))
	return ok != 0 && hitTestResult == htClient
}
