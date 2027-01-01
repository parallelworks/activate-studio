package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// Nothing at all is nothing but what a file manager or a file system leaves
// in a folder: Finder's and Explorer's own files, and an empty lost+found.
func TestEmptyNow(t *testing.T) {
	root := filepath.Join(t.TempDir(), "drive")
	for _, n := range []string{".DS_Store", ".localized", "desktop.ini", "Thumbs.db", "inner/.DS_Store"} {
		write(t, filepath.Join(root, n), "x")
	}
	if err := os.Mkdir(filepath.Join(root, "lost+found"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".git", "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".git", "HEAD"), "passed over, as the index passes it")
	if !EmptyNow(ScanLatest(root, skipfile.Default)) {
		t.Fatal("a folder with nothing at all in it is not empty")
	}
	if EmptyNow(ScanOne(root, skipfile.Default)) {
		t.Fatal("a scan of one folder alone tells of the tree")
	}
	if EmptyNow(ScanLatest(filepath.Join(root, "not-there"), skipfile.Default)) {
		t.Fatal("a folder not there is empty")
	}
	write(t, filepath.Join(root, "inner", "deep", "a.md"), "a file")
	if EmptyNow(ScanLatest(root, skipfile.Default)) {
		t.Fatal("a folder with a file in it is empty")
	}
	if IndexHolds(filepath.Join(root, "no-index")) {
		t.Fatal("no index holds files")
	}
}

// The main folder found with nothing at all in it and another folder than
// the one indexed, or not there, as a drive not connected leaves it: a sync
// keeps its index as it was, and says so till a sync finds files again,
// with nothing in it indexed again that did not change. Rebuild empties
// it. Emptied by its owner, the same folder, it syncs as before.
func TestTheMainFolderFoundEmptyKeepsItsIndex(t *testing.T) {
	f := newFixture(t)
	said := func() bool { e, _ := f.ix.FolderEmpty(); return e }
	other := func() bool { _, o := f.ix.FolderEmpty(); return o }
	f.build()
	sync := func() []string { return f.ix.Sweep(context.Background(), func(string) {}) }
	sync()
	dbs := func() []string {
		var out []string
		filepath.WalkDir(f.ix.P.GufiIndex, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Name() == "db.db" {
				rel, _ := filepath.Rel(f.ix.P.GufiIndex, p)
				out = append(out, rel)
			}
			return nil
		})
		return out
	}
	before := dbs()
	if len(before) != 4 || !IndexHolds(f.ix.P.GufiIndex) {
		t.Fatalf("the index built: %v", before)
	}
	inner := filepath.Join(f.ix.P.GufiIndex, "beta", "inner", "db.db")
	st, _ := os.Stat(inner)
	innerAt := st.ModTime()

	away := f.kb + "-away"
	if err := os.Rename(f.kb, away); err != nil {
		t.Fatal(err)
	}
	// Not there: kept.
	if got := sync(); len(got) != 0 {
		t.Fatalf("a sync of a main folder not there: %v", got)
	}
	if got := dbs(); len(got) != len(before) {
		t.Fatalf("a main folder not there: %v left of %v", got, before)
	}
	// Empty: kept, and said.
	write(t, filepath.Join(f.kb, ".DS_Store"), "finder")
	if got := sync(); len(got) != 0 {
		t.Fatalf("a sync of a main folder found empty: %v", got)
	}
	if got := dbs(); len(got) != len(before) || !said() || !other() {
		t.Fatalf("a main folder found empty: %v left of %v, said %v, another folder %v", got, before, said(), other())
	}
	sync()
	if !said() {
		t.Fatal("a second sync: not said")
	}

	// Its files back.
	os.RemoveAll(f.kb)
	if err := os.Rename(away, f.kb); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	sync()
	if said() {
		t.Fatal("its files back: still said")
	}
	if got := dbs(); len(got) != len(before) {
		t.Fatalf("its files back: %v of %v", got, before)
	}
	if st, _ := os.Stat(inner); !st.ModTime().Equal(innerAt) {
		t.Fatal("its files back: a folder that did not change was indexed again")
	}

	// Emptied by its owner, then Rebuild: an empty index, and nothing said.
	if err := os.Rename(f.kb, away); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(f.kb, 0o755)
	sync()
	if !said() {
		t.Fatal("emptied: not said")
	}
	f.build()
	sync()
	if said() || IndexHolds(f.ix.P.GufiIndex) {
		t.Fatalf("after Rebuild: said %v, holds %v", said(), IndexHolds(f.ix.P.GufiIndex))
	}
	// Empty from the start of this index: a sync says nothing.
	sync()
	if said() {
		t.Fatal("an index of an empty folder: said")
	}

	// Its owner empties the folder itself: the same folder, so the sync
	// goes on as before and the index follows.
	os.RemoveAll(f.kb)
	if err := os.Rename(away, f.kb); err != nil {
		t.Fatal(err)
	}
	f.build()
	sync()
	if len(dbs()) != len(before) || !IndexHolds(f.ix.P.GufiIndex) {
		t.Fatalf("built again: %v", dbs())
	}
	entries, _ := os.ReadDir(f.kb)
	for _, e := range entries {
		os.RemoveAll(filepath.Join(f.kb, e.Name()))
	}
	sync()
	if said() || IndexHolds(f.ix.P.GufiIndex) || len(dbs()) != 1 {
		t.Fatalf("emptied by its owner: said %v, holds %v, %v", said(), IndexHolds(f.ix.P.GufiIndex), dbs())
	}
}

// HoldOf goes by the top folder's inode: the folder indexed last, emptied,
// is synced; another folder is held, and written in by nothing; where
// either inode is not known, held but written in. A device number changed
// by a restart is not looked at.
func TestHoldOf(t *testing.T) {
	f := newFixture(t)
	f.build()
	f.ix.Sweep(context.Background(), func(string) {})
	ct := LoadCtimes(f.ix.P.SweepState)
	if _, ino := ct.Of(""); ino == 0 {
		t.Fatal("the last pass recorded no inode of the top folder")
	}
	entries, _ := os.ReadDir(f.kb)
	for _, e := range entries {
		os.RemoveAll(filepath.Join(f.kb, e.Name()))
	}
	sc := ScanLatest(f.kb, f.ix.SkipDirs())
	if h := HoldOf(sc, ct, f.ix.P.GufiIndex); h != NoHold {
		t.Fatalf("the folder indexed last, emptied: %v", h)
	}
	other := sc
	other.Ino = map[string]uint64{"": sc.Ino[""] + 1}
	if h := HoldOf(other, ct, f.ix.P.GufiIndex); h != HoldOther {
		t.Fatalf("another folder: %v", h)
	}
	unknown := sc
	unknown.Ino = map[string]uint64{"": 0}
	if h := HoldOf(unknown, ct, f.ix.P.GufiIndex); h != HoldUnknown {
		t.Fatalf("a folder with no inode: %v", h)
	}
	if h := HoldOf(sc, Ctimes{}, f.ix.P.GufiIndex); h != HoldUnknown {
		t.Fatalf("an index from before the inodes were recorded: %v", h)
	}
	// The numbers of a network file system changed by a restart: the
	// index's device numbers move, the inode stays.
	if out, err := exec.Command(filepath.Join(gufiBin, "gufi_sqlite3"), filepath.Join(f.ix.P.GufiIndex, "db.db"), "UPDATE summary SET dev = dev + 7;").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%s %v", out, err)
	}
	if h := HoldOf(sc, ct, f.ix.P.GufiIndex); h != NoHold {
		t.Fatalf("another device number, the same inode: %v", h)
	}
	// A whole folder is never held, whatever is recorded.
	write(t, filepath.Join(f.kb, "a.md"), "a")
	if h := HoldOf(ScanLatest(f.kb, f.ix.SkipDirs()), Ctimes{}, f.ix.P.GufiIndex); h != NoHold {
		t.Fatalf("a folder with a file: %v", h)
	}
}

