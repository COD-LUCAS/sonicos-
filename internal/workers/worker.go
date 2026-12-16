package workers

import (
	"context"
	"log/slog"
)

// Worker consumes jobs from a bounded channel and processes each with Handle,
// isolating failures per job and stopping on context cancellation.
type Worker[T any] struct {
	Queue  <-chan T
	Handle func(context.Context, T) error
	Logger *slog.Logger
}

// Run is the worker loop. It is safe to run many copies concurrently.
func (w *Worker[T]) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-w.Queue:
			if err := w.Handle(ctx, job); err != nil && w.Logger != nil {
				w.Logger.Error("worker job failed", "error", err)
			}
		}
	}
}
