// Package flight shares one piece of work between callers that ask for it at the same time, without tying
// the work to any one of them.
//
// golang.org/x/sync/singleflight does the sharing. Two things around it are easy to get wrong, so they are
// done here once: the work runs detached from the first caller's cancellation (one client hanging up must
// not fail the others), and a panic in it is recovered. singleflight.DoChan re-panics on a goroutine of its
// own, where no recover middleware can reach it, and that stops the whole process.
package flight

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"golang.org/x/sync/singleflight"
)

// Group shares work by key. The zero Group is ready to use.
type Group struct {
	g singleflight.Group
}

// PanicError is the error every caller gets when the shared work panicked. The stack is in the log, not in
// the error.
type PanicError struct {
	// Value is what the work panicked with.
	Value any
}

// Error implements error.
func (e *PanicError) Error() string { return fmt.Sprintf("shared work panicked: %v", e.Value) }

// Do runs fn once for all callers that ask for key while it runs, and gives each of them its result: treat
// it as read-only. fn gets a context with the values of the first caller's and a deadline of timeout, but
// not that caller's cancellation. A caller whose own context ends stops waiting and gets its context's
// error; the work goes on for the others. Every caller of one key must use the same T.
func Do[T any](ctx context.Context, g *Group, key string, timeout time.Duration, fn func(ctx context.Context) (T, error)) (T, error) {
	var zero T

	ch := g.g.DoChan(key, func() (v any, err error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		defer func() {
			if p := recover(); p != nil {
				slog.ErrorContext(fctx, "shared work panicked", "key", key, "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
				v, err = nil, &PanicError{Value: p}
			}
		}()

		return fn(fctx)
	})

	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err
		}
		if res.Val == nil {
			// a nil value of an interface type T does not survive the trip through any
			return zero, nil
		}
		v, ok := res.Val.(T)
		if !ok {
			return zero, fmt.Errorf("shared work %q gave %T, not the requested type", key, res.Val)
		}
		return v, nil
	}
}