// A folder in the main folder found with nothing at all in it and another
// folder than the one indexed, as a drive mounted there and not connected
// leaves it: that folder's part of the index is kept as it was, and the
// rest syncs as always. Back, nothing in it is indexed again; emptied in
// place by its owner, it is followed; Update index uses it as it is.
func TestAFolderInTheMainFolderFoundEmptyIsKept(t *testing.T) {
	f := newFixture(t)
	asMounts(t, filepath.Join(f.kb, "beta"))
	f.build()
	sync := func() []string { return f.ix.Sweep(context.Background(), func(string) {}) }
	sync()
	held := func() []HeldFolder { return f.ix.HeldFolders() }
	beta := filepath.Join(f.kb, "beta")
	betaIx := filepath.Join(f.ix.P.GufiIndex, "beta")
	at := func(p string) time.Time { st, _ := os.Stat(p); return st.ModTime() }
	innerAt := at(filepath.Join(betaIx, "inner", "db.db"))

	away := f.kb + "-beta"
	if err := os.Rename(beta, away); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(beta, 0o755)
	time.Sleep(10 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "new.md"), "a new note about a numbat\n")
	got := sync()
	if h := held(); len(h) != 1 || h[0] != (HeldFolder{Rel: "beta", Other: true}) {
		t.Fatalf("beta replaced by an empty folder: held %v", h)
	}
	if !slices.Contains(got, "alpha") || slices.ContainsFunc(got, func(r string) bool { return strings.HasPrefix(r, "beta") }) {
		t.Fatalf("the rest syncs, beta is kept: %v", got)
	}
	if !IndexHolds(betaIx) || !at(filepath.Join(betaIx, "inner", "db.db")).Equal(innerAt) {
		t.Fatal("beta's part of the index was not kept")
	}
	if got := sync(); len(got) != 0 || len(held()) != 1 {
		t.Fatalf("a second sync: %v, held %v", got, held())
	}

	// Back: nothing in it indexed again, and no longer held. The rename
	// back moves beta's own ctime, as a mount does not, so beta's own
	// files are read again; the folder below it is not.
	os.Remove(beta)
	if err := os.Rename(away, beta); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	got = sync()
	if len(held()) != 0 || slices.Contains(got, "beta/inner") {
		t.Fatalf("beta back: held %v, indexed %v", held(), got)
	}
	if !at(filepath.Join(betaIx, "inner", "db.db")).Equal(innerAt) || !IndexHolds(betaIx) {
		t.Fatal("beta back: a folder that did not change was indexed again")
	}

	// Its owner empties it in place: the same folder, followed.
	os.Remove(filepath.Join(beta, "note.md"))
	os.Remove(filepath.Join(beta, "inner", "note.md"))
	time.Sleep(10 * time.Millisecond)
	sync()
	if len(held()) != 0 || IndexHolds(betaIx) {
		t.Fatalf("emptied in place: held %v, its index holds files %v", held(), IndexHolds(betaIx))
	}

	// Made again empty after its files were indexed: held, till Update
	// index uses the folder as it is.
	write(t, filepath.Join(beta, "note.md"), "back again\n")
	time.Sleep(10 * time.Millisecond)
	sync()
	// (Made before the old one is removed, which could hand its inode on.)
	os.Rename(beta, away)
	os.Mkdir(beta, 0o755)
	os.RemoveAll(away)
	time.Sleep(10 * time.Millisecond)
	sync()
	if len(held()) != 1 {
		t.Fatalf("made again empty: held %v", held())
	}
	f.build()
	sync()
	if len(held()) != 0 || IndexHolds(betaIx) {
		t.Fatalf("after Update index: held %v, holds %v", held(), IndexHolds(betaIx))
	}

	// A folder that was no mount, moved aside and made again empty in its
	// place, then deleted and made again: followed both times.
	alpha, old := filepath.Join(f.kb, "alpha"), filepath.Join(f.kb, "alpha-old")
	alphaIx := filepath.Join(f.ix.P.GufiIndex, "alpha")
	if !IndexHolds(alphaIx) {
		t.Fatal("alpha has no index to begin with")
	}
	os.Rename(alpha, old)
	os.Mkdir(alpha, 0o755)
	time.Sleep(10 * time.Millisecond)
	sync()
	if len(held()) != 0 || IndexHolds(alphaIx) || !IndexHolds(filepath.Join(f.ix.P.GufiIndex, "alpha-old")) {
		t.Fatalf("moved aside: held %v, alpha holds %v", held(), IndexHolds(alphaIx))
	}
	write(t, filepath.Join(alpha, "again.md"), "x\n")
	time.Sleep(10 * time.Millisecond)
	sync()
	os.RemoveAll(alpha)
	os.Mkdir(alpha, 0o755)
	time.Sleep(10 * time.Millisecond)
	sync()
	if len(held()) != 0 || IndexHolds(alphaIx) {
		t.Fatalf("deleted and made again: held %v, alpha holds %v", held(), IndexHolds(alphaIx))
	}
}

