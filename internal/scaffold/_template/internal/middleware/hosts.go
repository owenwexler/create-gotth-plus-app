package middleware

import (
	"net"
	"net/http"
	"strings"
)

// AllowedHosts answers 421 to a request whose Host is not one of hosts (names without a port, in any
// case). An empty list allows every host. exempt names the paths a probe calls by address, such as
// /healthz.
//
// It is one layer against a request that reaches the server by another route than the app's own hostname:
// through somebody else's zone at a shared proxy, whose addresses the firewall lets in. It is not enough
// alone, because a client can send any Host it likes.
func AllowedHosts(hosts []string, exempt ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		allowed[strings.ToLower(h)] = true
	}
	skip := make(map[string]bool, len(exempt))
	for _, p := range exempt {
		skip[p] = true
	}

	return func(next http.Handler) http.Handler {
		if len(allowed) == 0 {
			return next
		}

		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := r.Host
			if h, _, err := net.SplitHostPort(host); err == nil {
				host = h
			}
			if !allowed[strings.ToLower(strings.TrimSuffix(host, "."))] && !skip[r.URL.Path] {
				http.Error(w, http.StatusText(http.StatusMisdirectedRequest), http.StatusMisdirectedRequest)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
