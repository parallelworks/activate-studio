package extensions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A starter file deleted stays deleted when the ledger of what was seeded
// cannot be read: one that cannot be read seeds nothing and is not written
// over; one empty or not JSON is kept aside and written again with every
// starter file, none copied.
func TestADeletedStarterFileStaysDeletedWithALedgerNotRead(t *testing.T) {
	for what, bad := range map[string]func(file string){
		"not readable": func(file string) { os.Chmod(file, 0) },
		"not JSON":     func(file string) { os.WriteFile(file, []byte(`["a.md",`), 0o644) },
		"empty":        func(file string) { os.WriteFile(file, nil, 0o644) },
	} {
		base := t.TempDir()
		s := New(base, t.TempDir(), t.TempDir())
		for _, f := range []string{"a.md", "b/c.md"} {
			os.MkdirAll(filepath.Dir(filepath.Join(s.Starter, f)), 0o755)
			os.WriteFile(filepath.Join(s.Starter, f), []byte(f), 0o644)
		}
		s.Seed(nil)
		ledger := filepath.Join(s.Ext, ".seeded.json")
		os.Remove(filepath.Join(s.Ext, "a.md"))
		s.Seed(nil)
		if _, err := os.Stat(filepath.Join(s.Ext, "a.md")); err == nil {
			t.Fatalf("%s: came back with a good ledger", what)
		}

		bad(ledger)
		t.Cleanup(func() { os.Chmod(ledger, 0o644) })
		if what == "not readable" {
			if _, err := os.ReadFile(ledger); err == nil {
				t.Skip("this account reads a file of mode 0")
			}
		}
		before, _ := os.Stat(ledger)
		os.WriteFile(filepath.Join(s.Starter, "d.md"), []byte("d"), 0o644)
		s.Seed(nil)
		if _, err := os.Stat(filepath.Join(s.Ext, "a.md")); err == nil {
			t.Errorf("%s: a deleted starter file came back", what)
		}
		if _, err := os.Stat(filepath.Join(s.Ext, "d.md")); err == nil {
			t.Errorf("%s: a starter file was added", what)
		}
		aside, _ := filepath.Glob(filepath.Join(base, unread.Dir, "*"))
		switch what {
		case "not readable":
			now, _ := os.Stat(ledger)
			if now.Mode() != before.Mode() || now.ModTime() != before.ModTime() || len(aside) != 0 {
				t.Errorf("%s: written over, or moved: %v", what, aside)
			}
			held := false
			for _, h := range unread.HeldFiles() {
				held = held || h.File == ledger
			}
			if !held {
				t.Errorf("%s: not on the Notices page", what)
			}
			os.Chmod(ledger, 0o644)
		default:
			if (what == "not JSON") != (len(aside) == 1) {
				t.Errorf("%s: kept aside %v", what, aside)
			}
			var got []string
			b, _ := os.ReadFile(ledger)
			json.Unmarshal(b, &got)
			if !slices.Equal(got, []string{"a.md", "b/c.md", "d.md"}) {
				t.Errorf("%s: ledger %q", what, b)
			}
		}
		// Readable again, a file added since is seeded, a deleted one not.
		os.WriteFile(filepath.Join(s.Starter, "e.md"), []byte("e"), 0o644)
		s.Seed(nil)
		_, errA := os.Stat(filepath.Join(s.Ext, "a.md"))
		_, errE := os.Stat(filepath.Join(s.Ext, "e.md"))
		if errA == nil || errE != nil {
			t.Errorf("%s: after: a %v, e %v", what, errA, errE)
		}
	}
}
