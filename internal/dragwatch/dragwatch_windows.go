//go:build windows

package dragwatch

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"com.innershare.app/internal/supervise"

	"golang.org/x/sys/windows"
)

const (
	whMouseLL         = 14
	wmMouseMove       = 0x0200
	wmLButtonDown     = 0x0201
	wmLButtonUp       = 0x0202
	wmRButtonDown     = 0x0204
	wmRButtonUp       = 0x0205
	wmQuit            = 0x0012
	wmUser            = 0x0400
	pmNoRemove        = 0x0000
	smCXDrag          = 68
	smCYDrag          = 69
	smSwapButton      = 23
	defaultDragPixels = 4
)

type mouseEventKind int

const (
	mousePressed mouseEventKind = iota + 1
	mouseDragging
	mouseReleased
)

// mouseEvent 由钩子回调放入 mouseEvents，窗口判断等耗时工作都在 Run 的 goroutine 里做。
type mouseEvent struct {
	kind mouseEventKind
	x, y int32
}

// msllHookStruct 对应 Windows 的 MSLLHOOKSTRUCT。
type msllHookStruct struct {
	pt        point
	mouseData uint32
	flags     uint32
	time      uint32
	extraInfo uintptr
}

type point struct {
	x, y int32
}

// message 对应 Windows 的 MSG。
type message struct {
	hwnd   uintptr
	msg    uint32
	wParam uintptr
	lParam uintptr
	time   uint32
	pt     point
}

type hookReady struct {
	threadID uint32
	err      error
}

// hookState 只在钩子线程里读写。sessionMu 保证同一时间只有一套钩子。
var hookState struct {
	pressMsg   uint32
	releaseMsg uint32
	dragW      int32
	dragH      int32
	pressed    bool
	originX    int32
	originY    int32
	dragging   bool
}

var (
	sessionMu    sync.Mutex
	mouseEvents  = make(chan mouseEvent, 64)
	hookProcOnce sync.Once
	hookProcAddr uintptr
	// hookMessage 供钩子线程的 PeekMessage/GetMessage 使用，放在包级变量里避免栈移动。
	hookMessage message

	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procSetWindowsHookEx    = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procGetMessage          = user32.NewProc("GetMessageW")
	procPeekMessage         = user32.NewProc("PeekMessageW")
	procPostThreadMessage   = user32.NewProc("PostThreadMessageW")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadID  = kernel32.NewProc("GetCurrentThreadId")
)

// New returns the Windows watcher backed by a low-level mouse hook.
func New() Watcher { return windowsWatcher{} }

type windowsWatcher struct{}

// Run 安装鼠标钩子，直到 ctx 被取消。左键在资源管理器客户区按下并移动超过系统
// 拖动阈值时报告开始，松开时报告结束。
func (windowsWatcher) Run(ctx context.Context, callbacks Callbacks) error {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	drainMouseEvents()

	ready := make(chan hookReady, 1)
	stopped := make(chan struct{})
	supervise.Go(nil, "外部文件拖动检测钩子", func() {
		defer close(stopped)
		runMouseHook(ready)
	})

	var hook hookReady
	select {
	case hook = <-ready:
	case <-stopped:
		return errors.New("鼠标钩子线程意外退出")
	}
	if hook.err != nil {
		return hook.err
	}
	// 包括 panic 在内的任何退出路径都要先卸载钩子，否则 supervise 重启后会叠加多个钩子。
	defer func() {
		select {
		case <-stopped:
		default:
			procPostThreadMessage.Call(uintptr(hook.threadID), wmQuit, 0, 0)
		}
		<-stopped
	}()

	armed := false
	dragging := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-stopped:
			return errors.New("鼠标钩子线程意外退出")
		case event := <-mouseEvents:
			switch event.kind {
			case mousePressed:
				armed = isExplorerClientPoint(event.x, event.y)
				dragging = false
			case mouseDragging:
				if armed && !dragging {
					dragging = true
					if callbacks.DragStarted != nil {
						callbacks.DragStarted()
					}
				}
			case mouseReleased:
				if dragging && callbacks.DragEnded != nil {
					callbacks.DragEnded()
				}
				armed = false
				dragging = false
			}
		}
	}
}

