//go:build !darwin && !windows

package floating

func cursorPosition() (int, int, bool) { return 0, 0, false }

func cursorScreenID() string { return "" }
