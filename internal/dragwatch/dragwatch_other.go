//go:build !darwin && !windows

package dragwatch

// New returns the no-op watcher on unsupported platforms.
func New() Watcher { return emptyWatcher{} }
