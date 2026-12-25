package index

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// A folder indexed alone below one the index does not have yet: the index
// folders made above it are closed until a pass gives them their own
// permissions, and are never wider than their source.
func TestAFolderIndexedBelowOneNotIndexedYet(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755})
	write(t, filepath.Join(f.kb, "priv", "sub", "a.md"), "qzjvdeep\n")
	os.Chmod(filepath.Join(f.kb, "priv", "sub"), 0o755)
	os.Chmod(filepath.Join(f.kb, "priv"), 0o700)
	if _, err := f.ix.IndexDir(context.Background(), "priv/sub"); err != nil {
		t.Fatal(err)
	}
	priv := filepath.Join(f.ix.P.GufiIndex, "priv")
	if got := access(t, priv); got != closed {
		t.Errorf("the index folder above: %s", got)
	}
	f.ix.mirrorAll(context.Background(), func(string) {})
	if got := access(t, priv); got != closed {
		t.Errorf("after a pass: %s", got)
	}
}

// A choice saved that cannot be read is not taken as off: whether the index
// in use is protected is not known, so nothing of it is built, synced or
// labelled until an administrator turns it off, and the App says so.
func TestAChoiceThatCannotBeRead(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "beta": 0o755})
	write(t, filepath.Join(f.kb, "beta", "new.md"), "qzjvnew\n")
	tree := f.ix.P.GufiIndex
	os.WriteFile(filepath.Join(f.base, "index-access.json"), []byte("{"), 0o600)
	g := f.started()
	if g.a.FolderState() != app.FoldersNotKnown || !g.a.FolderPermissions() || g.ix.unknown == "" {
		t.Fatalf("%v %q", g.a.FolderState(), g.ix.unknown)
	}
	if v := g.accessView(); v.State != "notKnown" || v.Unknown == "" {
		t.Errorf("%+v", v)
	}
	if code, _, raw := g.do("POST", "/api/index/build", nil); code != 409 {
		t.Errorf("a build: %d %s", code, raw)
	}
	g.ix.Sweep(context.Background(), func(string) {})
	if exists(g.ix.P.GufiIndex) || hasText(t, tree, "qzjvnew") {
		t.Error("synced")
	}
	if w := g.ix.labelWithheld(); w == nil || !w(nil, nil, "") {
		t.Error("a label would go in")
	}
	if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place(), "confirm": true}); code != 409 {
		t.Errorf("turned on: %d %s", code, raw)
	}
	// Turned off by an administrator: the plain index is built anew, as
	// which tree was in use is not known, and is used from the next start.
	g.switchAccess(false, "")
	h := g.started()
	if h.a.FolderState() != app.FoldersOff || !exists(filepath.Join(h.ix.P.GufiIndex, "db.db")) {
		t.Errorf("after a start: %v", h.a.FolderState())
	}
	if !hasText(t, h.ix.P.GufiIndex, "qzjvnew") {
		t.Error("the plain index is not of the library as it is")
	}
}

// On, with the tree it names gone or unreadable: not known, and the index is
// never looked for at the default place, nor built there.
func TestATreeThatIsGone(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755})
	tree := f.ix.P.GufiIndex
	if err := rmTree(tree); err != nil {
		t.Fatal(err)
	}
	g := f.started()
	if g.a.FolderState() != app.FoldersNotKnown || g.ix.P.GufiIndex != tree {
		t.Fatalf("%v, the index at %s", g.a.FolderState(), g.ix.P.GufiIndex)
	}
	g.ix.Sweep(context.Background(), func(string) {})
	if code, _, _ := g.do("POST", "/api/index/build", nil); code != 409 || exists(g.ix.defaultTree()) || exists(tree) {
		t.Error("built")
	}
}

// With another main folder, the first one's index is closed from the first
// start.
func TestAnotherMainFolderClosesItFromTheFirstStart(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "beta": 0o755})
	tree := f.ix.P.GufiIndex
	h := *f
	h.kb = filepath.Join(filepath.Dir(f.kb), "other")
	write(t, filepath.Join(h.kb, "x.md"), "x\n")
	g := h.again()
	if err := g.ix.ReconcileFolder(nil); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(tree); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the first folder's index: %v %v", st, err)
	}
	if g.a.FolderPermissions() || g.ix.P.GufiIndex == tree {
		t.Error("in use")
	}
}

