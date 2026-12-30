package flight

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Held keeps one loaded value in memory and replaces it when it expires, or when the data generation it
// was loaded under is no longer the current one (a cache purge).
//
// Only the first load, and one after a purge, make callers wait. When the value has merely expired, one
// caller refreshes it and the others go on with the old one. When a load fails, the old value is kept and
// the load is tried again after a pause; the error is returned only when there is nothing to serve.
type Held[T any] struct {
	o     HeldOptions[T]
	group Group

	mu         sync.Mutex
	value      T
	ok         bool // value has been loaded
	generation string
	expires    time.Time
	refreshing bool
}

// HeldOptions configure a Held. Name, Timeout, Retry and Load are required.
type HeldOptions[T any] struct {
	// Name is what the value is called in the log.
	Name string
	// Timeout bounds one load.
	Timeout time.Duration
	// Retry is how long to go on with the old value after a failed load.
	Retry time.Duration
	// Load reads the value and says how long to use it. generation is the one it is loaded under.
	Load func(ctx context.Context, generation string) (value T, use time.Duration, err error)
	// Generation names the current data generation, "" when it is not known (the value is kept then). Nil
	// when purges do not matter.
	Generation func(ctx context.Context) string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// NewHeld returns a Held with nothing loaded yet.
func NewHeld[T any](o HeldOptions[T]) *Held[T] {
	if o.Now == nil {
		o.Now = time.Now
	}

	return &Held[T]{o: o}
}

// Get returns the value. It is shared with every other caller: treat it as read-only.
func (h *Held[T]) Get(ctx context.Context) (T, error) {
	generation := ""
	if h.o.Generation != nil {
		generation = h.o.Generation(ctx)
	}

	h.mu.Lock()
	current := h.ok && (generation == "" || generation == h.generation)
	if current && (h.refreshing || h.o.Now().Before(h.expires)) {
		defer h.mu.Unlock()
		return h.value, nil
	}
	h.refreshing = current
	h.mu.Unlock()

	// The state is updated inside the shared work, not by its caller, so it is right even when every
	// caller has given up waiting. The key holds the generation: a load begun before a purge may have
	// read the old data, and must not answer a request that came after it.
	return Do(ctx, &h.group, "held:"+h.o.Name+":"+generation, h.o.Timeout, func(ctx context.Context) (T, error) {
		return h.load(ctx, generation)
	})
}

func (h *Held[T]) load(ctx context.Context, generation string) (T, error) {
	defer func() { // also after a panic
		h.mu.Lock()
		h.refreshing = false
		h.mu.Unlock()
	}()
	value, use, err := h.o.Load(ctx, generation)

	h.mu.Lock()
	defer h.mu.Unlock()
	h.refreshing = false
	if err != nil {
		if !h.ok {
			return value, err
		}
		slog.WarnContext(ctx, "refresh failed, keeping the previous copy", "name", h.o.Name, "retryAfter", h.o.Retry, "err", err)
		h.generation, h.expires = generation, h.o.Now().Add(h.o.Retry)

		return h.value, nil
	}
	h.value, h.ok, h.generation, h.expires = value, true, generation, h.o.Now().Add(use)

	return value, nil
}
