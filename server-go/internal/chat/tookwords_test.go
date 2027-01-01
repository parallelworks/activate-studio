package chat

import (
	"testing"
	"time"
)

func TestTookWords(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "", 400 * time.Millisecond: "", 700 * time.Millisecond: " in 1s", 12300 * time.Millisecond: " in 12s", 95 * time.Second: " in 95s"} {
		if got := tookWords(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}