// Moving the Studio's index elsewhere is refused while the main library's
// index follows its folders' permissions: a copy keeps no access lists.
func TestTheIndexIsNotMovedWithItsPermissions(t *testing.T) {
	f := newFixture(t)
	f.build()
	t.Setenv("STUDIO_CONFIG_FILE", filepath.Join(t.TempDir(), "studio.env"))
	tree := filepath.Join(t.TempDir(), "kb")
	write(t, filepath.Join(tree, "db.db"), "")
	config.WriteIndexMark(tree, tree, f.kb, 7)
	config.SealSyncState(f.base, tree, 7)
	b, _ := json.Marshal(config.IndexAccess{On: true, Root: f.kb, Place: filepath.Dir(tree), Tree: tree})
	os.WriteFile(filepath.Join(f.base, "index-access.json"), b, 0o600)
	g := f.started()
	if g.a.FolderState() != app.FoldersOn {
		t.Fatal(g.a.FolderState())
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	code, _, raw := g.do("POST", "/api/index/location", map[string]any{"path": elsewhere})
	if code != 409 || !strings.Contains(raw, "folders' permissions") {
		t.Errorf("%d %s", code, raw)
	}
	if exists(filepath.Join(elsewhere, "gufi")) {
		t.Error("moved")
	}
}

// A file narrowed while its text is read is asked again once it is, and
// its text left out.
func TestTextOfAFileNarrowedWhileRead(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "kb")
	os.MkdirAll(src, 0o755)
	os.Chmod(src, 0o755)
	p := filepath.Join(src, "note.md")
	write(t, p, "qzjvokapi\n")
	os.Chmod(p, 0o644)
	o := WordsOptions{KBRoot: src, Index: filepath.Join(dir, "index"), Cache: filepath.Join(dir, "cache"), Jobs: 1, Mirror: &posixaccess.Mirror{Src: src}}
	srcSt, _ := os.Stat(src)
	files, _, ok := listWordFiles(src, srcSt, "", nil, o, func(string) {})
	if !ok || len(files) != 1 {
		t.Fatalf("listed %v", files)
	}
	headRead = func(string) { os.Chmod(p, 0o600) }
	defer func() { headRead = nil }()
	if text, read := readWordText(files[0], "", o); read {
		t.Errorf("read %q", text)
	}
}

// A label goes only into the database whether it may was asked of: not
// into one a sync put at its path since.
func TestALabelOnADatabaseSwappedSinceAsked(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "beta": 0o755})
	write(t, filepath.Join(f.kb, "beta", "a.md"), "everyone's\n")
	os.Chmod(filepath.Join(f.kb, "beta", "a.md"), 0o644)
	f.ix.Sweep(context.Background(), func(string) {})
	db := filepath.Join(f.ix.P.GufiIndex, "beta", "db.db")
	kb.LabelAsked = func(asked string) {
		// Another database put at its path, as a sync's swap does.
		b, _ := os.ReadFile(asked)
		os.WriteFile(asked+".new", b, 0o600)
		os.Rename(asked+".new", asked)
	}
	defer func() { kb.LabelAsked = nil }()
	r := kb.Roots{KBRoot: f.kb, IndexBase: f.base, IndexDir: f.ix.P.IndexDir, GufiIndex: f.ix.P.GufiIndex}
	tags := &kb.Tags{Roots: r, Overlay: &kb.Overlay{Roots: r}, Indexer: kb.NoIndexer{}}
	if _, err := tags.Apply(context.Background(), []string{"beta/a.md"}, []string{"zqjvlabel"}, nil); err != nil {
		t.Fatal(err)
	}
	if raw(t, db, "zqjvlabel") {
		t.Error("the label went into a database no one asked about")
	}
}
