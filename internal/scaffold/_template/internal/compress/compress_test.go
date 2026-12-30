package compress

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
)

func TestNegotiate(t *testing.T) {
	for header, want := range map[string]string{
		"":                       "",
		"identity":               "",
		"gzip, deflate, br":      Brotli,
		"gzip":                   Gzip,
		"BR;q=0.5, gzip;q=1":     Brotli,
		"br;q=0, gzip":           Gzip,
		"br; q=0.000, gzip; q=0": "",
	} {
		if got := Negotiate(header); got != want {
			t.Errorf("Negotiate(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestBytesRoundTrip(t *testing.T) {
	body := []byte(strings.Repeat("Hello Gopher ", 500))
	// twice, so the second run uses a writer from the pool
	for range 2 {
		for _, enc := range []string{"", Gzip, Brotli} {
			got, err := Bytes(enc, body)
			if err != nil {
				t.Fatal(err)
			}
			var r io.Reader = bytes.NewReader(got)
			switch enc {
			case Gzip:
				if r, err = gzip.NewReader(r); err != nil {
					t.Fatal(err)
				}
			case Brotli:
				r = brotli.NewReader(r)
			}
			if back, err := io.ReadAll(r); err != nil || !bytes.Equal(back, body) {
				t.Errorf("%q: %d bytes back, %v", enc, len(back), err)
			}
			if enc != "" && len(got) >= len(body) {
				t.Errorf("%q: %d bytes, not smaller than %d", enc, len(got), len(body))
			}
		}
	}
	if _, err := Bytes("zstd", body); err == nil {
		t.Error("an unknown encoding was accepted")
	}
}
