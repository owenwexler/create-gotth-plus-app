package middleware

import (
	"mime"
	"net/http"
	"strings"

	"github.com/owenwexler/gotth-plus/internal/compress"
)

// Compress compresses responses with brotli or gzip as they are written, whichever the client prefers
// (brotli wins when both are accepted), at the default level for that (compress.LiveLevel). Left alone are
// responses that are already compressed (images, fonts, archives, or anything a handler sent with its own
// Content-Encoding), that have no body, that answer Range requests, or that are smaller than
// compress.MinSize.
func Compress(next http.Handler) http.Handler {
	return CompressLevel(compress.LiveLevel)(next)
}

// CompressLevel is Compress with another brotli level, 0 (fastest) to 11 (smallest).
func CompressLevel(brotliLevel int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Accept-Encoding")

			encoding := compress.Negotiate(r.Header.Get("Accept-Encoding"))
			if encoding == "" || r.Header.Get("Range") != "" || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}

			cw := &compressWriter{ResponseWriter: w, encoding: encoding, level: brotliLevel}
			// not deferred: after a panic (Recover's http.ErrAbortHandler) the response must not be
			// completed as if it were whole
			next.ServeHTTP(cw, r)
			cw.close()
		})
	}
}

// compressWriter holds back the start of the body until there is enough of it to be worth compressing
// (compress.MinSize), the handler flushes, or the response is over.
type compressWriter struct {
	http.ResponseWriter
	encoding string
	level    int

	status     int    // what the handler set; 0 before WriteHeader
	decided    bool   // the headers have been sent, for a compressed or a plain body
	held       []byte // body not sent yet, while undecided
	enc        compress.Writer
	releaseEnc func()
}

func (c *compressWriter) WriteHeader(status int) {
	if c.status != 0 {
		return
	}
	if status >= 100 && status < 200 && status != http.StatusSwitchingProtocols {
		c.ResponseWriter.WriteHeader(status) // informational: the real status is still to come
		return
	}
	c.status = status

	h := c.Header()
	bodyless := status < 200 || status == http.StatusNoContent || status == http.StatusNotModified
	if bodyless || h.Get("Content-Encoding") != "" || !compressible(h.Get("Content-Type")) {
		c.decide(false)
	}
}

func (c *compressWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		// net/http sniffs the type when none is set; do the same so we can decide
		if c.Header().Get("Content-Type") == "" {
			c.Header().Set("Content-Type", http.DetectContentType(p))
		}
		c.WriteHeader(http.StatusOK)
	}
	if !c.decided {
		if len(c.held)+len(p) < compress.MinSize {
			c.held = append(c.held, p...)
			return len(p), nil
		}
		c.decide(true)
		if err := c.sendHeld(); err != nil {
			return 0, err
		}
	}
	if c.enc != nil {
		return c.enc.Write(p)
	}

	return c.ResponseWriter.Write(p)
}

// decide sends the headers, for a compressed body or a plain one.
func (c *compressWriter) decide(compressed bool) {
	c.decided = true
	if compressed {
		h := c.Header()
		h.Set("Content-Encoding", c.encoding)
		h.Del("Content-Length") // length changes once compressed
		h.Del("Accept-Ranges")
		c.enc, c.releaseEnc = compress.NewWriter(c.ResponseWriter, c.encoding, c.level)
	}
	c.ResponseWriter.WriteHeader(c.status)
}

// sendHeld sends the body held back so far, after decide.
func (c *compressWriter) sendHeld() error {
	held := c.held
	c.held = nil
	if len(held) == 0 {
		return nil
	}
	var err error
	if c.enc != nil {
		_, err = c.enc.Write(held)
	} else {
		_, err = c.ResponseWriter.Write(held)
	}

	return err
}

// Flush lets streaming responses (e.g. templ rendering) reach the client early. A streamed response is
// compressed whatever its size so far, since more is coming.
//
// Until something has been written, the headers (Content-Encoding in particular) are not final, and
// flushing would send them without it. templ flushes its buffers when a component finishes, even an empty
// one, so this must be a no-op before the first write.
func (c *compressWriter) Flush() {
	if c.status == 0 || (!c.decided && len(c.held) == 0) {
		return
	}
	if !c.decided {
		c.decide(true)
		_ = c.sendHeld() // a failed write means the client is gone; the next write reports it again
	}
	if c.enc != nil {
		_ = c.enc.Flush() // as above
	}
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (c *compressWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// close ends the response: a body that stayed small is sent as it is.
func (c *compressWriter) close() {
	if c.status != 0 && !c.decided {
		c.decide(false)
		_ = c.sendHeld() // a failed write means the client is gone, and the handler has returned
	}
	if c.enc != nil {
		_ = c.enc.Close() // as above
		c.releaseEnc()
		c.enc = nil
	}
}

func compressible(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}

	switch {
	case strings.HasPrefix(mt, "text/"),
		strings.HasSuffix(mt, "+xml"),
		strings.HasSuffix(mt, "+json"):
		return true
	}

	switch mt {
	case "application/json", "application/javascript", "application/xml", "image/svg+xml":
		return true
	}
	return false
}
