package kb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Labels kept in the overlay, on a filesystem that refuses user xattrs:
// they survive a host rebuild that changes the device id, a file that is
// really gone is pruned after a backup, labels from the index fill only
// what the overlay lacks, and an entry whose path now holds another file
// is not shown there.
func TestOverlayAcrossAHostRebuild(t *testing.T) {
	kbDir, ix := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(kbDir, "a.md"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(kbDir, "b.md"), []byte("b"), 0o644)
	roots := Roots{KBRoot: kbDir, IndexBase: ix}
	file := filepath.Join(ix, "tags-overlay.json")
	labels := func(o *Overlay, rel string) []string {
		tags, _ := o.Get(rel)
		return tags
	}
	prune := func(o *Overlay, seen map[string]bool) int {
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.pruneLocked(seen)
	}
	keys := func() []string {
		var f overlayFile
		b, _ := os.ReadFile(file)
		json.Unmarshal(b, &f)
		var out []string
		for k := range f.Entries {
			out = append(out, k)
		}
		return out
	}

	o := &Overlay{Roots: roots}
	o.Set("a.md", []string{"dataset"})
	o.Set("b.md", []string{"validated"})
	// A rebuilt host: the same inodes and creation times, a new device id.
	var raw map[string]json.RawMessage
	b, _ := os.ReadFile(file)
	json.Unmarshal(b, &raw)
	var entries map[string]json.RawMessage
	json.Unmarshal(raw["entries"], &entries)
	foreign := map[string]json.RawMessage{}
	for k, e := range entries {
		foreign["999999."+InodeOf(k)] = e
	}
	raw["entries"], _ = json.Marshal(foreign)
	b, _ = json.Marshal(raw)
	os.WriteFile(file, b, 0o644)

	fresh := &Overlay{Roots: roots}
	if n := prune(fresh, map[string]bool{}); n != 0 {
		t.Errorf("%d dropped while every file is there", n)
	}
	if !slices.Equal(labels(fresh, "a.md"), []string{"dataset"}) || !slices.Equal(labels(fresh, "b.md"), []string{"validated"}) {
		t.Errorf("labels after the rebuild: %q %q", labels(fresh, "a.md"), labels(fresh, "b.md"))
	}
	if slices.ContainsFunc(keys(), func(k string) bool { return strings.HasPrefix(k, "999999.") }) {
		t.Errorf("not re-keyed to the live device id: %q", keys())
	}

	// A file that is really gone is pruned, and the store is backed up first.
	os.Remove(filepath.Join(kbDir, "b.md"))
	a, _ := Identify(filepath.Join(kbDir, "a.md"))
	if n := prune(fresh, map[string]bool{a.Key: true}); n != 1 {
		t.Errorf("%d dropped, want 1", n)
	}
	if !slices.Equal(labels(fresh, "a.md"), []string{"dataset"}) {
		t.Errorf("a.md after the prune: %q", labels(fresh, "a.md"))
	}
	if _, err := os.Stat(file + ".bak"); err != nil {
		t.Error("no backup before the removal")
	}

	// Labels from the index fill an empty entry and never overwrite one.
	if fresh.Adopt("a.md", []string{"other"}) {
		t.Error("a labeled file took the index's labels")
	}
	os.WriteFile(filepath.Join(kbDir, "c.md"), []byte("c"), 0o644)
	if !fresh.Adopt("c.md", []string{"research"}) || !slices.Equal(labels(fresh, "c.md"), []string{"research"}) {
		t.Errorf("c.md: %q", labels(fresh, "c.md"))
	}

	// The same name, another folder: its entry is not shown there.
	atPath := func(rel string) [][]string {
		var out [][]string
		for _, e := range fresh.AtPath() {
			if e.Path == rel {
				out = append(out, e.Tags)
			}
		}
		return out
	}
	papers := filepath.Join(kbDir, "papers")
	os.Mkdir(papers, 0o755)
	fresh.Set("papers", []string{"paper"})
	if got := atPath("papers"); len(got) != 1 || !slices.Equal(got[0], []string{"paper"}) {
		t.Errorf("papers: %q", got)
	}
	os.Remove(papers)
	os.WriteFile(filepath.Join(kbDir, "hold-the-inode"), []byte("x"), 0o644)
	os.Mkdir(papers, 0o755)
	if got := atPath("papers"); len(got) != 0 {
		t.Errorf("another folder at papers shows the old one's labels: %q", got)
	}
}
