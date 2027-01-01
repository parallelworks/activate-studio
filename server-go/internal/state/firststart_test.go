package state

import (
	"os"
	"path/filepath"
	"testing"
)

// A data folder's first start is one with neither the state marker nor
// settings.json: either mark, or both, is a folder used before.
func TestFirstStartNeedsNeitherMark(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		want  bool
	}{
		{"no folder yet", nil, true},
		{"an empty folder", []string{}, true},
		{"the marker", []string{MarkerName}, false},
		{"settings.json", []string{"settings.json"}, false},
		{"both", []string{MarkerName, "settings.json"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := filepath.Join(t.TempDir(), "index")
			if c.files != nil {
				if err := os.MkdirAll(base, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range c.files {
				if err := os.WriteFile(filepath.Join(base, f), []byte("{}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := (Dir{Base: base}).FirstStart(); got != c.want {
				t.Fatalf("FirstStart = %v, want %v", got, c.want)
			}
		})
	}
}
