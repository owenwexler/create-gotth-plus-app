package middleware

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

func TestSecurityHeaders(t *testing.T) {
	for _, hsts := range []bool{false, true} {
		rec := httptest.NewRecorder()
		SecurityHeaders(hsts)(ok).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))

		for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "Permissions-Policy", "Cross-Origin-Opener-Policy"} {
			if rec.Header().Get(h) == "" {
				t.Errorf("hsts=%v: missing %s", hsts, h)
			}
		}
		if got := rec.Header().Get("Strict-Transport-Security") != ""; got != hsts {
			t.Errorf("HSTS present = %v, want %v", got, hsts)
		}
	}
}

func TestMaxBodyBytes(t *testing.T) {
	read := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, "too big", http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	h := MaxBodyBytes(10)(read)

	for _, tt := range []struct {
		body string
		want int
	}{{"0123456789", 200}, {"0123456789A", 413}} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/", strings.NewReader(tt.body)))
		if rec.Code != tt.want {
			t.Errorf("%d-byte body: status %d, want %d", len(tt.body), rec.Code, tt.want)
		}
	}

	// chunked bodies have no Content-Length, so the reader limit must catch them
	req := httptest.NewRequest("POST", "/", strings.NewReader("0123456789A"))
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Errorf("unknown-length body: status %d, want 413", rec.Code)
	}
}

func TestRateLimit(t *testing.T) {
	h := RateLimit(RateLimits{
		All:       Limit{Rate: 0.001, Burst: 5},
		Mutations: Limit{Rate: 0.001, Burst: 2},
		Static:    Limit{Rate: 0.001, Burst: 10},
	})(ok)

	do := func(method, path, addr string, hx bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = addr
		if hx {
			req.Header.Set("HX-Request", "true")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// mutations hit their own, smaller bucket
	for i, want := range []int{200, 200, 429} {
		if got := do("POST", "/hello", "1.1.1.1:1000", false).Code; got != want {
			t.Fatalf("mutation %d: status %d, want %d", i, got, want)
		}
	}

	// a different IP is unaffected; the port doesn't matter for the same IP
	if got := do("GET", "/", "2.2.2.2:1000", false).Code; got != 200 {
		t.Fatalf("other IP: %d", got)
	}
	if got := do("POST", "/hello", "1.1.1.1:2000", false).Code; got != 429 {
		t.Fatalf("same IP, new port should share the bucket: %d", got)
	}

	// an IPv6 client can use any address of its /64, so the /64 is one client
	for i, tt := range []struct {
		addr string
		want int
	}{
		{"[2001:db8:1:2::a]:1", 200}, {"[2001:db8:1:2::b]:1", 200}, {"[2001:db8:1:2:ffff::c]:1", 429}, {"[2001:db8:1:3::a]:1", 200},
	} {
		if got := do("POST", "/hello", tt.addr, false).Code; got != tt.want {
			t.Fatalf("IPv6 request %d from %s: status %d, want %d", i, tt.addr, got, tt.want)
		}
	}

	// static files have a bucket of their own (burst 10): neither one uses up the other
	for i, want := range []int{200, 200, 200, 200, 200, 200, 200, 200, 200, 200, 429} {
		if got := do("GET", "/static/js/htmx.min.js", "3.3.3.3:1", false).Code; got != want {
			t.Fatalf("static request %d: %d, want %d", i, got, want)
		}
	}
	if got := do("GET", "/", "3.3.3.3:1", false).Code; got != 200 {
		t.Fatalf("static files used up the bucket for pages: %d", got)
	}

	// the general bucket (burst 5) runs out, and htmx gets a toast it can swap
	var rec *httptest.ResponseRecorder
	for i := 0; i < 6; i++ {
		rec = do("GET", "/", "4.4.4.4:1", true)
	}
	if rec.Code != 429 || rec.Header().Get("HX-Reswap") != "none" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("htmx 429: code=%d headers=%v", rec.Code, rec.Header())
	}
	if !strings.Contains(rec.Body.String(), "toasts") {
		t.Errorf("expected an out of band toast, got %q", rec.Body.String())
	}
}

// The table of clients is bounded: idle clients go as soon as their bucket has refilled, and past the cap
// new clients share buckets instead of each getting a fresh burst.
func TestLimiterTableIsBounded(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(Limit{Rate: 20, Burst: 60})
	l.now, l.lastSweep, l.max = func() time.Time { return now }, now, 5000

	for range 60 {
		l.Allow("regular")
	}
	allowed := 0
	for i := range 200_000 {
		if l.Allow(fmt.Sprint("flood-", i)) {
			allowed++
		}
	}
	if len(l.clients) > l.max {
		t.Errorf("%d clients in the table, cap %d", len(l.clients), l.max)
	}
	// a fresh bucket for the first ones, then one burst for each shared bucket
	if most := l.max + overflowBuckets*60; allowed > most {
		t.Errorf("%d requests from new addresses were allowed, want at most %d", allowed, most)
	}
	if l.Allow("regular") {
		t.Error("a client lost its empty bucket to the flood")
	}

	// 60 tokens at 20 a second are back in three seconds; the flood's buckets are dropped after that
	now = now.Add(5 * time.Second)
	if !l.Allow("newcomer") || len(l.clients) != 1 {
		t.Errorf("%d clients left after the buckets refilled, want only the newcomer", len(l.clients))
	}
}

func TestLimiterThatNeverRefillsKeepsRefusing(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(Limit{Rate: 0, Burst: 1})
	l.now, l.lastSweep = func() time.Time { return now }, now
	l.Allow("a")
	now = now.Add(10 * time.Minute)
	if l.Allow("a") {
		t.Error("a bucket that never refills was dropped and started anew")
	}
}

func TestAllowedHosts(t *testing.T) {
	get := func(h http.Handler, host, path string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	h := AllowedHosts([]string{"example.com", "WWW.example.com"}, "/healthz")(ok)
	for host, want := range map[string]int{
		"example.com": 200, "Example.com:443": 200, "example.com.": 200, "www.example.com": 200,
		"evil.example": 421, "example.com.evil.example": 421, "203.0.113.7": 421, "": 421,
	} {
		if got := get(h, host, "/"); got != want {
			t.Errorf("Host %q: %d, want %d", host, got, want)
		}
	}
	if got := get(h, "127.0.0.1:8080", "/healthz"); got != 200 {
		t.Errorf("a health probe by address: %d", got)
	}
	if got := get(AllowedHosts(nil)(ok), "anything", "/"); got != 200 {
		t.Errorf("no list: %d, want every host allowed", got)
	}
}
