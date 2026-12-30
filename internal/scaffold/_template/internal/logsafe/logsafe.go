// Package logsafe shortens text that came from a request before it is logged. slog already escapes line
// breaks and quotes; what it does not do is stop a caller from sending a very long path or header and
// having all of it written to the log, once per request.
package logsafe

import (
	"strings"
	"unicode/utf8"
)

// MaxLength is the most bytes of one request value a log line holds.
const MaxLength = 200

// Clip returns s, cut to MaxLength bytes with "..." after it when it is longer. Use it on every value a
// client chooses (a path, a header, a path parameter) before logging it.
func Clip(s string) string {
	if len(s) <= MaxLength {
		return s
	}
	cut := MaxLength
	for cut > MaxLength-utf8.UTFMax && !utf8.RuneStart(s[cut]) {
		cut-- // do not split a character
	}

	// cloned, so a log handler that keeps the line does not keep a megabyte of header alive with it
	return strings.Clone(s[:cut]) + "..."
}
