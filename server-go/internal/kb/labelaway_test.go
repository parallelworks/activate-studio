package kb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// labelsKept is a store of labels of files below root, its pass that drops
// those of files gone, and the paths it has labels for after.
type labelsKept struct {
	set  func(rel string)
	pass func()
	file string
	has  func() []string
}

func labelStores(t *testing.T, root, ix string) map[string]labelsKept {
	t.Helper()
	o := &Overlay{Roots: Roots{IndexBase: ix, KBRoot: root}}
	l := &LibraryLabels{Roots: Roots{IndexBase: ix}}
	lib := Library{ID: "notes", IndexRoot: filepath.Join(ix, "notes"), SourceRoot: root}
	paths := func(file string) (out []string) {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var d struct {
			Entries map[string]struct{ Path string }
		}
		if err := json.Unmarshal(b, &d); err != nil {
			t.Fatal(err)
		}
		for k, e := range d.Entries {
			if e.Path != "" {
				k = e.Path
			}
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	return map[string]labelsKept{
		"the main library": {func(r string) { must(o.Set(r, []string{"keep"})) },
			func() { o.reapply(nil, "", true) }, o.file(), func() []string { return paths(o.file()) }},
		"another library": {func(r string) { _, err := l.Set(lib, r, []string{"keep"}); must(err) },
			func() { l.Prune(lib, true) }, l.LabelsFile("notes"), func() []string { return paths(l.LabelsFile("notes")) }},
	}
}

// A label is dropped where its file is known to be gone, and stays where
// the file could only not be looked at: its folder closed, or missing or
// empty as where a disk is not mounted. Of those, one still missed after 30
// days is dropped.
func TestALabelStaysWhereItsFileCouldNotBeLookedAt(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	labelClock = func() time.Time { return now }
	t.Cleanup(func() { labelClock = time.Now })
	for _, which := range []string{"the main library", "another library"} {
		t.Run(which, func(t *testing.T) {
			now = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
			root, ix := t.TempDir(), t.TempDir()
			all := []string{"closed/a.txt", "deleted.txt", "disk/in/a.txt", "gone/a.txt", "here.txt", "mounted"}
			for _, r := range append([]string{"closed/b.txt", "disk/in/b.txt", "mounted/x.txt"}, all[:5]...) {
				os.MkdirAll(filepath.Join(root, filepath.Dir(r)), 0o755)
				os.WriteFile(filepath.Join(root, r), []byte(r), 0o644)
			}
			s := labelStores(t, root, ix)[which]
			for _, r := range all {
				s.set(r)
			}
			s.pass()
			if got := s.has(); !slices.Equal(got, all) {
				t.Fatalf("all there: %q", got)
			}

			closed := filepath.Join(root, "closed")
			os.Chmod(closed, 0)
			t.Cleanup(func() { os.Chmod(closed, 0o755) })
			if _, err := os.ReadDir(closed); err == nil {
				t.Skip("this account opens every folder")
			}
			os.Remove(filepath.Join(root, "deleted.txt"))
			// A disk not mounted: its folder is there and empty.
			os.Rename(filepath.Join(root, "disk", "in"), filepath.Join(ix, "in"))
			// One whose folder is missing with it, in the library and labeled.
			os.RemoveAll(filepath.Join(root, "gone"))
			os.Rename(filepath.Join(root, "mounted"), filepath.Join(ix, "mounted"))
			os.Mkdir(filepath.Join(root, "disk", "in"), 0o755)
			s.pass()
			stay := []string{"closed/a.txt", "disk/in/a.txt", "gone/a.txt", "here.txt", "mounted"}
			if got := s.has(); !slices.Equal(got, stay) {
				t.Fatalf("away: %q", got)
			}

			now = now.Add(29 * 24 * time.Hour)
			s.pass()
			if got := s.has(); !slices.Equal(got, stay) {
				t.Fatalf("after 29 days: %q", got)
			}
			// The disk is back: its days start again when it is next away.
			os.Remove(filepath.Join(root, "disk", "in"))
			os.Rename(filepath.Join(ix, "in"), filepath.Join(root, "disk", "in"))
			s.pass()
			os.Rename(filepath.Join(root, "disk", "in"), filepath.Join(ix, "in"))
			now = now.Add(2 * 24 * time.Hour)
			s.pass()
			if got := s.has(); !slices.Equal(got, []string{"closed/a.txt", "disk/in/a.txt", "here.txt"}) {
				t.Fatalf("after 31 days: %q", got)
			}
			// A folder closed keeps its labels however long.
			os.Chmod(closed, 0o755)
			s.pass()
			b, _ := os.ReadFile(s.file)
			if n := strings.Count(string(b), `"away"`); n != 1 {
				t.Errorf("%d labels counted as away, not the disk's one:\n%s", n, b)
			}
		})
	}
}

// Where folders were left out of the index, a labeled file not found may
// have moved to one of them: its label waits as one away does.
func TestALabelWaitsWhereTheIndexLacksFolders(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	labelClock = func() time.Time { return now }
	t.Cleanup(func() { labelClock = time.Now })
	root := t.TempDir()
	for _, r := range []string{"a.txt", "b.txt"} {
		os.WriteFile(filepath.Join(root, r), []byte(r), 0o644)
	}
	o := &Overlay{Roots: Roots{IndexBase: t.TempDir(), KBRoot: root}}
	o.Set("a.txt", []string{"keep"})
	o.Set("b.txt", []string{"keep"})
	os.Mkdir(filepath.Join(root, "shut"), 0o755)
	to := filepath.Join(root, "shut", "a.txt")
	os.Rename(filepath.Join(root, "a.txt"), to)
	o.reapply(nil, "", false)
	id, _ := Identify(to)
	if got, ok := o.Get("shut/a.txt"); !ok || !slices.Equal(got, []string{"keep"}) {
		t.Fatalf("the moved file's label: %q", got)
	}
	// Its folder read again, the label is at its new path and no day counts.
	o.reapply([]indexRow{{"shut/a.txt", InodeOf(id.Key), false}}, "", true)
	if b, _ := os.ReadFile(o.file()); !strings.Contains(string(b), `"shut/a.txt"`) || strings.Contains(string(b), `"away"`) {
		t.Fatalf("found again: %s", b)
	}
	os.Remove(to)
	o.reapply(nil, "", false)
	now = now.Add(31 * 24 * time.Hour)
	o.reapply(nil, "", false)
	if len(o.load().Entries) != 1 {
		t.Fatal("a label still missed after 31 days stays")
	}
}

// A labeled folder that a disk is mounted on keeps its label while the disk
// is not mounted and the folder under it shows, empty.
func TestALabeledMountPointKeepsItsLabel(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "here.txt"), nil, 0o644)
	os.MkdirAll(filepath.Join(root, "disk", "in"), 0o755)
	o := &Overlay{Roots: Roots{IndexBase: t.TempDir(), KBRoot: root}}
	o.Set("here.txt", []string{"keep"})
	o.Set("disk", []string{"keep"})
	os.Rename(filepath.Join(root, "disk"), filepath.Join(t.TempDir(), "disk"))
	os.Mkdir(filepath.Join(root, "disk"), 0o755)
	o.reapply(nil, "", true)
	if len(o.load().Entries) != 2 {
		t.Fatal("the label is dropped with the disk away")
	}
	os.WriteFile(filepath.Join(root, "disk", "new.txt"), nil, 0o644)
	o.reapply(nil, "", true)
	if len(o.load().Entries) != 1 {
		t.Fatal("another folder in its place keeps the label")
	}
}

