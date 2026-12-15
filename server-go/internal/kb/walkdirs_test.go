package kb

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// manyFolderIndex indexes 24 folders (some empty, some nested, odd names)
// with labels on folders and files; odd adds a labeled file whose name has
// a newline.
func manyFolderIndex(t *testing.T, odd bool) (bin, root string) {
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
	put := func(rel, text string) {
		p := filepath.Join(kb, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("top.TXT", "top")
	for i := range 20 {
		d := fmt.Sprintf("d%02d", i)
		switch i % 4 {
		case 0:
			os.MkdirAll(filepath.Join(kb, d), 0o755)
		case 1:
			put(d+"/report.pdf", "pdf")
			put(d+"/notes.md", "# notes")
		case 2:
			put(d+"/inner/deep.tar.gz", "gz")
			put(d+"/no-ext", "x")
		case 3:
			put(d+"/café menu, v2.txt", "menu")
		}
	}
	if odd {
		put("d01/odd\nname.txt", "odd")
	}
	ix := filepath.Join(base, "ix")
	os.MkdirAll(ix, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kb, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root = filepath.Join(ix, "kb")
	labelIn(t, root, "", "kb", true, "everything")
	labelIn(t, root, "d01", "d01", true, "alpha, beta")
	labelIn(t, root, "d01", "notes.md", false, "gamma")
	labelIn(t, root, "d03", "café menu, v2.txt", false, "menu, food")
	labelIn(t, root, "d02/inner", "deep.tar.gz", false, "")
	if odd {
		labelIn(t, root, "d01", "odd\nname.txt", false, "odd")
	}
	return bin, root
}

// folderRels is each folder of the index at root from sub down by
// filepath.WalkDir, as folderStamps lists them.
func folderRels(root, sub string) ([]string, bool) {
	var rels []string
	err := filepath.WalkDir(filepath.Join(root, sub), func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			rel, _ := filepath.Rel(root, p)
			if rel == "." {
				rel = ""
			}
			rels = append(rels, filepath.ToSlash(rel))
		}
		return nil
	})
	return rels, err == nil && len(rels) > 0
}

func stampsOf(t *testing.T, root string, rels []string) map[string]string {
	t.Helper()
	stamps := map[string]string{}
	for _, r := range rels {
		s, ok := dbStamp(filepath.Join(root, r, "db.db"))
		if !ok {
			t.Fatalf("no db.db in %q", r)
		}
		stamps[r] = s
	}
	return stamps
}

func TestWalkDirsReadsWhatEachFolderHolds(t *testing.T) {
	bin, root := manyFolderIndex(t, false)
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	for _, sub := range []string{"", "d02"} {
		rels, ok := folderRels(root, sub)
		if !ok || (sub == "" && len(rels) != 26) {
			t.Fatalf("%q: %d folders %v", sub, len(rels), ok)
		}
		stamps := stampsOf(t, root, rels)
		for parts := range partLabels | partCounts | partLabelCounts + 1 {
			before := runner.Stats().Runs
			walked := tags.walkDirs(t.Context(), root, sub, stamps, parts)
			if n := runner.Stats().Runs - before; n != 1 {
				t.Errorf("%q: %d walks, want 1", sub, n)
			}
			if len(walked) != len(rels) {
				t.Errorf("%q parts %b: walked %d folders, want %d", sub, parts, len(walked), len(rels))
			}
			for _, r := range rels {
				one, err := readIndexDir(filepath.Join(root, r, "db.db"), stamps[r], parts)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(walked[r], one) {
					t.Errorf("%q parts %b: by walk %+v, by folder %+v", r, parts, walked[r], one)
				}
			}
		}
	}
}

func TestAColdCacheIsReadInOneWalk(t *testing.T) {
	for _, odd := range []bool{false, true} {
		bin, root := manyFolderIndex(t, odd)
		rels, _ := folderRels(root, "")
		byFolder, _ := labelTags(t, root, gufi.NewLocal(bin))
		all := partLabels | partCounts | partLabelCounts
		want, ok := byFolder.readDirs(t.Context(), root, rels, nil, all, nil)
		if !ok {
			t.Fatal("not read folder by folder")
		}
		tags, runner := labelTags(t, root, gufi.NewLocal(bin))
		top := ""
		got, ok := tags.readDirs(t.Context(), root, rels, nil, all, &top)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("odd %v: by walk %v, by folder %v", odd, got, want)
		}
		if n := runner.Stats().Runs; n != 1 {
			t.Errorf("odd %v: %d walks, want 1", odd, n)
		}
		if odd {
			if v := got["d01"].files["odd\nname.txt"]; !reflect.DeepEqual(v, []string{"odd"}) {
				t.Errorf("the newline name's labels %q", v)
			}
		}

		// One folder changed: read alone, no walk.
		labelIn(t, root, "d05", "notes.md", false, "late")
		got, ok = tags.readDirs(t.Context(), root, rels, nil, all, &top)
		if !ok || !reflect.DeepEqual(got["d05"].files["notes.md"], []string{"late"}) {
			t.Errorf("odd %v: after a change %v", odd, got["d05"])
		}
		if n := runner.Stats().Runs; n != 1 {
			t.Errorf("odd %v: %d walks after one folder changed, want 1", odd, n)
		}
	}
}

