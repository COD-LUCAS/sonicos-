// Package workers provides a bounded worker pool and a periodic scheduler with
// context-based cancellation, so concurrency stays controlled and shutdown is
// graceful.
package workers

import (
	"context"
	"sync"
)

// Task is a unit of long-running work bound to a context.
type Task func(context.Context)

// Pool runs a bounded number of copies of a task plus any number of single
// tracked goroutines, and waits for all of them on Wait.
type Pool struct {
	n  int
	wg sync.WaitGroup
}

// New creates a pool that runs n concurrent copies. n is clamped to >= 1.
func New(n int) *Pool {
	if n < 1 {
		n = 1
	}
	return &Pool{n: n}
}

// Start launches n copies of task.
func (p *Pool) Start(ctx context.Context, task Task) {
	for range p.n {
		p.Go(ctx, task)
	}
}

// Go launches a single tracked goroutine running task.
func (p *Pool) Go(ctx context.Context, task Task) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		task(ctx)
	}()
}

// Wait blocks until all started goroutines have returned.
func (p *Pool) Wait() { p.wg.Wait() }
