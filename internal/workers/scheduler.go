package workers

import (
	"context"
	"time"
)

// Scheduler runs Task on a fixed interval until the context is cancelled.
type Scheduler struct {
	Interval time.Duration
	Task     Task
}

// Run loops until ctx is done. The first tick fires after one interval.
func (s *Scheduler) Run(ctx context.Context) {
	if s.Interval <= 0 || s.Task == nil {
		return
	}
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Task(ctx)
		}
	}
}