// Where a disk gives no creation time, a new file with the number of one
// that is away does not take its label; the file back at its path has it.
func TestANewFileDoesNotTakeTheLabelOfOneAway(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "new.txt"), nil, 0o644)
	o := &Overlay{Roots: Roots{IndexBase: t.TempDir(), KBRoot: root}}
	o.Set("new.txt", []string{"keep"})
	id, _ := Identify(filepath.Join(root, "new.txt"))
	e := o.load().Entries[id.Key]
	e.Path, e.Btime, e.Away = "old/was.txt", "0", "2026-05-01T12:00:00Z"
	rows := []indexRow{{"new.txt", InodeOf(id.Key), false}}
	if got := o.reapply(rows, "", false); len(got) != 0 {
		t.Errorf("given to the new file: %v", got)
	}
	if got, ok := o.Get("new.txt"); ok {
		t.Errorf("read for the new file: %q", got)
	}
	if got, ok := o.GetAbs(filepath.Join(root, "new.txt")); ok {
		t.Errorf("read for the new file: %q", got)
	}
	e.Path = "new.txt"
	if got := o.reapply(rows, "", false); len(got) != 1 || e.Away != "" {
		t.Errorf("back at its path: %v %q", got, e.Away)
	}
}

// Another library's labels are kept by path: one stays on a file a program
// saves as a new one, written beside and renamed over, or with the old one
// renamed away first.
func TestAnotherLibrarysLabelStaysOverASave(t *testing.T) {
	root := t.TempDir()
	lib, l := Library{ID: "notes", SourceRoot: root}, &LibraryLabels{Roots: Roots{IndexBase: t.TempDir()}}
	at := func(n string) string { return filepath.Join(root, n) }
	put := func(n, text string) {
		if err := os.WriteFile(at(n), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("a.txt", "first")
	put("b.txt", "other")
	if _, err := l.Set(lib, "a.txt", []string{"plan"}); err != nil {
		t.Fatal(err)
	}
	for _, save := range []func(){
		func() { put("a.tmp", "second"); os.Rename(at("a.tmp"), at("a.txt")) },
		func() { os.Rename(at("a.txt"), at("a.txt~")); put("a.txt", "third"); os.Remove(at("a.txt~")) },
	} {
		save()
		l.Prune(lib, true)
		if got := l.Of("notes", "a.txt"); len(got) != 1 || got[0] != "plan" {
			t.Fatalf("after a save: %v", got)
		}
	}
}
