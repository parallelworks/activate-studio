package kb

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// labeledIndex indexes kb/{top.txt, a/f1.txt, a/b/f2.txt} with the GUFI
// on this host (STUDIO_GUFI_BIN, default /opt/gufi/bin; skipped without
// it) and labels the root, a and a/b/f2.txt in the index.
func labeledIndex(t *testing.T) (bin, root string) {
	t.Helper()
	bin = os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	for _, tool := range []string{"gufi_dir2index", gufi.ToolQuery} {
		if _, err := os.Stat(filepath.Join(bin, tool)); err != nil {
			t.Skipf("no %s in %s", tool, bin)
		}
	}
	base := t.TempDir()
	kb := filepath.Join(base, "kb")
	if err := os.MkdirAll(filepath.Join(kb, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"top.txt", "a/f1.txt", "a/b/f2.txt"} {
		if err := os.WriteFile(filepath.Join(kb, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix := filepath.Join(base, "ix")
	os.MkdirAll(ix, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kb, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root = filepath.Join(ix, "kb")
	labelIn(t, root, "", "kb", true, "everything")
	labelIn(t, root, "a", "a", true, "alpha, beta")
	labelIn(t, root, "a/b", "f2.txt", false, "gamma")
	return bin, root
}

// labelIn gives the folder (dir) or file name in the index's folder rel
// the labels tags, as an indexed xattr.
func labelIn(t *testing.T, root, rel, name string, dir bool, tags string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, rel, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	table := "entries"
	if dir {
		table = "summary"
	}
	var inode string
	if err := db.QueryRow("SELECT CAST(inode AS TEXT) FROM "+table+" WHERE name = ?", name).Scan(&inode); err != nil {
		t.Fatalf("%s/%s: %v", rel, name, err)
	}
	if _, err := db.Exec("INSERT INTO xattrs_pwd VALUES (?, ?, ?)", inode, TagXattr, tags); err != nil {
		t.Fatal(err)
	}
}

func labelTags(t *testing.T, root string, e gufi.Executor) (*Tags, *gufi.Runner) {
	r := gufi.NewRunner(e, nil, gufi.RunnerOptions{})
	roots := Roots{KBRoot: filepath.Join(filepath.Dir(filepath.Dir(root)), "kb"), IndexBase: t.TempDir(), GufiIndex: root}
	return &Tags{Roots: roots, Overlay: &Overlay{Roots: roots}, Library: &LibraryLabels{Roots: roots},
		Runner: r, GufiAvailable: func() bool { return true }}, r
}

func TestLabelMapsOneReadForConcurrentReaders(t *testing.T) {
	bin, root := labeledIndex(t)
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	var reads atomic.Int32
	tags.ZTReadHook(func() { reads.Add(1) })
	want := map[string]int{"everything": 1, "alpha": 1, "beta": 1, "gamma": 1}
	got := make([]map[string]int, 4)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() { _, got[i] = tags.Counts(t.Context()) })
	}
	wg.Wait()
	for i := range got {
		if !reflect.DeepEqual(got[i], want) {
			t.Errorf("caller %d: counts %v, want %v", i, got[i], want)
		}
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("%d reads for concurrent readers, want 1", n)
	}
	if n := runner.Stats().Runs; n != 0 {
		t.Errorf("%d index walks, want 0 (read folder by folder)", n)
	}
}

func TestLabelsReadBeforeAChangeAreNotKept(t *testing.T) {
	bin, root := labeledIndex(t)
	tags, _ := labelTags(t, root, gufi.NewLocal(bin))
	ran, hold := make(chan struct{}, 1), make(chan struct{})
	var reads atomic.Int32
	tags.ZTReadHook(func() {
		if reads.Add(1) == 1 {
			ran <- struct{}{}
			<-hold
		}
	})

	var wg sync.WaitGroup
	wg.Go(func() { tags.Counts(t.Context()) })
	<-ran
	labelIn(t, root, "", "top.txt", false, "late")
	tags.Invalidate(t.Context())
	close(hold)
	wg.Wait()

	if _, counts := tags.Counts(t.Context()); counts["late"] != 1 {
		t.Errorf("counts after the change %v", counts)
	}
	if n := reads.Load(); n != 2 {
		t.Errorf("%d reads, want 2: the one the change made stale, and one after it", n)
	}
}

func TestLabelMapsFromFoldersMatchTheWalk(t *testing.T) {
	bin, root := labeledIndex(t)
	labelIn(t, root, "", "top.txt", false, "")
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	byFolder := &tagMaps{dirs: map[string][]string{}, files: map[string][]string{}}
	if !tags.folderMaps(t.Context(), byFolder) {
		t.Fatal("the index was not read folder by folder")
	}
	if n := runner.Stats().Runs; n != 0 {
		t.Errorf("%d index walks, want 0", n)
	}
	byWalk := &tagMaps{dirs: map[string][]string{}, files: map[string][]string{}}
	tags.walkMaps(t.Context(), byWalk)
	if !reflect.DeepEqual(byFolder.dirs, byWalk.dirs) || !reflect.DeepEqual(byFolder.files, byWalk.files) {
		t.Errorf("by folder %v %v, by walk %v %v", byFolder.dirs, byFolder.files, byWalk.dirs, byWalk.files)
	}
	if v, ok := byFolder.files["top.txt"]; !ok || len(v) != 0 {
		t.Errorf("top.txt %q %v, want an empty label row", v, ok)
	}
}

func TestLabelMapsOnARolledUpIndexAreTheWalk(t *testing.T) {
	bin, root := labeledIndex(t)
	if _, err := os.Stat(filepath.Join(bin, "gufi_rollup")); err != nil {
		t.Skipf("no gufi_rollup in %s", bin)
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	tags.Counts(t.Context())
	if n := runner.Stats().Runs; n != 1 {
		t.Errorf("%d index walks, want 1 (a rolled-up index is walked)", n)
	}
}

var hitPaths = []string{"", "top.txt", "a", "a/f1.txt", "a/b", "a/b/f2.txt", "a/missing.txt", "x/y/z.txt"}

func mapLabels(t *testing.T, tags *Tags) [][]string {
	m := tags.read(t.Context())
	return labelsOf(hitPaths, m.file, m.dir)
}

func TestHitLabelsMatchTheLabelMaps(t *testing.T) {
	bin, root := labeledIndex(t)
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	tags.Overlay.Adopt("a/f1.txt", []string{"ov-file"})
	tags.Overlay.Adopt("a/b/f2.txt", []string{"ov-over-index"})
	tags.Overlay.Adopt("a/b", []string{"ov-dir"})

	got := tags.LabelsFor(t.Context(), hitPaths)
	if n := runner.Stats().Runs; n != 0 {
		t.Errorf("%d index walks for hits' labels, want 0", n)
	}
	if want := mapLabels(t, tags); !reflect.DeepEqual(got, want) {
		t.Errorf("labels %q, the maps give %q", got, want)
	}
	if want := []string{"ov-over-index", "everything", "alpha", "beta", "ov-dir"}; !reflect.DeepEqual(got[5], want) {
		t.Errorf("a/b/f2.txt: %q, want %q", got[5], want)
	}
}

func TestHitLabelsSeeAnIndexChangeAtOnce(t *testing.T) {
	bin, root := labeledIndex(t)
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	if got := tags.LabelsFor(t.Context(), []string{"top.txt"}); !reflect.DeepEqual(got, [][]string{{"everything"}}) {
		t.Fatalf("labels %q", got)
	}
	labelIn(t, root, "", "top.txt", false, "late")
	if got := tags.LabelsFor(t.Context(), []string{"top.txt"}); !reflect.DeepEqual(got, [][]string{{"late", "everything"}}) {
		t.Errorf("labels after the change %q", got)
	}
	if n := runner.Stats().Runs; n != 0 {
		t.Errorf("%d index walks, want 0", n)
	}
}

func TestHitLabelsOnARolledUpIndexAreTheMaps(t *testing.T) {
	bin, root := labeledIndex(t)
	if _, err := os.Stat(filepath.Join(bin, "gufi_rollup")); err != nil {
		t.Skipf("no gufi_rollup in %s", bin)
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	got := tags.LabelsFor(t.Context(), hitPaths)
	if n := runner.Stats().Runs; n != 1 {
		t.Errorf("%d index walks, want 1 (the maps answer a rolled-up index)", n)
	}
	if want := mapLabels(t, tags); !reflect.DeepEqual(got, want) {
		t.Errorf("labels %q, the maps give %q", got, want)
	}
}

// A folder whose one summary row is not its root has entries the walk
// leaves out, so its labels are the walk's, as a rolled-up folder's are.
func TestHitLabelsOfAFolderWhoseRowIsNotItsRootAreTheWalks(t *testing.T) {
	bin, root := labeledIndex(t)
	labelIn(t, root, "a", "f1.txt", false, "delta")
	db, err := sql.Open("sqlite", filepath.Join(root, "a", "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("UPDATE summary SET isroot = 0")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	walked := &tagMaps{dirs: map[string][]string{}, files: map[string][]string{}}
	tags.walkMaps(t.Context(), walked)
	if v, _ := walked.file("a/f1.txt"); slices.Contains(v, "delta") {
		t.Fatalf("the walk returns a/f1.txt's labels %q from a folder whose row is not its root", v)
	}
	walks := runner.Stats().Runs
	got := tags.LabelsFor(t.Context(), hitPaths)
	if want := labelsOf(hitPaths, walked.file, walked.dir); !reflect.DeepEqual(got, want) {
		t.Errorf("labels %q, the walk gives %q", got, want)
	}
	if n := runner.Stats().Runs - walks; n != 1 {
		t.Errorf("%d index walks, want 1 (the maps answer when a folder's row is not its root)", n)
	}
}

func TestPathLabelsMatchTheLabelMaps(t *testing.T) {
	bin, root := labeledIndex(t)
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	tags.Overlay.Adopt("a/f1.txt", []string{"ov-file"})
	tags.Overlay.Adopt("a/b", []string{"ov-dir", "alpha"})
	labelIn(t, root, "", "top.txt", false, "")
	paths := append([]string{"a/b/", "./a", "a//b"}, hitPaths...)
	got := make([]*Obj, len(paths))
	for i, p := range paths[3:] {
		got[i+3] = tags.Effective(t.Context(), p)
	}
	if n := runner.Stats().Runs; n != 0 {
		t.Errorf("%d index walks for a path's labels, want 0", n)
	}
	m := tags.read(t.Context())
	for i, p := range paths {
		if got[i] == nil {
			got[i] = tags.Effective(t.Context(), p)
		}
		if want := effectiveOf(p, m.file, m.dir); !reflect.DeepEqual(got[i], want) {
			t.Errorf("%q: %v, the maps give %v", p, got[i], want)
		}
	}
	if own, _ := got[3+4].Get("own"); !reflect.DeepEqual(own, []string{"ov-dir", "alpha"}) {
		t.Errorf("a/b own %q", own)
	}
	if inh, _ := got[3+5].Get("inherited"); !reflect.DeepEqual(inh, []string{"everything", "alpha", "beta", "ov-dir"}) {
		t.Errorf("a/b/f2.txt inherited %q", inh)
	}
}
