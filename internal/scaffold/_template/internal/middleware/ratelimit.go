package middleware

import (
	"hash/maphash"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/owenwexler/gotth-plus/internal/view"
)

// Limit is a token bucket: Rate requests per second with bursts up to Burst.
type Limit struct {
	Rate  rate.Limit
	Burst int
}

// RateLimits configures per-client limits. A Limit with no Burst refuses every request it applies to.
type RateLimits struct {
	All       Limit // every request that is not a static asset
	Mutations Limit // POST/PUT/PATCH/DELETE, applied in addition to All
	Static    Limit // requests under /static/, in a bucket of their own: a page load asks for many files
}

const (
	limiterSweepEvery   = time.Minute
	limiterIdleMargin   = time.Second
	rateLimitRetryAfter = "1"
	// limiterMaxClients caps the buckets one Limiter keeps, at about 200 bytes each.
	limiterMaxClients = 100_000
	// overflowBuckets is how many shared buckets new clients are spread over once the table is full.
	overflowBuckets = 1024
)

// Limiter holds one token bucket per key (a client address, an account, an API key). A bucket nobody has used
// for as long as it takes to refill is the same as a new one, so it is dropped after that time. The table
// is also capped: when limiterMaxClients keys are active at once, further new keys share a fixed set of
// buckets, so a flood from endless addresses costs neither unbounded memory nor a fresh burst for each
// address. A client that already has a bucket keeps it.
type Limiter struct {
	mu        sync.Mutex
	limit     Limit
	idle      time.Duration
	max       int
	now       func() time.Time
	seed      maphash.Seed
	clients   map[string]*clientEntry
	overflow  [overflowBuckets]*rate.Limiter
	lastSweep time.Time
}

type clientEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// NewLimiter returns a Limiter whose buckets all use l.
func NewLimiter(l Limit) *Limiter {
	return &Limiter{
		limit: l, idle: refillTime(l), max: limiterMaxClients, now: time.Now, seed: maphash.MakeSeed(),
		clients: map[string]*clientEntry{}, lastSweep: time.Now(),
	}
}

// refillTime is how long an empty bucket takes to fill up, plus a margin.
func refillTime(l Limit) time.Duration {
	if l.Rate <= 0 {
		return time.Hour // it never refills; keep it long enough to go on refusing
	}
	seconds := float64(l.Burst) / float64(l.Rate)

	return time.Duration(min(seconds, time.Hour.Seconds())*float64(time.Second)) + limiterIdleMargin
}

// Allow takes a token from key's bucket and reports whether there was one.
func (c *Limiter) Allow(key string) bool {
	now := c.now()

	c.mu.Lock()
	defer c.mu.Unlock()

	// Once a minute, and sooner when the table is full, but then at most once per idle time: a sweep walks
	// the whole table under the lock every request needs.
	since := now.Sub(c.lastSweep)
	if since > limiterSweepEvery || (len(c.clients) >= c.max && since > c.idle) {
		for k, e := range c.clients {
			if now.Sub(e.lastSeen) > c.idle {
				delete(c.clients, k)
			}
		}
		c.lastSweep = now
	}

	e, ok := c.clients[key]
	if !ok {
		if len(c.clients) >= c.max {
			return c.shared(key).AllowN(now, 1)
		}
		e = &clientEntry{limiter: rate.NewLimiter(c.limit.Rate, c.limit.Burst)}
		c.clients[key] = e
	}
	e.lastSeen = now

	return e.limiter.AllowN(now, 1)
}

// shared returns the overflow bucket of key. The hash is seeded, so a client cannot choose its bucket.
func (c *Limiter) shared(key string) *rate.Limiter {
	i := maphash.String(c.seed, key) % overflowBuckets
	if c.overflow[i] == nil {
		c.overflow[i] = rate.NewLimiter(c.limit.Rate, c.limit.Burst)
	}

	return c.overflow[i]
}

// RateLimit limits requests per client IP (IPv6 clients by their /64). It keys on the TCP peer address and
// deliberately ignores X-Forwarded-For, which clients can spoof; behind a reverse proxy, put the proxy's
// real-IP handling in front of this (or rate-limit at the proxy).
func RateLimit(limits RateLimits) func(http.Handler) http.Handler {
	all := NewLimiter(limits.All)
	mutations := NewLimiter(limits.Mutations)
	static := NewLimiter(limits.Static)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := clientKey(r)
			var ok bool
			if strings.HasPrefix(r.URL.Path, "/static/") {
				ok = static.Allow(ip)
			} else {
				ok = all.Allow(ip)
				if ok && isMutation(r.Method) {
					ok = mutations.Allow(ip)
				}
			}

			if !ok {
				tooManyRequests(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ipv6LimitBits groups IPv6 clients by their /64: one subscriber usually gets a whole /64, so keying on the
// full address would hand one caller 2^64 buckets.
const ipv6LimitBits = 64

// clientKey is the name of the request's bucket: the peer's IPv4 address, or the /64 of its IPv6 address.
func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host // still a bucket of its own
	}
	addr = addr.Unmap()
	if addr.Is6() {
		// cannot fail: a valid IPv6 address always has 64 leading bits
		if p, err := addr.Prefix(ipv6LimitBits); err == nil {
			return p.String()
		}
	}

	return addr.String()
}

func isMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// tooManyRequests answers htmx requests with an out of band toast (HX-Reswap: none leaves the page as is,
// and the layout allows swapping that error status), and everyone else with plain text.
func tooManyRequests(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", rateLimitRetryAfter)

	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Reswap", "none")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = view.Toast(view.ToastArgs{
			Kind:   view.ToastError,
			Header: "Slow down",
			Body:   "Too many requests, please try again in a moment",
		}).Render(r.Context(), w)
		return
	}

	http.Error(w, "too many requests", http.StatusTooManyRequests)
}
