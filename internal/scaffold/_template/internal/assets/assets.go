// Package assets serves the files under static/: compressed once and kept, with an ETag and a
// Cache-Control header, and never a file that is not meant to be public.
package assets

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/owenwexler/gotth-plus/internal/compress"
	"github.com/owenwexler/gotth-plus/internal/logsafe"
)

// maxStored is the largest file whose compressed copy is kept in memory. Larger ones are left to the
// compression middleware.
const maxStored = 4 << 20

// compressedTypes are the extensions worth compressing; images and fonts already are.
var compressedTypes = []string{".css", ".js", ".mjs", ".svg", ".json", ".txt", ".xml", ".html", ".webmanifest", ".map"}

// Options configure New.
type Options struct {
	// MaxAge is how long browsers and shared caches may use a file without asking again. File names carry
	// no fingerprint, so keep it short enough to wait out after a deploy. Zero makes them ask every time,
	// which costs a 304: right for development.
	MaxAge time.Duration
	// Private names files, relative to the directory, that are answered 404, such as build inputs.
	Private []string
}

// Handler serves one directory. Make it with New.
type Handler struct {
	root         *os.Root
	cacheControl string
	private      []string

	mu     sync.Mutex
	copies map[string]*compressedCopy // by file name and encoding
}

// compressedCopy is a file compressed once. once makes requests that arrive together share the work.
type compressedCopy struct {
	modified time.Time
	size     int64
	once     sync.Once
	body     []byte
	err      error
}

// New returns a Handler for the files in dir. The directory is opened here, so it is the one under the
// working directory at start-up whatever happens later, a missing one stops the start, and nothing
// outside it (through a symbolic link, say) can be served. Serve it under http.StripPrefix.
func New(dir string, o Options) (*Handler, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("static files: %w", err)
	}
	cacheControl := "no-cache"
	if o.MaxAge > 0 {
		cacheControl = "public, max-age=" + strconv.Itoa(int(o.MaxAge.Seconds()))
	}

	return &Handler{root: root, cacheControl: cacheControl, private: o.Private, copies: map[string]*compressedCopy{}}, nil
}

// ServeHTTP implements http.Handler for a path relative to the directory.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if !h.public(name) {
		http.NotFound(w, r)
		return
	}
	// A query string changes nothing about a file, but a CDN keeps one copy per URL, so an endless supply of
	// them would all reach this server. Every one is sent to the same address instead.
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		w.Header().Set("Cache-Control", h.cacheControl)
		// relative to the request's own URL, because the prefix has been stripped from this one
		w.Header().Set("Location", (&url.URL{Path: path.Base(name)}).String())
		w.WriteHeader(http.StatusPermanentRedirect)
		return
	}

	f, err := h.root.Open(name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.WarnContext(r.Context(), "static file not served", "file", logsafe.Clip(name), "err", err)
		}
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() { // no directory listings
		http.NotFound(w, r)
		return
	}

	var body io.ReadSeeker = f
	etag := strconv.FormatInt(info.ModTime().UnixNano(), 36) + "-" + strconv.FormatInt(info.Size(), 36)
	if slices.Contains(compressedTypes, path.Ext(name)) && info.Size() >= compress.MinSize && info.Size() <= maxStored {
		// a range is a range of the file, so it is answered from the file
		if encoding := compress.Negotiate(r.Header.Get("Accept-Encoding")); encoding != "" && r.Header.Get("Range") == "" {
			b, err := h.compressed(name, encoding, info, f)
			if err != nil {
				slog.ErrorContext(r.Context(), "static file", "file", name, "err", err)
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			body = bytes.NewReader(b)
			etag += "-" + encoding
			w.Header().Set("Content-Encoding", encoding)
			w.Header().Set("Content-Length", strconv.Itoa(len(b))) // ServeContent leaves it out for an encoded body
		}
	}
	w.Header().Set("Etag", `"`+etag+`"`)
	w.Header().Set("Cache-Control", h.cacheControl)
	http.ServeContent(w, r, name, info.ModTime(), body)
}

// public reports whether name may be served: a clean path with no part that starts with a dot (.gitkeep,
// .DS_Store, an editor's swap file), and not a private file.
func (h *Handler) public(name string) bool {
	if !fs.ValidPath(name) || name == "." || slices.Contains(h.private, name) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}

	return true
}

// compressed returns f compressed, from the copy kept in memory when the file has not changed since.
func (h *Handler) compressed(name, encoding string, info fs.FileInfo, f io.Reader) ([]byte, error) {
	key := encoding + ":" + name
	h.mu.Lock()
	c := h.copies[key]
	if c == nil || !c.modified.Equal(info.ModTime()) || c.size != info.Size() {
		c = &compressedCopy{modified: info.ModTime(), size: info.Size()}
		h.copies[key] = c
	}
	h.mu.Unlock()

	c.once.Do(func() {
		var b []byte
		if b, c.err = io.ReadAll(io.LimitReader(f, maxStored+1)); c.err == nil {
			c.body, c.err = compress.Bytes(encoding, b)
		}
	})
	if c.err != nil {
		h.mu.Lock()
		if h.copies[key] == c {
			delete(h.copies, key) // try again next time
		}
		h.mu.Unlock()
	}

	return c.body, c.err
}
