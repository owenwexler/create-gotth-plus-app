package cache

import (
	"context"
	"errors"
	"testing"
	"time"
)

// flaky is a Cache that counts its calls and fails with err.
type flaky struct {
	Cache
	err   error
	calls int
}

func (f *flaky) Get(context.Context, string) ([]byte, error) { f.calls++; return []byte("v"), f.err }
func (f *flaky) Set(context.Context, string, []byte, time.Duration) error {
	f.calls++
	return f.err
}
func (f *flaky) Delete(context.Context, ...string) error { f.calls++; return f.err }

func TestBreakerSkipsAFailingServer(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1000, 0)
	f := &flaky{Cache: Disabled(), err: errors.New("i/o timeout")}
	b := newBreaker(f)
	b.now = func() time.Time { return now }

	for range 50 {
		if _, err := b.Get(ctx, "k"); err == nil {
			t.Fatal("no error from a failing server")
		}
	}
	if f.calls != breakerFailures {
		t.Fatalf("a failing server was asked %d times, want %d", f.calls, breakerFailures)
	}
	if _, err := b.Get(ctx, "k"); !errors.Is(err, ErrSkipped) {
		t.Errorf("open breaker: %v, want ErrSkipped", err)
	}
	// a Delete must reach the server whatever the breaker thinks: skipping it would leave stale data
	if err := b.Delete(ctx, "k"); errors.Is(err, ErrSkipped) || f.calls != breakerFailures+1 {
		t.Errorf("a Delete was skipped (%v, %d calls)", err, f.calls)
	}

	// after the pause one call tries again; its failure keeps the breaker open
	now = now.Add(breakerPause)
	before := f.calls
	for range 10 {
		_, _ = b.Get(ctx, "k")
	}
	if n := f.calls - before; n != 1 {
		t.Errorf("%d calls after the pause, want 1", n)
	}

	// the server recovers
	f.err = nil
	now = now.Add(breakerPause)
	for range 3 {
		if v, err := b.Get(ctx, "k"); err != nil || string(v) != "v" {
			t.Errorf("after recovery: %q, %v", v, err)
		}
	}
}

func TestBreakerIgnoresMissesAndDepartedCallers(t *testing.T) {
	f := &flaky{Cache: Disabled()}
	b := newBreaker(f)
	for _, err := range []error{ErrMiss, context.Canceled, errTTL} {
		f.err = err
		for range 20 {
			if _, got := b.Get(context.Background(), "k"); !errors.Is(got, err) {
				t.Fatalf("got %v, want %v", got, err)
			}
		}
	}
}