func drainMouseEvents() {
	for {
		select {
		case <-mouseEvents:
		default:
			return
		}
	}
}

// runMouseHook 在专用线程上安装钩子并运行消息循环。LockOSThread 之后不解锁，
// goroutine 结束时线程随之销毁，钩子在返回前已经卸载。
func runMouseHook(ready chan<- hookReady) {
	runtime.LockOSThread()

	// 先创建消息队列，之后 PostThreadMessage 才能送达 WM_QUIT。
	procPeekMessage.Call(uintptr(unsafe.Pointer(&hookMessage)), 0, wmUser, wmUser, pmNoRemove)

	configureHookState()
	module, _, _ := procGetModuleHandle.Call(0)
	handle, _, callErr := procSetWindowsHookEx.Call(whMouseLL, mouseHookCallback(), module, 0)
	if handle == 0 {
		ready <- hookReady{err: fmt.Errorf("安装鼠标钩子失败：%v", callErr)}
		return
	}
	defer procUnhookWindowsHookEx.Call(handle)

	threadID, _, _ := procGetCurrentThreadID.Call()
	ready <- hookReady{threadID: uint32(threadID)}

	for {
		ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&hookMessage)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
	}
}

func configureHookState() {
	hookState.pressMsg, hookState.releaseMsg = wmLButtonDown, wmLButtonUp
	swapped, _, _ := procGetSystemMetrics.Call(smSwapButton)
	if int32(swapped) != 0 {
		hookState.pressMsg, hookState.releaseMsg = wmRButtonDown, wmRButtonUp
	}
	dragW, _, _ := procGetSystemMetrics.Call(smCXDrag)
	dragH, _, _ := procGetSystemMetrics.Call(smCYDrag)
	hookState.dragW = int32(dragW)
	hookState.dragH = int32(dragH)
	if hookState.dragW <= 0 {
		hookState.dragW = defaultDragPixels
	}
	if hookState.dragH <= 0 {
		hookState.dragH = defaultDragPixels
	}
	hookState.pressed = false
	hookState.dragging = false
}

func mouseHookCallback() uintptr {
	hookProcOnce.Do(func() {
		hookProcAddr = syscall.NewCallback(mouseHookProc)
	})
	return hookProcAddr
}

// mouseHookProc 在系统回调里运行，必须很快返回：只做坐标比较和非阻塞投递。
// 无论如何都要调用 CallNextHookEx。
func mouseHookProc(code int32, wParam uintptr, info *msllHookStruct) uintptr {
	if code >= 0 && info != nil {
		handleHookMouse(uint32(wParam), info.pt.x, info.pt.y)
	}
	next, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, uintptr(unsafe.Pointer(info)))
	return next
}

func handleHookMouse(msg uint32, x, y int32) {
	switch msg {
	case hookState.pressMsg:
		hookState.pressed = true
		hookState.dragging = false
		hookState.originX, hookState.originY = x, y
		sendMouseEvent(mouseEvent{kind: mousePressed, x: x, y: y})
	case hookState.releaseMsg:
		if hookState.pressed {
			hookState.pressed = false
			hookState.dragging = false
			sendMouseEvent(mouseEvent{kind: mouseReleased})
		}
	case wmMouseMove:
		if hookState.pressed && !hookState.dragging &&
			(absInt32(x-hookState.originX) > hookState.dragW/2 || absInt32(y-hookState.originY) > hookState.dragH/2) {
			hookState.dragging = true
			sendMouseEvent(mouseEvent{kind: mouseDragging})
		}
	}
}

func sendMouseEvent(event mouseEvent) {
	select {
	case mouseEvents <- event:
	default:
	}
}

func absInt32(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}
