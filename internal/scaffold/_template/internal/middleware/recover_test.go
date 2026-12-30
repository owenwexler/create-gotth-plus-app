package middleware

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"

	"github.com/owenwexler/gotth-plus/internal/requestid"
)

// captureLogs sends the default logger to a buffer for the rest of the test, with request IDs.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(requestid.NewLogHandler(slog.NewTextHandler(&buf, nil))))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// webChain is the order the app uses: request ID, headers, compression, recovery.
func webChain(h http.HandlerFunc) http.Handler {
	return requestid.Middleware(SecurityHeaders(true)(Compress(Recover(h))))
}

func TestRecoverSendsAGenericError(t *testing.T) {
	for name, hx := range map[string]bool{"page": false, "htmx": true} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			h := webChain(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "5")
				w.Header().Set("Set-Cookie", "half=done")
				w.(http.Flusher).Flush() // as templ does before anything is written
				panic("secret detail")
			})
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Accept-Encoding", "gzip, br")
			if hx {
				req.Header.Set("HX-Request", "true")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != 500 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("status %d, headers %v", rec.Code, rec.Header())
			}
			for _, k := range []string{"X-Request-Id", "Content-Security-Policy", "Vary"} {
				if rec.Header().Get(k) == "" {
					t.Errorf("missing %s", k)
				}
			}
			if rec.Header().Get("Content-Length") != "" || rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("headers of the response that never was: %v", rec.Header())
			}
			var r io.Reader = rec.Body
			if rec.Header().Get("Content-Encoding") == "br" {
				r = brotli.NewReader(r)
			}
			body, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			if got := rec.Header().Get("HX-Reswap") == "none" && strings.Contains(string(body), "toasts"); got != hx {
				t.Errorf("toast = %t, want %t: %s", got, hx, body)
			}
			if strings.Contains(string(body), "secret") {
				t.Error("the response shows the panic")
			}
			if n := strings.Count(logs.String(), "handler panicked"); n != 1 || !strings.Contains(logs.String(), "secret detail") || !strings.Contains(logs.String(), "request_id=") {
				t.Errorf("logged %d times:\n%s", n, logs)
			}
		})
	}
}

// Once part of the response is out, nothing may be added to it: the client must see a broken response, not
// a page with an error page behind it. This needs a real connection.
func TestRecoverAfterTheResponseStarted(t *testing.T) {
	captureLogs(t)
	for name, encoding := range map[string]string{"plain": "", "compressed": "gzip"} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(webChain(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				io.WriteString(w, strings.Repeat("hello ", 1000))
				w.(http.Flusher).Flush()
				panic("boom")
			}))
			defer srv.Close()
			req, _ := http.NewRequest("GET", srv.URL, nil)
			req.Header.Set("Accept-Encoding", encoding)
			resp, err := (&http.Transport{DisableCompression: true}).RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 || err == nil {
				t.Errorf("status %d, read error %v; want a response that ends in an error", resp.StatusCode, err)
			}
			if strings.Contains(string(body), "Try Again") {
				t.Error("an error page was added to the response")
			}
		})
	}
}

func TestRecoverPassesOnAbortHandler(t *testing.T) {
	logs := captureLogs(t)
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Errorf("recovered %v, want http.ErrAbortHandler", v)
		}
		if logs.Len() != 0 {
			t.Errorf("a deliberate abort was logged: %s", logs)
		}
	}()
	Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}
