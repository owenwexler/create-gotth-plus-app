// Package compress is the app's HTTP content coding: which encoding a client accepts, and pooled Brotli
// and gzip writers. The middleware compresses responses as they are written; code that keeps finished
// bytes (static files, cached API responses) compresses them once with Bytes and sends them as they are.
package compress

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
)

// The content codings the app writes, as they appear in Content-Encoding.
const (
	Brotli = "br"
	Gzip   = "gzip"
)

// Brotli levels. The default of the library, 11, is far too slow while a client waits.
const (
	// LiveLevel is for a response compressed as it is sent. Level 5 was measured at 46% of the
	// CPU time of a cached 19 KB response; level 1 is about four times cheaper for responses about a fifth
	// larger, and its writers need far less memory.
	LiveLevel = 1
	// StoredLevel is for bytes that are compressed once and sent many times.
	StoredLevel = 6
)

// MinSize is the smallest body worth compressing: below it the saving is a few bytes and still costs CPU.
const MinSize = 1024

// Writer is a reusable compressing writer.
type Writer interface {
	io.WriteCloser
	Flush() error
	Reset(io.Writer)
}

var gzipPool = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

// one pool per level: Reset keeps a writer's level
var brotliPools = map[int]*sync.Pool{LiveLevel: brotliPool(LiveLevel), StoredLevel: brotliPool(StoredLevel)}

func brotliPool(level int) *sync.Pool {
	return &sync.Pool{New: func() any { return brotli.NewWriterLevel(io.Discard, level) }}
}

// NewWriter returns a pooled writer of encoding (Brotli at level, or Gzip) to w. Call release after Close.
func NewWriter(w io.Writer, encoding string, level int) (cw Writer, release func()) {
	pool := &gzipPool
	if encoding == Brotli {
		if pool = brotliPools[level]; pool == nil {
			// another level works, it only is not pooled
			return brotli.NewWriterLevel(w, level), func() {}
		}
	}
	cw = pool.Get().(Writer)
	cw.Reset(w)

	return cw, func() {
		cw.Reset(io.Discard) // do not keep the response alive from the pool
		pool.Put(cw)
	}
}

// Bytes compresses body at StoredLevel, for bytes that are kept and sent many times. An empty encoding
// returns body itself.
func Bytes(encoding string, body []byte) ([]byte, error) {
	switch encoding {
	case "":
		return body, nil
	case Brotli, Gzip:
	default:
		return nil, fmt.Errorf("compress: unknown encoding %q", encoding)
	}

	var buf bytes.Buffer
	w, release := NewWriter(&buf, encoding, StoredLevel)
	defer release()
	if _, err := w.Write(body); err != nil {
		return nil, fmt.Errorf("compress %s: %w", encoding, err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("compress %s: %w", encoding, err)
	}

	return buf.Bytes(), nil
}

// Negotiate returns the encoding to answer an Accept-Encoding header with: Brotli, Gzip or "" for none.
// Brotli wins when both are accepted.
func Negotiate(header string) string {
	var br, gz bool

	for part := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if refused(params) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case Brotli:
			br = true
		case Gzip:
			gz = true
		}
	}

	switch {
	case br:
		return Brotli
	case gz:
		return Gzip
	}

	return ""
}

// refused reports whether an encoding's parameters hold a quality of zero, which means "not acceptable".
func refused(params string) bool {
	name, value, ok := strings.Cut(strings.ReplaceAll(params, " ", ""), "=")
	if !ok || !strings.EqualFold(name, "q") {
		return false
	}
	q, err := strconv.ParseFloat(value, 64)

	return err == nil && q == 0
}
