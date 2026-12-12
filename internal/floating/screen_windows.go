//go:build windows

package floating

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func cursorPosition() (int, int, bool) {
	var point struct {
		X int32
		Y int32
	}
	user32 := windows.NewLazySystemDLL("user32.dll")
	proc := user32.NewProc("GetCursorPos")
	result, _, _ := proc.Call(uintptr(unsafe.Pointer(&point)))
	return int(point.X), int(point.Y), result != 0
}

func cursorScreenID() string { return "" }