func TestWalkDirsOnARolledUpIndex(t *testing.T) {
	bin, root := manyFolderIndex(t, false)
	if _, err := os.Stat(filepath.Join(bin, "gufi_rollup")); err != nil {
		t.Skipf("no gufi_rollup in %s", bin)
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), root).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	rels, _ := folderRels(root, "")
	stamps := stampsOf(t, root, rels)
	tags, _ := labelTags(t, root, gufi.NewLocal(bin))
	all := partLabels | partCounts | partLabelCounts
	walked := tags.walkDirs(t.Context(), root, "", stamps, all)
	if len(walked) == 0 {
		t.Fatal("the walk read nothing")
	}
	for r, d := range walked {
		one, err := readIndexDir(filepath.Join(root, r, "db.db"), stamps[r], all)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(d, one) {
			t.Errorf("%q: by walk %+v, by folder %+v", r, d, one)
		}
	}
	top := ""
	if _, ok := tags.readDirs(t.Context(), root, rels, nil, all, &top); ok {
		t.Error("a rolled-up index read by folder")
	}
}

// Each caller reads only the parts it needs: the footer's counts, then the
// card's label counts, then the label maps, one walk each, and nothing
// again while the index is unchanged; each answer matches a read of every
// part folder by folder.
func TestEachPartIsReadWhenFirstAsked(t *testing.T) {
	bin, root := manyFolderIndex(t, false)
	rels, _ := folderRels(root, "")
	all := partLabels | partCounts | partLabelCounts
	byFolder, _ := labelTags(t, root, gufi.NewLocal(bin))
	want, ok := byFolder.readDirs(t.Context(), root, rels, nil, all, nil)
	if !ok {
		t.Fatal("not read folder by folder")
	}
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	top := ""
	for i, step := range []part{partCounts, partCounts | partLabelCounts, partLabels, all, partCounts} {
		got, ok := tags.readDirs(t.Context(), root, rels, nil, step, &top)
		if !ok {
			t.Fatalf("step %d: not read", i)
		}
		walks := []int64{1, 2, 3, 3, 3}[i]
		if n := runner.Stats().Runs; n != walks {
			t.Errorf("step %d (parts %b): %d walks, want %d", i, step, n, walks)
		}
		for _, r := range rels {
			g, w := got[r], want[r]
			if g.has&step != step {
				t.Errorf("step %d: %q holds %b, want %b", i, r, g.has, step)
			}
			if step&partLabels != 0 && (!reflect.DeepEqual(g.own, w.own) || !reflect.DeepEqual(g.files, w.files)) {
				t.Errorf("step %d: %q labels %v %v, want %v %v", i, r, g.own, g.files, w.own, w.files)
			}
			if step&partCounts != 0 && !reflect.DeepEqual(g.counts, w.counts) {
				t.Errorf("step %d: %q counts %v, want %v", i, r, g.counts, w.counts)
			}
			if step&partLabelCounts != 0 && !reflect.DeepEqual(g.labelCounts, w.labelCounts) {
				t.Errorf("step %d: %q label counts %v, want %v", i, r, g.labelCounts, w.labelCounts)
			}
		}
	}

	// A changed folder is read again alone, with only the parts asked for.
	labelIn(t, root, "d05", "notes.md", false, "late")
	got, ok := tags.readDirs(t.Context(), root, rels, nil, partCounts, &top)
	if !ok || got["d05"].has != partCounts {
		t.Fatalf("after a change: %+v", got["d05"])
	}
	got, ok = tags.readDirs(t.Context(), root, rels, nil, partLabels, &top)
	if !ok || got["d05"].has != partCounts|partLabels || !reflect.DeepEqual(got["d05"].files["notes.md"], []string{"late"}) {
		t.Errorf("after a change, labels: %+v", got["d05"])
	}
	if n := runner.Stats().Runs; n != 3 {
		t.Errorf("%d walks after one folder changed, want 3", n)
	}
}

