package cache

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// ErrSkipped is returned while the breaker is open: the cache server failed moments ago, so it was not
// asked. CheckCache treats it as a miss, without a log line for each one.
var ErrSkipped = errors.New("cache: skipped, the server is not answering")

const (
	// breakerFailures in a row open the breaker.
	breakerFailures = 3
	// breakerPause is how long the server is then left alone before one call tries it again.
	breakerPause = 5 * time.Second
)

// breaker stops calling a cache server that is failing. Without it every cache call waits out its own
// timeout: a page that made 13 of them was measured at 6.8 seconds with a hung server.
// After breakerFailures failures in a row, calls return ErrSkipped at once; every breakerPause one call is
// let through, and the first success closes the breaker again.
type breaker struct {
	c     Cache
	pause time.Duration
	now   func() time.Time

	mu       sync.Mutex
	failures int
	until    time.Time // closed when zero
	probing  bool
}

func newBreaker(c Cache) *breaker {
	return &breaker{c: c, pause: breakerPause, now: time.Now}
}

type mustTryKey struct{}

// mustTry marks a call that has to reach the server even while the breaker is open: a Ping, and a Delete,
// because the server may be back and skipping the Delete would leave old data being served.
func mustTry(ctx context.Context) context.Context { return context.WithValue(ctx, mustTryKey{}, true) }

func (b *breaker) allow(ctx context.Context) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.until.IsZero() || ctx.Value(mustTryKey{}) != nil {
		return true
	}
	if b.probing || b.now().Before(b.until) {
		return false
	}
	b.probing = true

	return true
}

// done records how a call went. It is written after the unlock, so a slow log cannot hold up other calls.
func (b *breaker) done(ctx context.Context, err error) {
	b.mu.Lock()
	wasOpen, opened := !b.until.IsZero(), false
	b.probing = false
	switch {
	case err == nil, errors.Is(err, ErrMiss):
		b.failures, b.until = 0, time.Time{}
	case errors.Is(err, context.Canceled), errors.Is(err, errCaller):
		// the caller went away, or asked for something impossible; that says nothing about the server
	default:
		b.failures++
		if wasOpen || b.failures >= breakerFailures {
			b.until, opened = b.now().Add(b.pause), !wasOpen
		}
	}
	closed := wasOpen && b.until.IsZero()
	b.mu.Unlock()

	switch {
	case opened:
		slog.WarnContext(ctx, "cache server failing, skipping the cache", "retryEvery", b.pause, "err", err)
	case closed:
		slog.InfoContext(ctx, "cache server is answering again")
	}
}

func (b *breaker) do(ctx context.Context, call func() error) error {
	if !b.allow(ctx) {
		return ErrSkipped
	}
	err := errors.New("cache: call panicked")
	defer func() { b.done(ctx, err) }()
	err = call()

	return err
}

func (b *breaker) Get(ctx context.Context, key string) (v []byte, err error) {
	err = b.do(ctx, func() error {
		var err error
		v, err = b.c.Get(ctx, key)
		return err
	})

	return v, err
}

func (b *breaker) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return b.do(ctx, func() error { return b.c.Set(ctx, key, value, ttl) })
}

// Delete always asks the server: see mustTry.
func (b *breaker) Delete(ctx context.Context, keys ...string) error {
	return b.do(mustTry(ctx), func() error { return b.c.Delete(ctx, keys...) })
}

// Ping always asks the server: that is its purpose.
func (b *breaker) Ping(ctx context.Context) error {
	return b.do(mustTry(ctx), func() error { return b.c.Ping(ctx) })
}

func (b *breaker) Close() error { return b.c.Close() }
