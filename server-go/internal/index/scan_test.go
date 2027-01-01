package index

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// The scan reads folders side by side; what it answers must not depend on
// which finished first. It takes what gufi_dir2index indexes: dot names
// too, but not the folders the skip file names or the Studio's staging
// folders. Finder's own files do not count toward a folder's time.
func TestScanLatest(t *testing.T) {
	root := t.TempDir()
	base := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return base.Add(time.Duration(minutes) * time.Minute) }
	type item struct {
		rel     string
		dir     bool
		minutes int
	}
	items := []item{
		{"top.md", false, 5},
		{"a", true, 1},
		{"a/x.md", false, 7},
		{"a/.later", false, 8},
		{"a/b", true, 2},
		{"a/b/c", true, 30},
		{"a/b/c/deep.md", false, 3},
		{"many", true, 1},
		{".hidden", true, 1},
		{".hidden/new.md", false, 900},
		{".claude", true, 1},
		{".claude/new.md", false, 900},
		// The Studio's own in-progress folders, as new as can be: never
		// listed or read.
		{".studio-upload-1", true, 1},
		{".studio-upload-1/part", false, 900},
		{".studio-transfer-x", true, 1},
		{".studio-transfer-x/b.md", false, 900},
		{"node_modules", true, 1},
		{"node_modules/new.md", false, 900},
		// What Finder writes as it shows a folder does not move its time.
		{"a/.DS_Store", false, 950},
		{"a/b/.localized", false, 950},
		// Nor does an editor's lock file, there while a document is open.
		{"a/.~lock.x.md#", false, 950},
		{"a/b/~$r.docx", false, 950},
		{"ro", true, 1},
		{"ro/inner", true, 4},
	}
	// More files than one goroutine stats, the newest in the middle part.
	for i := range 2*scanFilesPerPart + 88 {
		m := 10
		if i == scanFilesPerPart+17 {
			m = 600
		}
		items = append(items, item{fmt.Sprintf("many/f%04d.txt", i), false, m})
	}
	// Enough folders that several are read at once.
	for i := range 40 {
		items = append(items, item{fmt.Sprintf("w/%02d", i), true, 20 + i}, item{fmt.Sprintf("w/%02d/n.md", i), false, 100 - i})
	}
	items = append(items, item{"w", true, 1})
	for _, it := range items {
		p := filepath.Join(root, filepath.FromSlash(it.rel))
		if it.dir {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(it.rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Modes keep a folder out only where lockingUser (Unix, not root).
	posix := lockingUser()
	if posix {
		if err := os.Mkdir(filepath.Join(root, "shut"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, it := range items {
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(it.rel)), at(it.minutes), at(it.minutes)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(root, at(0), at(0)); err != nil {
		t.Fatal(err)
	}
	if posix {
		for name, mode := range map[string]os.FileMode{"ro": 0o555, "shut": 0} {
			if err := os.Chmod(filepath.Join(root, name), mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(filepath.Join(root, name), 0o755) })
		}
	}

	ms := func(minutes int) int64 { return at(minutes).UnixMilli() }
	want := map[string]int64{
		"": ms(5), ".hidden": ms(900), "a": ms(8), "a/b": ms(2), "a/b/c": ms(30), "many": ms(600), "ro": ms(1), "ro/inner": ms(4), "w": ms(1),
	}
	wantOrder := []string{"", ".hidden", "a", "a/b", "a/b/c", "many", "ro", "ro/inner", "w"}
	for i := range 40 {
		rel := fmt.Sprintf("w/%02d", i)
		want[rel] = ms(100 - i)
		wantOrder = append(wantOrder, rel)
	}
	wantDenied, wantLocked := []string{}, "[]"
	if posix {
		wantDenied, wantLocked = []string{"shut"}, "[{ro [inner]}]"
	}
	for range 3 {
		s := ScanLatest(root, skipfile.Default)
		if fmt.Sprint(s.Latest) != fmt.Sprint(want) {
			t.Fatalf("Latest:\n got %v\nwant %v", s.Latest, want)
		}
		if !slices.Equal(s.Order, wantOrder) {
			t.Fatalf("Order:\n got %v\nwant %v", s.Order, wantOrder)
		}
		if len(s.Ctime) != len(s.Order) {
			t.Fatalf("Ctime has %d folders, Order %d", len(s.Ctime), len(s.Order))
		}
		if !slices.Equal(s.Denied, wantDenied) {
			t.Fatalf("Denied = %v, want %v", s.Denied, wantDenied)
		}
		if got := fmt.Sprint(s.Locked); got != wantLocked {
			t.Fatalf("Locked = %s, want %s", got, wantLocked)
		}
	}
}

// A folder with many folders in it is read by no more goroutines at once
// than the scan's slots and its caller, and every folder is still found.
func TestScansBounded(t *testing.T) {
	root := t.TempDir()
	const wide, deep = 100, 3
	for i := range wide {
		for j := range deep {
			if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("w%02d", i), fmt.Sprintf("d%d", j)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("w%02d", i), "f.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wantLocked := "[]"
	if lockingUser() {
		ro := filepath.Join(root, "w07")
		if err := os.Chmod(ro, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(ro, 0o755) })
		wantLocked = "[{w07 [d0 d1 d2]}]"
	}
	var inside, most atomic.Int64
	scanVisit = func() {
		n := inside.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(2 * time.Millisecond)
		inside.Add(-1)
	}
	t.Cleanup(func() { scanVisit = nil })
	limit := int64(scanWorkers() + 1)
	for name, scan := range map[string]func() (int, []Locked){
		"ScanLatest": func() (int, []Locked) {
			s := ScanLatest(root, skipfile.Default)
			return len(s.Order), s.Locked
		},
		"surveyDirs": func() (int, []Locked) { return surveyDirs(root, false, skipfile.Default) },
	} {
		most.Store(0)
		folders, locked := scan()
		if folders != 1+wide*(1+deep) {
			t.Errorf("%s found %d folders, want %d", name, folders, 1+wide*(1+deep))
		}
		if got := fmt.Sprint(locked); got != wantLocked {
			t.Errorf("%s Locked = %s, want %s", name, got, wantLocked)
		}
		if m := most.Load(); m < 2 || m > limit {
			t.Errorf("%s read %d folders at once, want 2 to %d", name, m, limit)
		}
	}
}

// The walk of a big folder says how many folders it has read, so a sync can
// show it is moving before it knows the total.
func TestScanLatestProgressCountsFolders(t *testing.T) {
	root := t.TempDir()
	const n = 60
	for i := range n {
		if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var last atomic.Int64
	s := ScanLatestProgress(root, skipfile.Default, func(done int) { last.Store(int64(done)) })
	if got := last.Load(); got != int64(len(s.Order)) {
		t.Fatalf("progress ended at %d folders, want the scan's %d", got, len(s.Order))
	}
	if got := last.Load(); got != n+1 {
		t.Fatalf("progress ended at %d, want %d", got, n+1)
	}
}

// The count the build makes before the index, with the same progress.
func TestSurveyDirsProgressCountsFolders(t *testing.T) {
	root := t.TempDir()
	const n = 40
	for i := range n {
		if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var last atomic.Int64
	total, _ := surveyDirsProgress(root, false, skipfile.Default, func(done int) { last.Store(int64(done)) })
	if got := last.Load(); got != int64(total) {
		t.Fatalf("progress ended at %d folders, want the survey's %d", got, total)
	}
	if total != n+1 {
		t.Fatalf("survey counted %d, want %d", total, n+1)
	}
}
