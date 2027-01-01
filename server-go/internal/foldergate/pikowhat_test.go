package foldergate

import (
	"strings"
	"testing"
)

// TestPikosRefusalSaysPiko: while the shared library follows its folders'
// permissions, what piko's routes refuse names piko, as the person knows
// it, not pw code.
func TestPikosRefusalSaysPiko(t *testing.T) {
	n := 0
	for key, r := range Routes {
		if !strings.Contains(key, "/api/chat/pwcode/") || r.What == "" {
			continue
		}
		n++
		if got := sprintf(notYet, r.What); !strings.Contains(got, ": piko does not read it as you yet.") {
			t.Errorf("%s: %q", key, got)
		}
	}
	if n == 0 {
		t.Fatal("no piko route")
	}
}