// asMounts has the scans of a test read each folder in dirs as a drive
// mounted there (SetTestDevices).
func asMounts(t *testing.T, dirs ...string) {
	t.Helper()
	if err := SetTestDevices(dirs...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SetTestDevices() })
}

// The mount record: a scan reads a folder on a device of its own as a
// mount, Save records it in the inodes' file with its mark, and an older
// Studio reads that file as inodes, its folders' unchanged. A record with
// no mark knows no mount; a folder kept keeps the mount recorded.
func TestTheMountRecord(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"nas/deep", "plain"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	asMounts(t, filepath.Join(root, "nas"))
	sc := ScanLatest(root, skipfile.Default)
	if sc.MountOf("nas") != AMount || sc.MountOf("nas/deep") != NotAMount || sc.MountOf("plain") != NotAMount {
		t.Fatalf("scan: %v", sc.Mounts)
	}
	state := filepath.Join(t.TempDir(), "sweep-state.json")
	if err := LoadCtimes(state).Save(sc, nil); err != nil {
		t.Fatal(err)
	}
	ct := LoadCtimes(state)
	if ct.MountOf("nas") != AMount || ct.MountOf("plain") != NotAMount || ct.MountOf("nas/deep") != NotAMount {
		t.Fatalf("recorded: %v %v", ct.mountsRecorded, ct.mounts)
	}
	if _, ino := ct.Of("nas"); ino != sc.Ino["nas"] || len(ct.inos) != len(sc.Ino) {
		t.Fatalf("inodes: %v", ct.inos)
	}
	// As an older Studio reads it.
	b, _ := os.ReadFile(InoPath(state))
	var old map[string]uint64
	if err := json.Unmarshal(b, &old); err != nil || old["nas"] != sc.Ino["nas"] || old["plain"] != sc.Ino["plain"] {
		t.Fatalf("an older Studio reads %v: %v", old, err)
	}
	// Kept: the mount recorded stays, with the drive gone.
	os.Rename(filepath.Join(root, "nas"), filepath.Join(t.TempDir(), "away"))
	os.Mkdir(filepath.Join(root, "nas"), 0o755)
	sc2 := ScanLatest(root, skipfile.Default)
	sc2.Keep([]HeldFolder{{Rel: "nas", Other: true}})
	if err := ct.Save(sc2, nil); err != nil {
		t.Fatal(err)
	}
	if ct := LoadCtimes(state); ct.MountOf("nas") != AMount {
		t.Fatalf("kept: %v", ct.MountOf("nas"))
	}
	// No mark, as an older Studio writes it: no mount is known.
	delete(old, mountsMark)
	b, _ = json.Marshal(map[string]uint64{"nas": old["nas"], "plain": old["plain"]})
	os.WriteFile(InoPath(state), b, 0o644)
	if ct := LoadCtimes(state); ct.MountOf("nas") != MountNotKnown || ct.MountOf("plain") != MountNotKnown {
		t.Fatal("a record with no mark knows mounts")
	}
}

