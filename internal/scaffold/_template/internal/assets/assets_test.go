package assets

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
)

var script = strings.Repeat("function greet() { return 'hello' }\n", 200)

// site is a static directory with a public script, small and private files, and a secret beside it.
func site(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "static")
	for name, body := range map[string]string{
		"static/js/app.js": script, "static/js/small.js": "1", "static/font/.gitkeep": "", "static/.secret/a.js": "x",
		"static/input.css": "@import", "static/icon/logo.png": strings.Repeat("png", 1000), "secret.txt": "secret",
	} {
		p := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(base, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func handler(t *testing.T, dir string, o Options) http.Handler {
	t.Helper()
	h, err := New(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	return http.StripPrefix("/static/", h)
}

func get(h http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestCompressedOnceAndRevalidated(t *testing.T) {
	dir := site(t)
	inner, err := New(dir, Options{MaxAge: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	h := http.StripPrefix("/static/", inner)

	etags := map[string]bool{}
	for _, enc := range []string{"", "gzip", "br"} {
		rec := get(h, "/static/js/app.js", map[string]string{"Accept-Encoding": enc})
		if rec.Code != 200 || rec.Header().Get("Content-Encoding") != enc || rec.Header().Get("Cache-Control") != "public, max-age=3600" {
			t.Fatalf("%q: status %d, headers %v", enc, rec.Code, rec.Header())
		}
		var r io.Reader = rec.Body
		switch enc {
		case "gzip":
			if r, err = gzip.NewReader(r); err != nil {
				t.Fatal(err)
			}
		case "br":
			r = brotli.NewReader(r)
		}
		if b, err := io.ReadAll(r); err != nil || string(b) != script {
			t.Errorf("%q: %d bytes, %v", enc, len(b), err)
		}

		etag := rec.Header().Get("Etag")
		if etag == "" || etags[etag] {
			t.Errorf("%q: ETag %q is missing or shared with another encoding", enc, etag)
		}
		etags[etag] = true
		if rec := get(h, "/static/js/app.js", map[string]string{"Accept-Encoding": enc, "If-None-Match": etag}); rec.Code != 304 || rec.Body.Len() != 0 {
			t.Errorf("%q: revalidation gave %d with %d bytes", enc, rec.Code, rec.Body.Len())
		}
	}

	first := inner.copies["br:js/app.js"]
	get(h, "/static/js/app.js", map[string]string{"Accept-Encoding": "br"})
	if inner.copies["br:js/app.js"] != first || len(inner.copies) != 2 {
		t.Error("the file was compressed again")
	}

	// an edited file is served anew, as live reload needs
	if err := os.WriteFile(filepath.Join(dir, "js/app.js"), []byte(strings.Repeat("new", 1000)), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(brotli.NewReader(get(h, "/static/js/app.js", map[string]string{"Accept-Encoding": "br"}).Body))
	if !strings.HasPrefix(string(b), "newnew") {
		t.Errorf("after an edit: %.20q", b)
	}
}

func TestLeftUncompressed(t *testing.T) {
	h := handler(t, site(t), Options{})
	for name, tt := range map[string]struct {
		path, rng string
		status    int
	}{
		"small file": {"/static/js/small.js", "", 200},
		"image":      {"/static/icon/logo.png", "", 200},
		"range":      {"/static/js/app.js", "bytes=0-7", 206},
	} {
		rec := get(h, tt.path, map[string]string{"Accept-Encoding": "br", "Range": tt.rng})
		if rec.Code != tt.status || rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: status %d, headers %v", name, rec.Code, rec.Header())
		}
	}
}

func TestNotPublic(t *testing.T) {
	h := handler(t, site(t), Options{Private: []string{"input.css"}})
	for _, p := range []string{
		"/static/", "/static/js", "/static/js/", "/static/font/.gitkeep", "/static/.secret/a.js", "/static/input.css",
		"/static/nope.js", "/static/link.txt", "/static/%2e%2e/secret.txt", "/static/..%2fsecret.txt", "/static/js/..%2f..%2fsecret.txt",
		"/static//etc/passwd", "/static/js/app.js%00",
	} {
		if rec := get(h, p, nil); rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", p, rec.Code)
		}
	}
}

// Every query string leads to the one address a CDN has a copy of.
func TestQueryStringsAreRedirected(t *testing.T) {
	rec := get(handler(t, site(t), Options{}), "/static/js/app.js?cb=123", nil)
	loc, err := rec.Result().Location()
	if rec.Code != http.StatusPermanentRedirect || err != nil || loc.String() != "app.js" {
		t.Errorf("status %d to %v, %v", rec.Code, loc, err)
	}
}

func TestMissingDirectoryStopsTheStart(t *testing.T) {
	if _, err := New(filepath.Join(t.TempDir(), "static"), Options{}); err == nil {
		t.Error("a missing directory was accepted")
	}
}
