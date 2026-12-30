package cache

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
)

// CheckCache returns the value cached under key. On a miss it calls fetch (usually a database
// query), caches what fetch returns for ttl, and returns it.
//
//   - A fetch error is returned as it is (so errors.Is still works) and is never cached.
//   - The cache failing never fails the request: a read error counts as a miss, and a write error
//     only logs a warning. When the cache server is down, every call goes to fetch.
//   - Values are stored as JSON, so T must survive encoding/json: exported fields only, and no
//     channels or functions.
//   - A nil or disabled cache (CacheURL is empty) always calls fetch.
//
// Include everything the value depends on in the key, above all the user or owner for per-user data
// ("tasks:owner:<id>:page:2"), and delete the key (c.Delete) when the data changes, or keep ttl short
// enough that stale data doesn't matter. For example:
//
//	cities, err := cache.CheckCache(r.Context(), c, "cities", 7*24*time.Hour,
//		func(ctx context.Context) ([]model.City, error) { return repo.Cities(ctx) })
func CheckCache[T any](ctx context.Context, c Cache, key string, ttl time.Duration, fetch func(ctx context.Context) (T, error)) (T, error) {
	if IsDisabled(c) {
		return fetch(ctx)
	}

	b, err := read(ctx, c, key)
	skipped := errors.Is(err, ErrSkipped)
	if err == nil {
		var v T
		if err := json.Unmarshal(b, &v); err == nil {
			return v, nil
		} else {
			// e.g. the type changed since the entry was written; it is overwritten below
			slog.WarnContext(ctx, "cache entry unreadable, fetching instead", "key", key, "err", err)
		}
	}

	v, err := fetch(ctx)
	if err != nil {
		// returned before anything is written, so a failed fetch is never cached
		var zero T
		return zero, err
	}
	if skipped {
		return v, nil // the server is not answering: do not spend time encoding for it
	}

	b, err = json.Marshal(v)
	if err != nil {
		slog.WarnContext(ctx, "cache value not encodable, not cached", "key", key, "err", err)
		return v, nil
	}
	write(ctx, c, key, b, ttl)

	return v, nil
}

// CheckCacheBytes is CheckCache for a value that already is bytes, such as a finished and compressed
// response: it is stored and returned as it is, with no decoding on a hit. Treat the result as read-only.
func CheckCacheBytes(ctx context.Context, c Cache, key string, ttl time.Duration, fetch func(ctx context.Context) ([]byte, error)) ([]byte, error) {
	if IsDisabled(c) {
		return fetch(ctx)
	}

	b, err := read(ctx, c, key)
	if err == nil {
		return b, nil
	}
	skipped := errors.Is(err, ErrSkipped)
	if b, err = fetch(ctx); err != nil {
		return nil, err
	}
	if !skipped {
		write(ctx, c, key, b, ttl)
	}

	return b, nil
}

// read gets key and logs the outcome. Any error means: fetch the value instead.
func read(ctx context.Context, c Cache, key string) ([]byte, error) {
	b, err := c.Get(ctx, key)
	switch {
	case err == nil:
		slog.DebugContext(ctx, "cache hit", "key", key)
	case errors.Is(err, ErrMiss):
		slog.DebugContext(ctx, "cache miss", "key", key)
	case errors.Is(err, ErrSkipped), errors.Is(err, context.Canceled):
		// the breaker logged the failure once; a caller that left is no failure
		slog.DebugContext(ctx, "cache not read", "key", key, "err", err)
	default:
		slog.WarnContext(ctx, "cache read failed, fetching instead", "key", key, "err", err)
	}

	return b, err
}

// write stores b. A failure is logged and otherwise ignored: the caller has its value.
func write(ctx context.Context, c Cache, key string, b []byte, ttl time.Duration) {
	if err := c.Set(ctx, key, b, ttl); err != nil && !errors.Is(err, ErrSkipped) && !errors.Is(err, context.Canceled) {
		slog.WarnContext(ctx, "cache write failed", "key", key, "err", err)
	}
}
