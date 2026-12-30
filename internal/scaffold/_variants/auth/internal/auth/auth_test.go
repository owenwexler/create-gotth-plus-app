package auth

import (
	"fmt"
	"testing"
	"time"
)

func TestKeyLimiter(t *testing.T) {
	l := NewKeyLimiter(1e9, 2) // practically no refill during the test
	if !l.Allow("Ann@example.com") || !l.Allow(" ann@example.com") {
		t.Fatal("first two attempts denied")
	}
	if l.Allow("ANN@EXAMPLE.COM") {
		t.Error("third attempt allowed, or keys are case-sensitive")
	}
	if !l.Allow("bob@example.com") {
		t.Error("another key is limited too")
	}
}

// The table of keys is capped: past the cap, new keys share a fixed set of buckets.
func TestKeyLimiterIsCapped(t *testing.T) {
	l := NewKeyLimiter(time.Hour, 1)
	l.max = 10
	allowed := 0
	for i := range 5 * overflowKeys {
		if l.Allow(fmt.Sprintf("user%d@example.com", i)) {
			allowed++
		}
	}
	// One attempt for each of the first keys, then one for each shared bucket. Which buckets the keys share is
	// random, and some may stay unused, so count the attempts and don't expect a certain key to be refused.
	most := l.max + overflowKeys
	if got := len(l.keys); got > most {
		t.Errorf("%d keys kept, want at most %d", got, most)
	}
	if allowed > most {
		t.Errorf("%d attempts allowed, want at most %d", allowed, most)
	}
	if l.Allow("user0@example.com") {
		t.Error("a key from before the cap lost its bucket")
	}
}

func TestSafeNext(t *testing.T) {
	for next, want := range map[string]string{
		"":                       "/home",
		"/account":               "/account",
		"/a?b=c#d":               "/a?b=c#d",
		"//evil.example":         "/home",
		`/\evil.example`:         "/home",
		"https://evil.example/x": "/home",
		"javascript:alert(1)":    "/home",
		"account":                "/home",
	} {
		if got := SafeNext(next, "/home"); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", next, got, want)
		}
	}
}
