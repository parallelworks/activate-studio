package index

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// What is below a folder that cannot be listed stays in the index while that
// is so, and goes at the next sync once it is seen to be gone, other changes
// synced in between or not.
func TestSweepRemovesWhatWentWhileUnlisted(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder this account cannot list")
	}
	for _, c := range []struct {
		name        string
		gone, stays []string
		change      func(alpha string)
	}{
		{"a folder in it gone", []string{"alpha/in", "alpha/in/deep"}, []string{"alpha", "alpha/kept"},
			func(alpha string) { os.RemoveAll(filepath.Join(alpha, "in")) }},
		{"all of it gone", []string{"alpha", "alpha/in", "alpha/in/deep", "alpha/kept"}, nil,
			func(alpha string) { os.RemoveAll(alpha) }},
		{"nothing gone", nil, []string{"alpha", "alpha/in", "alpha/in/deep", "alpha/kept"}, func(string) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			alpha := filepath.Join(f.kb, "alpha")
			write(t, filepath.Join(alpha, "in", "deep", "a.md"), "a\n")
			write(t, filepath.Join(alpha, "kept", "b.md"), "b\n")
			_, body, _ := f.do("POST", "/api/index/build", nil)
			id, _ := body["id"].(float64)
			if j := f.finished(int(id)); j.State != "done" {
				t.Fatal(*j.Error)
			}
			sync := func() { f.ix.Sweep(context.Background(), func(string) {}) }
			has := func(rel string) bool { return exists(filepath.Join(f.ix.P.GufiIndex, rel, "db.db")) }

			os.Chmod(alpha, 0)
			t.Cleanup(func() { os.Chmod(alpha, 0o755) })
			// Two syncs with a change elsewhere, each of which records what it saw.
			for _, n := range []string{"one.md", "two.md"} {
				write(t, filepath.Join(f.kb, n), n)
				sync()
				for _, rel := range []string{"alpha", "alpha/in", "alpha/in/deep", "alpha/kept"} {
					if !has(rel) {
						t.Fatalf("%s left the index while alpha could not be listed", rel)
					}
				}
			}
			os.Chmod(alpha, 0o755)
			c.change(alpha)
			sync()
			for _, rel := range c.gone {
				if has(rel) {
					t.Errorf("%s is gone and still in the index", rel)
				}
			}
			for _, rel := range c.stays {
				if !has(rel) {
					t.Errorf("%s is not in the index", rel)
				}
			}
			state, _ := f.ix.loadSweepState()
			for _, rel := range c.gone {
				if _, ok := state.m[rel]; ok {
					t.Errorf("%s is still in the sync's record", rel)
				}
			}
		})
	}
}
