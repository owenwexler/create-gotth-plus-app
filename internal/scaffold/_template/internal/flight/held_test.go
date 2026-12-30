package flight

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// held is a Held[int32] whose loads count up, with a clock, a generation and an error to set.
type held struct {
	*Held[int32]
	now   time.Time
	gen   string
	err   error
	loads atomic.Int32
}

func newHeld() *held {
	h := &held{now: time.Unix(1000, 0), gen: "a"}
	h.Held = NewHeld(HeldOptions[int32]{
		Name: "test", Timeout: time.Minute, Retry: 30 * time.Second,
		Load: func(context.Context, string) (int32, time.Duration, error) {
			n := h.loads.Add(1)
			return n, time.Hour, h.err
		},
		Generation: func(context.Context) string { return h.gen },
		Now:        func() time.Time { return h.now },
	})
	return h
}

func (h *held) want(t *testing.T, when string, value, loads int32) {
	t.Helper()
	v, err := h.Get(context.Background())
	if err != nil || v != value || h.loads.Load() != loads {
		t.Errorf("%s: value %d after %d loads, %v; want %d after %d", when, v, h.loads.Load(), err, value, loads)
	}
}

func TestHeld(t *testing.T) {
	h := newHeld()
	h.err = errors.New("down")
	if _, err := h.Get(context.Background()); !errors.Is(err, h.err) {
		t.Fatalf("nothing to serve: err = %v", err)
	}
	h.err = nil
	h.want(t, "first load", 2, 2)
	h.want(t, "held", 2, 2)

	h.now = h.now.Add(time.Hour)
	h.want(t, "expired", 3, 3)

	h.gen = "b"
	h.want(t, "purged", 4, 4)
	h.gen = ""
	h.want(t, "generation unknown", 4, 4)
	h.gen = "b"

	// a failed load keeps the old value and is not tried again at once
	h.err = errors.New("down")
	h.now = h.now.Add(time.Hour)
	h.want(t, "outage", 4, 5)
	h.want(t, "during the pause", 4, 5)
	h.gen = "c"
	h.want(t, "purged in an outage", 4, 6)
	h.want(t, "during the pause", 4, 6)
	h.err = nil
	h.now = h.now.Add(30 * time.Second)
	h.want(t, "recovered", 7, 7)
}

// While one caller refreshes an expired value, the others are not held up. A caller that leaves does not
// undo the refresh.
func TestHeldServesTheOldValueDuringARefresh(t *testing.T) {
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	started, release := make(chan struct{}), make(chan struct{})
	loads := 0
	h := NewHeld(HeldOptions[int]{
		Name: "test", Timeout: time.Minute, Retry: time.Second,
		Load: func(context.Context, string) (int, time.Duration, error) {
			loads++
			if loads == 2 {
				close(started)
				<-release
			}
			return loads, time.Hour, nil
		},
		Now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
	})
	if v, err := h.Get(context.Background()); v != 1 || err != nil {
		t.Fatal(v, err)
	}
	mu.Lock()
	now = now.Add(time.Hour)
	mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	left := make(chan error)
	go func() { _, err := h.Get(ctx); left <- err }()
	<-started
	if v, err := h.Get(context.Background()); v != 1 || err != nil {
		t.Errorf("during the refresh: %d, %v", v, err)
	}
	cancel()
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Errorf("the caller that left got %v", err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if v, _ := h.Get(context.Background()); v == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the refresh was lost with its caller")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestHeldSurvivesAPanic(t *testing.T) {
	h := newHeld()
	h.want(t, "first load", 1, 1)
	load := h.o.Load
	h.o.Load = func(context.Context, string) (int32, time.Duration, error) { panic("boom") }
	h.now = h.now.Add(time.Hour)
	var p *PanicError
	if _, err := h.Get(context.Background()); !errors.As(err, &p) {
		t.Errorf("err = %v, want a PanicError", err)
	}
	h.o.Load = load
	h.want(t, "after the panic", 2, 2)
}
