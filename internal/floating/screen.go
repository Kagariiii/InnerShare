package floating

import "github.com/wailsapp/wails/v3/pkg/application"

func screenUnderCursor(app *application.App) *application.Screen {
	if app == nil || app.Screen == nil {
		return nil
	}
	if id := cursorScreenID(); id != "" {
		if screen := app.Screen.GetByID(id); screen != nil {
			return screen
		}
	}
	if x, y, ok := cursorPosition(); ok {
		return app.Screen.ScreenNearestPhysicalPoint(application.Point{X: x, Y: y})
	}
	return app.Screen.GetPrimary()
}
