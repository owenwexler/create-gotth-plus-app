package flight

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestDoSharesOneCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g Group
		var calls atomic.Int32
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				v, err := Do(t.Context(), &g, "k", time.Minute, func(context.Context) (int, error) {
					calls.Add(1)
					time.Sleep(time.Second)
					return 7, nil
				})
				if v != 7 || err != nil {
					t.Errorf("got %d, %v", v, err)
				}
			})
		}
		wg.Wait()
		if n := calls.Load(); n != 1 {
			t.Errorf("ran %d times, want 1", n)
		}
	})
}

// A panic in shared work must reach every caller as an error and leave the process running: DoChan would
// otherwise re-panic on its own goroutine.
func TestDoTurnsAPanicIntoAnErrorForEveryCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g Group
		var wg sync.WaitGroup
		var failed atomic.Int32
		for range 10 {
			wg.Go(func() {
				_, err := Do(t.Context(), &g, "k", time.Minute, func(context.Context) (int, error) {
					time.Sleep(time.Second)
					panic("boom")
				})
				if pe, ok := errors.AsType[*PanicError](err); ok && pe.Value == "boom" {
					failed.Add(1)
				}
			})
		}
		wg.Wait()
		if n := failed.Load(); n != 10 {
			t.Errorf("%d of 10 callers got the panic as an error", n)
		}
		if v, err := Do(t.Context(), &g, "k", time.Minute, func(context.Context) (int, error) { return 1, nil }); v != 1 || err != nil {
			t.Errorf("the next call got %d, %v", v, err)
		}
	})
}

func TestDoOutlivesTheFirstCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g Group
		var calls atomic.Int32
		first, cancel := context.WithCancel(t.Context())
		work := func(ctx context.Context) (string, error) {
			calls.Add(1)
			select {
			case <-time.After(time.Second):
				return "done", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		firstErr := make(chan error, 1)
		go func() {
			_, err := Do(first, &g, "k", time.Minute, work)
			firstErr <- err
		}()
		synctest.Wait()
		// the second caller joins the first one's work, whose context the work was started with
		type result struct {
			v   string
			err error
		}
		second := make(chan result, 1)
		go func() {
			v, err := Do(t.Context(), &g, "k", time.Minute, work)
			second <- result{v, err}
		}()
		synctest.Wait()
		cancel()
		if err := <-firstErr; !errors.Is(err, context.Canceled) {
			t.Errorf("the caller that left got %v", err)
		}
		if r := <-second; r.v != "done" || r.err != nil {
			t.Errorf("the other caller got %q, %v", r.v, r.err)
		}
		if n := calls.Load(); n != 1 {
			t.Errorf("the work ran %d times, want 1", n)
		}
	})
}

func TestDoTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g Group
		_, err := Do(t.Context(), &g, "k", time.Second, func(ctx context.Context) (int, error) {
			<-ctx.Done()
			return 0, ctx.Err()
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the timeout", err)
		}
	})
}
