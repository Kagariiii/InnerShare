// Package floating creates and positions the non-activating device drop window.
package floating

import (
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	WindowWidthHorizontal  = 560
	WindowHeightHorizontal = 110
	WindowWidthVertical    = 110
	WindowHeightVertical   = 320
	EdgeInset              = 14
	DeviceCardSize         = 84
	DeviceCardGap          = 6
	WindowContentInset     = 26
)

// NewWindow creates the hidden, transparent window used for drag-and-drop.
func NewWindow(app *application.App) *application.WebviewWindow {
	options := application.WebviewWindowOptions{
		Name:             "floating",
		Title:            "InnerShare",
		Width:            WindowWidthHorizontal,
		Height:           WindowHeightHorizontal,
		MinWidth:         0,
		MinHeight:        0,
		Hidden:           true,
		Frameless:        true,
		DisableResize:    true,
		AlwaysOnTop:      true,
		BackgroundType:   application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		URL:              "/floating.html",
		EnableFileDrop:   true,
		Mac: application.MacWindow{
			Backdrop:    application.MacBackdropTransparent,
			WindowClass: application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{
				NonActivating: true,
				FloatingPanel: true,
			},
			WindowLevel: application.MacWindowLevelPopUpMenu,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary |
				application.MacWindowCollectionBehaviorStationary |
				application.MacWindowCollectionBehaviorIgnoresCycle,
		},
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: true,
			// WS_EX_TOPMOST | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE. Wails replaces the
			// whole extended style with this value, so TOPMOST must be listed here too;
			// otherwise AlwaysOnTop is lost on Windows. TOOLWINDOW keeps the window out
			// of the task switcher, NOACTIVATE avoids taking focus during a drag.
			ExStyle: 0x00000008 | 0x00000080 | 0x08000000,
		},
	}
	return app.Window.NewWithOptions(options)
}

// Place positions the window on the display under the current pointer and
// sizes it according to the selected edge/ corner layout.
func Place(app *application.App, window *application.WebviewWindow, position string, deviceCount int) {
	if app == nil || window == nil {
		return
	}
	cardCount := max(1, deviceCount)
	screen := screenUnderCursor(app)
	if screen == nil {
		screen = app.Screen.GetPrimary()
	}
	horizontal := position == "top-center" || position == "bottom-center"
	width, height := WindowWidthVertical, WindowHeightHorizontal
	if horizontal {
		width = min(WindowWidthHorizontal, cardCount*DeviceCardSize+(cardCount-1)*DeviceCardGap+WindowContentInset)
	} else {
		height = min(WindowHeightVertical, cardCount*DeviceCardSize+(cardCount-1)*DeviceCardGap+WindowContentInset)
	}
	if screen == nil {
		window.SetSize(width, height)
		window.Center()
		return
	}

	work := screen.WorkArea
	if work.Width <= 0 || work.Height <= 0 {
		work = screen.Bounds
	}

	width = min(width, max(160, work.Width-2*EdgeInset))
	height = min(height, max(110, work.Height-2*EdgeInset))
	window.SetSize(width, height)
	window.SetScreen(screen)

	x, y := work.X+EdgeInset, work.Y+EdgeInset
	switch strings.TrimSpace(position) {
	case "top-center":
		x = work.X + (work.Width-width)/2
	case "bottom-center":
		x = work.X + (work.Width-width)/2
		y = work.Y + work.Height - height - EdgeInset
	case "top-right":
		x = work.X + work.Width - width - EdgeInset
	case "bottom-left":
		y = work.Y + work.Height - height - EdgeInset
	case "bottom-right":
		x = work.X + work.Width - width - EdgeInset
		y = work.Y + work.Height - height - EdgeInset
	case "top-left":
	default:
		x = work.X + (work.Width-width)/2
	}
	window.SetPosition(x, y)
}
