// Package background owns work that goes on after the request that started it. A goroutine started with a
// bare go statement is cut off at shutdown while it may be writing, and a panic in it stops the process.
// Work started through a Group is cancelled at shutdown and waited for, before the database is closed.
package background

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
)

// ErrStopped is returned by Go once Shutdown has been called.
var ErrStopped = errors.New("background: shutting down")

// Group runs background tasks. Make one per process with New and call Shutdown before closing anything
// the tasks use.
type Group struct {
	stop   context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	stopped bool
	wg      sync.WaitGroup
}

// New returns a Group with no tasks.
func New() *Group {
	ctx, cancel := context.WithCancel(context.Background())

	return &Group{stop: ctx, cancel: cancel}
}

// Go runs task on its own goroutine. The task's context has the values of ctx (a request ID, for the log)
// but not its cancellation; it is cancelled by Shutdown. A panic is logged and ends only that task. After
// Shutdown, Go starts nothing and returns ErrStopped.
func (g *Group) Go(ctx context.Context, name string, task func(ctx context.Context)) error {
	// Add under the lock: Shutdown must never see a zero count while a task is about to start
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return fmt.Errorf("start %s: %w", name, ErrStopped)
	}

	tctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	release := context.AfterFunc(g.stop, cancel)
	g.wg.Go(func() {
		defer cancel()
		defer release()
		defer func() {
			if p := recover(); p != nil {
				slog.ErrorContext(tctx, "background task panicked", "task", name, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			}
		}()
		task(tctx)
	})

	return nil
}

// Shutdown cancels every task and waits until all have returned, or until ctx ends, whose error it then
// returns.
func (g *Group) Shutdown(ctx context.Context) error {
	g.mu.Lock()
	g.stopped = true
	g.mu.Unlock()
	g.cancel()

	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("background tasks still running: %w", ctx.Err())
	}
}