// HeldFolders reads no index on a sync where no folder is empty with its
// inode changed: a folder new since the last pass, one empty at it, and one
// whose inode is the same are passed over before their index is read.
func TestHeldFoldersPassesOver(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"same", "new", "deep/inner"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	write(t, filepath.Join(root, "kept.md"), "x")
	sc := ScanLatest(root, skipfile.Default)
	state := filepath.Join(t.TempDir(), "sweep-state.json")
	ct := LoadCtimes(state)
	inos := map[string]uint64{"": sc.Ino[""], "same": sc.Ino["same"], "deep": sc.Ino["deep"] + 1, "deep/inner": sc.Ino["deep/inner"] + 1}
	ct.inos, ct.saved = inos, map[string]int64{}
	ct.mountsRecorded, ct.mounts = true, map[string]Mount{"deep": AMount}
	// No index at all: nothing held, whatever the inodes say.
	if h := HeldFolders(sc, ct, filepath.Join(t.TempDir(), "ix")); len(h) != 0 {
		t.Fatalf("no index: %v", h)
	}
	// An index that holds a file under deep: deep is held, outermost only.
	ix := t.TempDir()
	makeEntriesDB(t, filepath.Join(ix, "deep", "inner", "db.db"), "a.md")
	makeEntriesDB(t, filepath.Join(ix, "same", "db.db"), "b.md")
	makeEntriesDB(t, filepath.Join(ix, "new", "db.db"), "c.md")
	h := HeldFolders(sc, ct, ix)
	if len(h) != 1 || h[0] != (HeldFolder{Rel: "deep", Other: true}) {
		t.Fatalf("held: %v", h)
	}
	// Kept out of the scan, with all below it.
	sc.Keep(h)
	if _, in := sc.Latest["deep/inner"]; in || slices.Contains(sc.Order, "deep") || !slices.Equal(sc.Kept, []string{"deep"}) {
		t.Fatalf("kept: order %v, kept %v", sc.Order, sc.Kept)
	}
	if !slices.Contains(sc.Untouched(), "deep") {
		t.Fatal("a kept folder is not left untouched")
	}
	// Inodes not recorded (an index from before they were): held, not
	// known to be another folder, so writes go on.
	delete(ct.inos, "deep")
	ct.inos["deep"] = 0
	sc2 := ScanLatest(root, skipfile.Default)
	if h := HeldFolders(sc2, ct, ix); len(h) != 1 || h[0].Other {
		t.Fatalf("inode not known: %v", h)
	}
}

