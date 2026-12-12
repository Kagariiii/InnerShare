//go:build windows

package dragwatch

// New returns the intentionally empty Windows watcher. Explorer drag
// detection is implemented in a later development step.
func New() Watcher { return emptyWatcher{} }
