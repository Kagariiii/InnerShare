// Package dragwatch provides the platform-specific hook for external file drags.
package dragwatch

import "context"

// Callbacks are invoked when an external file drag starts and ends.
type Callbacks struct {
	DragStarted func()
	DragEnded   func()
}

// Watcher listens for operating-system file drag state changes.
type Watcher interface {
	Run(context.Context, Callbacks) error
}

type emptyWatcher struct{}

func (emptyWatcher) Run(ctx context.Context, _ Callbacks) error {
	<-ctx.Done()
	return nil
}
