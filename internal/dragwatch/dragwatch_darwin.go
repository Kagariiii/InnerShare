//go:build darwin

package dragwatch

// New returns the intentionally empty macOS watcher. Finder drag detection is
// implemented in the following development step.
func New() Watcher { return emptyWatcher{} }