// makeEntriesDB writes a db.db with an entries table naming the files.
func makeEntriesDB(t *testing.T, file string, names ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE entries (name TEXT)"); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if _, err := db.Exec("INSERT INTO entries (name) VALUES (?)", n); err != nil {
			t.Fatal(err)
		}
	}
}

// HeldOnFollow holds by heldBelow's rule: a folder its owner emptied (same
// inode), one new since the last pass, one recorded as no mount, and one
// whose inode was not recorded and that was no mount, are followed. The top folder is read
// even where the scan took it from the record.
func TestHeldOnFollow(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"same", "new", "unknown", "deep/inner"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	write(t, filepath.Join(root, "kept.md"), "x")
	sc := ScanLatest(root, skipfile.Default)
	ct := LoadCtimes(filepath.Join(t.TempDir(), "sweep-state.json"))
	ct.inos = map[string]uint64{"": sc.Ino[""], "same": sc.Ino["same"], "unknown": 0, "deep": sc.Ino["deep"] + 1, "deep/inner": sc.Ino["deep/inner"] + 1}
	ct.saved = map[string]int64{}
	ct.mountsRecorded, ct.mounts = true, map[string]Mount{"deep": AMount, "same": AMount}
	ix := t.TempDir()
	for _, d := range []string{"same", "new", "unknown", "deep/inner"} {
		makeEntriesDB(t, filepath.Join(ix, filepath.FromSlash(d), "db.db"), "a.md")
	}
	makeEntriesDB(t, filepath.Join(ix, "db.db"), "kept.md")
	hold, held := HeldOnFollow(sc, ct, root, ix, skipfile.Default)
	if hold != NoHold || len(held) != 1 || held[0] != (HeldFolder{Rel: "deep", Other: true}) {
		t.Fatalf("held: %v %v", hold, held)
	}
	// deep recorded as no mount: followed. No mount recorded: deep, and
	// unknown whose inode was not recorded either, are kept, not as
	// another folder, so writes go on.
	ct.mounts = map[string]Mount{}
	if _, held := HeldOnFollow(sc, ct, root, ix, skipfile.Default); len(held) != 0 {
		t.Fatalf("no mount: %v", held)
	}
	ct.mountsRecorded = false
	if _, held := HeldOnFollow(sc, ct, root, ix, skipfile.Default); !slices.Equal(held, []HeldFolder{{Rel: "deep"}, {Rel: "unknown"}}) {
		t.Fatalf("mount not known: %v", held)
	}
	ct.mountsRecorded, ct.mounts = true, map[string]Mount{"deep": AMount}
	// No inodes recorded at all: nothing held.
	if hold, held := HeldOnFollow(sc, LoadCtimes(filepath.Join(t.TempDir(), "none.json")), root, ix, skipfile.Default); hold != NoHold || len(held) != 0 {
		t.Fatalf("no record: %v %v", hold, held)
	}
	// The top folder empty with another inode, though the scan says it is
	// the one recorded.
	os.Remove(filepath.Join(root, "kept.md"))
	for _, d := range []string{"same", "new", "unknown", "deep"} {
		os.RemoveAll(filepath.Join(root, d))
	}
	ct.inos[""]++
	if hold, _ := HeldOnFollow(sc, ct, root, ix, skipfile.Default); hold != HoldOther {
		t.Fatalf("the top folder: %v", hold)
	}
	// Its owner emptied it: the inode is the one recorded.
	ct.inos[""]--
	if hold, _ := HeldOnFollow(sc, ct, root, ix, skipfile.Default); hold != NoHold {
		t.Fatalf("emptied by its owner: %v", hold)
	}
}
