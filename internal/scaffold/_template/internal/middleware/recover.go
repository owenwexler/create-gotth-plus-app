package middleware

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/owenwexler/gotth-plus/internal/logsafe"
	"github.com/owenwexler/gotth-plus/internal/view"
)

// Recover turns a panic in a handler into a generic 500, the same page or toast any other failure gives,
// instead of the dropped connection net/http would leave. The panic and its stack go to the log, once and
// with the request ID; the client sees neither. When the response has already started, a second one cannot
// be sent: the connection is aborted, so the client can tell the response is not whole.
// http.ErrAbortHandler, net/http's deliberate "abort this response", is passed on and not logged.
//
// Put it inside Compress, so the error page is compressed like any other response.
func Recover(next http.Handler) http.Handler { return RecoverWith(serverError)(next) }

// RecoverWith is Recover with another answer: respond writes the 500. The headers the handler had set are
// gone by then, and those set by the middleware around it are kept.
func RecoverWith(respond http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler { return recoverWith(respond, next) }
}

func recoverWith(respond http.HandlerFunc, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &startedWriter{ResponseWriter: w}
		before := w.Header().Clone()
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			slog.ErrorContext(r.Context(), "handler panicked", "method", r.Method, "path", logsafe.Clip(r.URL.Path),
				"panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			if sw.started {
				panic(http.ErrAbortHandler)
			}

			// drop what the handler had set for the response it never sent (a type, a length, a cookie),
			// and keep what the middleware around it set
			clear(w.Header())
			for k, vs := range before {
				w.Header()[k] = vs
			}
			respond(w, r)
		}()

		next.ServeHTTP(sw, r)
	})
}

// serverError sends the generic 500: a toast for htmx, which leaves the page as it is, and otherwise the
// error page. Neither may be stored by a cache.
func serverError(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Reswap", "none")
		w.WriteHeader(http.StatusInternalServerError)
		_ = view.Toast(view.ToastArgs{ // the client may have gone away; there is no one left to tell
			Kind: view.ToastError, Header: "Something went wrong", Body: "Please try again",
		}).Render(r.Context(), w)
		return
	}
	w.WriteHeader(http.StatusInternalServerError)
	_ = view.ErrorPage().Render(r.Context(), w) // as above
}

// startedWriter notes whether anything of the response has been sent.
type startedWriter struct {
	http.ResponseWriter
	started bool
}

func (s *startedWriter) WriteHeader(status int) {
	if status >= 200 || status == http.StatusSwitchingProtocols {
		s.started = true
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *startedWriter) Write(p []byte) (int, error) {
	s.started = true
	return s.ResponseWriter.Write(p)
}

// Flush implements http.Flusher, which templ looks for. Flushing before the first write sends nothing
// through Compress, so it does not count as started there; without Compress it sends the headers.
func (s *startedWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		if _, held := s.ResponseWriter.(*compressWriter); !held {
			s.started = true
		}
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *startedWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