// folderStamps lists what WalkDir and a dbStamp a folder find, in the same
// order, with and without a -wal; a symlinked subtree is not listed.
func TestFolderStampsAreWalkDirsAndStamps(t *testing.T) {
	_, root := manyFolderIndex(t, true)
	os.WriteFile(filepath.Join(root, "d03", "db.db-wal"), []byte("wal"), 0o644)
	os.MkdirAll(filepath.Join(root, "d04", "no db here"), 0o755)
	os.MkdirAll(filepath.Join(root, "d04", "a b"), 0o755)
	os.MkdirAll(filepath.Join(root, "d04", "a", "z"), 0o755)
	os.Symlink(filepath.Join(root, "d01"), filepath.Join(root, "linked"))
	for _, sub := range []string{"", "d02", "d04", "d04/", "./d04"} {
		rels, stamps, ok := folderStamps(root, sub)
		want, wok := folderRels(root, sub)
		if !ok || !wok || !reflect.DeepEqual(rels, want) {
			t.Fatalf("%q: %v %v, want %v", sub, rels, ok, want)
		}
		for _, r := range rels {
			s, has := dbStamp(filepath.Join(root, r, "db.db"))
			if got, gh := stamps[r]; got != s || gh != has {
				t.Errorf("%q: %q stamp %q %v, want %q %v", sub, r, got, gh, s, has)
			}
		}
	}
	if s, _, _ := folderStamps(root, ""); !slices.Contains(s, "d04/a b") || slices.Contains(s, "linked") {
		t.Errorf("listed %v", s)
	}
	if _, _, ok := folderStamps(root, "linked"); ok {
		t.Error("a symlinked subtree listed")
	}
	if _, _, ok := folderStamps(root, "missing"); ok {
		t.Error("a missing subtree listed")
	}
}

// listFolders marks the folders holding a file or symlink the external
// pattern matches; db.db, its -wal and a folder so named don't count.
func TestListFoldersMarksExternalDatabases(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"db.db", "a/db.db", "a/shard.db", "b/db.db", "b/db.db-wal", "c/db.db", "c/x.db/db.db", "d/db.db"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "a", "shard.db"), filepath.Join(root, "d", "linked.db")); err != nil {
		t.Fatal(err)
	}
	rels, _, got, ok := listFolders(root, "", regexp.MustCompile(`\.db$`).MatchString)
	if want := map[string]bool{"a": true, "d": true}; !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("folders with external databases %v (ok %v), want %v", got, ok, want)
	}
	if want := []string{"", "a", "b", "c", "c/x.db", "d"}; !reflect.DeepEqual(rels, want) {
		t.Errorf("folders %q, want %q", rels, want)
	}
	if _, _, got, ok := listFolders(root, "", nil); !ok || len(got) != 0 {
		t.Errorf("with no pattern: %v (ok %v)", got, ok)
	}
}

