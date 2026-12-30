package logsafe

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClip(t *testing.T) {
	long := strings.Repeat("a", 900_000)
	for name, tt := range map[string]struct{ in, want string }{
		"empty":            {"", ""},
		"short":            {"/tasks/42", "/tasks/42"},
		"at the limit":     {long[:MaxLength], long[:MaxLength]},
		"over the limit":   {long, long[:MaxLength] + "..."},
		"no split letters": {long[:MaxLength-1] + "éé", long[:MaxLength-1] + "..."},
	} {
		got := Clip(tt.in)
		if got != tt.want || !utf8.ValidString(got) {
			t.Errorf("%s: %d bytes %.20q, want %d bytes", name, len(got), got, len(tt.want))
		}
	}
}
