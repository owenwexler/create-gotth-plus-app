package background

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

type key struct{}

func TestTaskOutlivesItsRequestAndStopsAtShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := New()
		req, cancelReq := context.WithCancel(context.WithValue(t.Context(), key{}, "request-1"))
		var stoppedAfter bool
		var value any
		if err := g.Go(req, "job", func(ctx context.Context) {
			value = ctx.Value(key{})
			<-ctx.Done()
			time.Sleep(time.Second) // finishing a write
			stoppedAfter = true
		}); err != nil {
			t.Fatal(err)
		}
		cancelReq()
		time.Sleep(time.Hour)
		if stoppedAfter {
			t.Fatal("the task ended with its request")
		}

		if err := g.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !stoppedAfter || value != "request-1" {
			t.Errorf("Shutdown returned before the task (%t); context value %v", stoppedAfter, value)
		}
		if err := g.Go(t.Context(), "late", func(context.Context) { t.Error("ran after Shutdown") }); !errors.Is(err, ErrStopped) {
			t.Errorf("Go after Shutdown: %v", err)
		}
	})
}

func TestPanicEndsOnlyTheTask(t *testing.T) {
	g := New()
	if err := g.Go(t.Context(), "bad", func(context.Context) { panic("boom") }); err != nil {
		t.Fatal(err)
	}
	if err := g.Shutdown(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestShutdownGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := New()
		release := make(chan struct{})
		if err := g.Go(t.Context(), "stuck", func(context.Context) { <-release }); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := g.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the deadline", err)
		}
		close(release)
	})
}
