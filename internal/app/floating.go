package app

import (
	"errors"
	"strings"
	"time"

	"com.innershare.app/internal/config"
	"com.innershare.app/internal/floating"
	"com.innershare.app/internal/supervise"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// FloatingDeviceView contains only the public fields rendered on a drop card.
type FloatingDeviceView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

// FloatingUploadRequest is routed to the main window so it can reuse the
// existing upload inspection and conflict dialog flow.
type FloatingUploadRequest struct {
	Peer  PeerDeviceView `json:"peer"`
	Paths []string       `json:"paths"`
}

// SetMainWindow registers the main window for conflict and failure handling.
//
//wails:ignore
func (s *Service) SetMainWindow(window *application.WebviewWindow) {
	s.mainWindow = window
}

// SetFloatingWindow registers the auxiliary window created during startup.
//
//wails:ignore
func (s *Service) SetFloatingWindow(window *application.WebviewWindow) {
	s.floatingWindow = window
}

// SetFloatingWatch registers the callback that starts or stops drag detection
// when the floating-window switch changes.
//
//wails:ignore
func (s *Service) SetFloatingWatch(watch func(enabled bool)) {
	s.floatingWatch = watch
}

// ListFloatingDevices returns peers that are online and currently accessible
// with either a saved password or an active authenticated session.
func (s *Service) ListFloatingDevices() []FloatingDeviceView {
	devices := s.discovery.Devices()
	result := make([]FloatingDeviceView, 0, len(devices))
	for _, device := range devices {
		if !device.Online || (!s.hasStoredPassword(device.ID) && !s.hasSession(device.ID)) {
			continue
		}
		result = append(result, FloatingDeviceView{
			ID:      device.ID,
			Name:    device.Name,
			Address: device.Address,
		})
	}
	return result
}

func (s *Service) notifyFloatingDevices() {
	if s.app != nil {
		s.app.Event.Emit("floating:devices", s.ListFloatingDevices())
	}
}

// ShowFloatingWindow displays the device window only when enabled and usable.
// It is also the start-drag callback used by internal/dragwatch.
//
//wails:ignore
func (s *Service) ShowFloatingWindow() bool {
	if !s.store.Snapshot().FloatingEnabled || len(s.ListFloatingDevices()) == 0 || s.floatingWindow == nil {
		return false
	}
	s.cancelFloatingHide()
	devices := s.ListFloatingDevices()
	floating.Place(s.app, s.floatingWindow, s.store.Snapshot().FloatingPosition, len(devices))
	if s.app != nil {
		s.app.Event.Emit("floating:devices", devices)
		s.app.Event.Emit("floating:position", s.store.Snapshot().FloatingPosition)
		s.app.Event.Emit("floating:preview", false)
	}
	s.floatingWindow.Show()
	return true
}

// ShowFloatingPreview displays the preview for three seconds. Unlike the
// drag-triggered window it remains useful when there are no eligible peers.
func (s *Service) ShowFloatingPreview() error {
	if !s.store.Snapshot().FloatingEnabled {
		return errors.New("悬浮窗功能已关闭")
	}
	if s.floatingWindow == nil {
		return errors.New("悬浮窗尚未就绪")
	}
	s.cancelFloatingHide()
	devices := s.ListFloatingDevices()
	floating.Place(s.app, s.floatingWindow, s.store.Snapshot().FloatingPosition, len(devices))
	if s.app != nil {
		s.app.Event.Emit("floating:devices", devices)
		s.app.Event.Emit("floating:position", s.store.Snapshot().FloatingPosition)
		s.app.Event.Emit("floating:preview", true)
	}
	s.floatingWindow.Show()
	s.HideFloatingWindowAfter(3 * time.Second)
	return nil
}

// HideFloatingWindow immediately hides the auxiliary window.
func (s *Service) HideFloatingWindow() {
	s.cancelFloatingHide()
	if s.floatingWindow != nil {
		s.floatingWindow.Hide()
	}
}

// HideFloatingWindowAfter schedules a cancellable delayed hide. Starting a new
// drag or showing a preview cancels the previous hide request.
//
//wails:ignore
func (s *Service) HideFloatingWindowAfter(delay time.Duration) {
	if delay <= 0 {
		s.HideFloatingWindow()
		return
	}
	s.floatingMu.Lock()
	if s.floatingHideCancel != nil {
		close(s.floatingHideCancel)
	}
	cancel := make(chan struct{})
	s.floatingHideCancel = cancel
	s.floatingMu.Unlock()

	supervise.Go(s.logger, "悬浮窗延迟隐藏", func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-cancel:
			return
		case <-timer.C:
			if s.floatingWindow != nil {
				s.floatingWindow.Hide()
			}
		}
	})
}

// RequestFloatingUpload forwards a drop to the main window upload workflow.
func (s *Service) RequestFloatingUpload(peerID string, paths []string) error {
	if !s.store.Snapshot().FloatingEnabled {
		return errors.New("悬浮窗功能已关闭")
	}
	var selected PeerDeviceView
	for _, device := range s.deviceViews(s.discovery.Devices()) {
		if device.ID == strings.TrimSpace(peerID) {
			selected = device
			break
		}
	}
	if selected.ID == "" || !selected.Online || (!selected.HasSavedPassword && !s.hasSession(selected.ID)) {
		return errors.New("目标设备当前无法访问，请先连接设备或保存访问密码")
	}
	clean := cleanLocalPaths(paths)
	if len(clean) == 0 {
		return errors.New("没有可上传的文件")
	}
	if s.app == nil {
		return errors.New("应用尚未就绪")
	}
	s.app.Event.Emit("floating:upload-request", FloatingUploadRequest{Peer: selected, Paths: clean})
	return nil
}

// NotifyFloatingUploadQueued shows a short status on the floating window after
// the existing upload flow successfully queues the files.
func (s *Service) NotifyFloatingUploadQueued() {
	s.ShowFloatingWindow()
	if s.app != nil {
		s.app.Event.Emit("floating:upload-status", map[string]string{"status": "queued"})
	}
}

// NotifyFloatingUploadFailed tells the drop window not to silently discard an
// error that occurred in the main-window upload workflow.
func (s *Service) NotifyFloatingUploadFailed(message string) {
	s.ShowFloatingWindow()
	if s.app != nil {
		s.app.Event.Emit("floating:upload-status", map[string]string{"status": "failed", "message": message})
	}
}

// ShowMainWindow presents the main window for conflicts and upload errors.
func (s *Service) ShowMainWindow() {
	if s.mainWindow == nil {
		return
	}
	s.mainWindow.Restore()
	s.mainWindow.Show()
	s.mainWindow.Focus()
}

func (s *Service) cancelFloatingHide() {
	s.floatingMu.Lock()
	if s.floatingHideCancel != nil {
		close(s.floatingHideCancel)
		s.floatingHideCancel = nil
	}
	s.floatingMu.Unlock()
}

func (s *Service) hasSession(deviceID string) bool {
	_, ok := s.session(deviceID)
	return ok
}

func validFloatingPosition(position string) bool {
	switch position {
	case config.FloatingTopCenter, config.FloatingBottomCenter,
		config.FloatingTopLeft, config.FloatingTopRight,
		config.FloatingBottomLeft, config.FloatingBottomRight:
		return true
	default:
		return false
	}
}