// SubtreeStamp holds while nothing changes and changes when a folder's
// db.db or -wal is written, or a folder is added or removed.
func TestSubtreeStampChangesWithAnyFolder(t *testing.T) {
	_, root := manyFolderIndex(t, true)
	stamp := func(sub string) string {
		s, ok := SubtreeStamp(root, sub)
		if !ok {
			t.Fatalf("%q: no stamp", sub)
		}
		return s
	}
	was, d02 := stamp(""), stamp("d02")
	if stamp("") != was || stamp("d02/") != d02 || was == d02 {
		t.Fatal("stamp not steady")
	}
	for i, change := range []func(){
		func() { os.WriteFile(filepath.Join(root, "d03", "db.db-wal"), []byte("wal"), 0o644) },
		func() { os.Chtimes(filepath.Join(root, "d03", "db.db"), time.Unix(1, 0), time.Unix(1, 0)) },
		func() { os.MkdirAll(filepath.Join(root, "d04", "new"), 0o755) },
		func() { os.RemoveAll(filepath.Join(root, "d04", "new")) },
	} {
		change()
		if now := stamp(""); now == was {
			t.Errorf("change %d: stamp unchanged", i)
		} else {
			was = now
		}
	}
	if stamp("d02") != d02 {
		t.Error("d02's stamp changed with other folders")
	}
	if _, ok := SubtreeStamp(root, "missing"); ok {
		t.Error("a missing subtree stamped")
	}
}

// A folder whose vrpentries is not its entries (rows rolled up into it
// while it says it is not rolled up, or its summary row not its root) is
// read as rolled up, by folder and by walk, so the counts are the walk's.
func TestAFolderThatIsNotPlainIsReadAsRolledUp(t *testing.T) {
	bin, root := manyFolderIndex(t, false)
	change := func(rel, q string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(root, rel, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
	}
	change("d01", "CREATE TEMP TABLE x AS SELECT entries.*, summary.inode AS pinode, summary.pinode AS ppinode FROM entries, summary LIMIT 1; "+
		"UPDATE x SET name = 'extra.csv', inode = inode + 1000000; INSERT INTO pentries_rollup SELECT * FROM x;")
	change("d05", "UPDATE summary SET isroot = 0;")
	tags, _ := labelTags(t, root, gufi.NewLocal(bin))
	m := &Module{Roots: Roots{GufiBin: bin, GufiIndex: root}, Tags: tags}
	walk, err := m.corpusWalk(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(walk.ByExt, func(e extCount) bool { return e.Ext == "csv" }) {
		t.Fatalf("the walk did not count the rolled-up file: %+v", walk)
	}
	rels, _ := folderRels(root, "")
	walked := tags.walkDirs(t.Context(), root, "", stampsOf(t, root, rels), partLabels|partCounts|partLabelCounts)
	for _, r := range []string{"d01", "d05"} {
		one, err := readIndexDir(filepath.Join(root, r, "db.db"), "s", partCounts)
		if err != nil {
			t.Fatal(err)
		}
		if !one.rolled || walked[r] == nil || !walked[r].rolled {
			t.Errorf("%s: by folder %+v, by walk %+v, want rolled up", r, one, walked[r])
		}
	}
	if d := walked["d03"]; d == nil || d.rolled {
		t.Errorf("d03 by walk %+v, want plain", d)
	}
	got, err := m.corpusStats(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, walk) {
		t.Errorf("by folder %+v, by walk %+v", got, walk)
	}
}
