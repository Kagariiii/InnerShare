//go:build darwin

package dragwatch

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa

void dragwatchInstall(void);
void dragwatchRemove(void);
*/
import "C"

import (
	"context"
	"sync"
)

const (
	nativeEventStarted = 1
	nativeEventEnded   = 2
)

var (
	// sessionMu 保证同一时间只有一套监听安装在系统上。
	sessionMu    sync.Mutex
	nativeEvents = make(chan int, 16)
)

// New returns the macOS watcher backed by NSEvent monitors and the drag pasteboard.
func New() Watcher { return darwinWatcher{} }

type darwinWatcher struct{}

// Run installs the global and local mouse monitors until ctx is cancelled.
// The monitor callbacks run on the main thread and only push a small event
// number into nativeEvents; the callbacks below run on this goroutine.
func (darwinWatcher) Run(ctx context.Context, callbacks Callbacks) error {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	drainNativeEvents()

	C.dragwatchInstall()
	defer C.dragwatchRemove()

	for {
		select {
		case <-ctx.Done():
			return nil
		case kind := <-nativeEvents:
			switch kind {
			case nativeEventStarted:
				if callbacks.DragStarted != nil {
					callbacks.DragStarted()
				}
			case nativeEventEnded:
				if callbacks.DragEnded != nil {
					callbacks.DragEnded()
				}
			}
		}
	}
}

func drainNativeEvents() {
	for {
		select {
		case <-nativeEvents:
		default:
			return
		}
	}
}

// goDragWatchEvent is called from the main thread. It must not block.
//
//export goDragWatchEvent
func goDragWatchEvent(kind C.int) {
	select {
	case nativeEvents <- int(kind):
	default:
	}
}
