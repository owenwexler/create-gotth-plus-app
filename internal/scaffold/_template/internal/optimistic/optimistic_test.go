package optimistic

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFlip(t *testing.T) {
	for _, on := range []bool{true, false} {
		var got map[string]any
		if err := json.Unmarshal([]byte(Flip("liked", on)), &got); err != nil {
			t.Fatal(err)
		}
		now, next := "false", "true"
		if on {
			now, next = next, now
		}
		// app.js reads revert to roll back; the extension reads the rest
		if !reflect.DeepEqual(got["values"], map[string]any{"data-liked": next}) || !reflect.DeepEqual(got["revert"], map[string]any{"data-liked": now}) {
			t.Errorf("Flip(%v) = %v", on, got)
		}
	}
}

// The deprecated name keeps working until it is removed.
func TestOptimisticFlipIsFlip(t *testing.T) {
	for _, on := range []bool{true, false} {
		if got, want := OptimisticFlip("liked", on), Flip("liked", on); got != want {
			t.Errorf("OptimisticFlip(%v) = %s, want %s", on, got, want)
		}
	}
}
