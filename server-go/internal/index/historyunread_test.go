package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// histBed is a library whose snapshots are taken a second apart.
type histBed struct{ *fixture }

func newHistBed(t *testing.T) *histBed {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("needs a folder this account cannot list")
	}
	b := &histBed{newFixture(t)}
	b.build()
	return b
}

func (b *histBed) build() {
	b.t.Helper()
	if j := b.finished(mustBuild(b.t, b.ix).ID); j.State != "done" {
		b.t.Fatal(*j.Error)
	}
}

func (b *histBed) sync() { b.ix.Sweep(context.Background(), func(string) {}) }

func (b *histBed) close(rel string) func() {
	p := filepath.Join(b.kb, rel)
	os.Chmod(p, 0)
	open := func() { os.Chmod(p, 0o755) }
	b.t.Cleanup(open)
	return open
}

func (b *histBed) take() *snapshot {
	b.t.Helper()
	for {
		// A snapshot is named by its second.
		if _, err := os.Stat(b.ix.History.fileFor(fmt.Sprint(time.Now().Unix()))); err != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	m, err := b.ix.History.Capture(context.Background())
	if err != nil {
		b.t.Fatal(err)
	}
	s, err := b.ix.History.readParsed(m.ID)
	if err != nil {
		b.t.Fatal(err)
	}
	if s.Files != len(s.Entries) {
		b.t.Fatalf("%d files said, %d there", s.Files, len(s.Entries))
	}
	return s
}

func (b *histBed) diff(from, to *snapshot, want diffCounts) diffOut {
	b.t.Helper()
	d, err := b.ix.History.diff(from.ID, to.ID)
	if err != nil || d.Counts != want {
		b.t.Fatalf("%+v, not %+v %v\n%+v", d.Counts, want, err, d)
	}
	return d
}

func keptFiles(b *histBed) []string {
	got, _ := filepath.Glob(filepath.Join(b.ix.History.dir, "*"+keptEnd))
	return got
}

// A folder that could not be read is named, with its files as last known, in
// the snapshot and in what is said of it, and is not taken for deleted: where
// a sync kept its part of the index and where a whole build left it out.
func TestAFolderNotReadIsNotDeletedInHistory(t *testing.T) {
	for name, build := range map[string]bool{"synced": false, "built whole": true} {
		t.Run(name, func(t *testing.T) {
			b := newHistBed(t)
			pass := b.sync
			if build {
				pass = b.build
			}
			first := b.take()
			open := b.close("beta")
			write(t, filepath.Join(b.kb, "alpha", "new.md"), "new\n")
			pass()
			second := b.take()
			if len(second.NotRead) != 1 || second.NotRead[0].Path != "beta" || second.NotRead[0].Files != 2 || second.NotRead[0].AsOf != first.TakenAt || second.Earlier != 2 {
				t.Fatalf("%+v %+v", second.SnapshotMeta, second.NotRead)
			}
			d := b.diff(first, second, diffCounts{Added: 1})
			if len(d.NotRead) != 1 || d.NotRead[0] != (notReadLine{Path: "beta", Files: 2, AsOf: first.TakenAt}) {
				t.Fatalf("%+v", d.NotRead)
			}
			// Another pass, and the files stay as of the first.
			write(t, filepath.Join(b.kb, "alpha", "newer.md"), "newer\n")
			pass()
			third := b.take()
			if third.NotRead[0] != (NotRead{Path: "beta", Files: 2, Bytes: second.NotRead[0].Bytes, AsOf: first.TakenAt, Kept: second.NotRead[0].Kept}) {
				t.Fatalf("%+v", third.NotRead)
			}
			if n := len(keptFiles(b)); build != (n == 1) || n > 1 {
				t.Fatalf("%d files of files last known", n)
			}
			l, err := b.ix.History.level(third.ID, "")
			if i := slices.IndexFunc(l.Dirs, func(d levelDir) bool { return d.Name == "beta" }); err != nil || i < 0 || !l.Dirs[i].NotRead || l.Dirs[i].Files != 2 || l.Dirs[i].AsOf != first.TakenAt {
				t.Fatalf("%+v", l)
			}
			if l, _ := b.ix.History.level(third.ID, "beta/inner"); l.NotRead == nil || l.NotRead.Path != "beta" || len(l.Files) != 1 {
				t.Fatalf("%+v", l)
			}

			// Read again: what changed since is said, and from when.
			open()
			os.Remove(filepath.Join(b.kb, "beta", "note.md"))
			pass()
			fourth := b.take()
			if len(fourth.NotRead) != 0 || fourth.Earlier != 0 {
				t.Fatalf("%+v", fourth.NotRead)
			}
			d = b.diff(third, fourth, diffCounts{Removed: 1})
			if len(d.NotRead) != 1 || !d.NotRead[0].Then || d.NotRead[0].AsOf != first.TakenAt {
				t.Fatalf("%+v", d.NotRead)
			}

			// The files last known go with the last snapshot that names them.
			b.ix.History.delete(second.ID)
			b.ix.History.dropKept()
			if s, err := b.ix.History.readParsed(third.ID); err != nil || len(s.Entries) != third.Files {
				t.Fatalf("%v", err)
			}
			b.ix.History.delete(third.ID)
			b.ix.History.dropKept()
			if left := keptFiles(b); len(left) != 0 {
				t.Fatalf("left: %v", left)
			}
		})
	}
}

// A file that moved out of a folder not read since is moved, not added.
func TestAFileMovedOutOfAFolderNotRead(t *testing.T) {
	b := newHistBed(t)
	first := b.take()
	os.Rename(filepath.Join(b.kb, "beta", "note.md"), filepath.Join(b.kb, "alpha", "moved.md"))
	b.close("beta")
	b.build()
	d := b.diff(first, b.take(), diffCounts{Renamed: 1})
	if d.Renamed[0].From != "beta/note.md" || d.Renamed[0].To != "alpha/moved.md" {
		t.Fatalf("%+v", d.Renamed)
	}
}

// A folder never read is named in the snapshot, and no comparison has a line
// for it. Once it is read, its files are not new.
func TestAFolderNeverReadInHistory(t *testing.T) {
	b := newHistBed(t)
	write(t, filepath.Join(b.kb, "private", "own.md"), "own\n")
	open := b.close("private")
	b.build()
	one := b.take()
	if len(one.NotRead) != 1 || one.NotRead[0] != (NotRead{Path: "private"}) {
		t.Fatalf("%+v", one.NotRead)
	}
	write(t, filepath.Join(b.kb, "alpha", "new.md"), "new\n")
	b.sync()
	two := b.take()
	if d := b.diff(one, two, diffCounts{Added: 1}); len(d.NotRead) != 0 {
		t.Fatalf("%+v", d.NotRead)
	}
	open()
	b.build()
	if d := b.diff(two, b.take(), diffCounts{}); len(d.NotRead) != 1 || d.NotRead[0] != (notReadLine{Path: "private", Files: 1, Then: true, New: true}) {
		t.Fatalf("%+v", d.NotRead)
	}
}

// Of more folders than a snapshot names, those with files come first, and a
// file gone that may be in one of the rest is not removed.
func TestMoreFoldersNotReadThanASnapshotNames(t *testing.T) {
	was := notReadMax
	notReadMax = 1
	t.Cleanup(func() { notReadMax = was })
	b := newHistBed(t)
	write(t, filepath.Join(b.kb, "alpha", "old.md"), "old\n")
	b.sync()
	first := b.take()
	b.close("beta")
	write(t, filepath.Join(b.kb, "a-private", "own.md"), "own\n")
	b.close("a-private")
	os.Remove(filepath.Join(b.kb, "alpha", "old.md"))
	b.build()
	second := b.take()
	if len(second.NotRead) != 1 || second.NotRead[0].Path != "beta" || second.NotReadMore != 1 {
		t.Fatalf("%+v %d", second.NotRead, second.NotReadMore)
	}
	// alpha has a file still, so old.md is gone.
	b.diff(first, second, diffCounts{Removed: 1})
	os.RemoveAll(filepath.Join(b.kb, "alpha"))
	b.build()
	if d := b.diff(first, b.take(), diffCounts{}); d.Unsure != 2 {
		t.Fatalf("%+v", d)
	}
}

// Two snapshots from before the record compare as they did; one of them with
// a later one goes by what that one names.
func TestHistoryFromBeforeTheRecord(t *testing.T) {
	dir := t.TempDir()
	h := &History{dir: dir, keep: 30}
	writeSnap(t, dir, "100", `{"id":"100","takenAt":100,"files":3,"bytes":30,"disk":0,"entries":[`+entriesJSON(3, 10)+`]}`)
	writeSnap(t, dir, "200", `{"id":"200","takenAt":200,"files":1,"bytes":10,"disk":0,"entries":[`+entriesJSON(1, 10)+`]}`)
	writeSnap(t, dir, "300", `{"id":"300","takenAt":300,"files":1,"bytes":10,"disk":0,"notRead":[{"path":"d1","files":0,"bytes":0}],"entries":[`+entriesJSON(1, 10)+`]}`)
	if d, err := h.diff("100", "200"); err != nil || d.Counts.Removed != 2 || len(d.NotRead) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	if d, err := h.diff("100", "300"); err != nil || d.Counts.Removed != 1 || len(d.NotRead) != 1 || d.NotRead[0] != (notReadLine{Path: "d1", Files: 1, AsOf: 100}) {
		t.Fatalf("%+v %v", d, err)
	}
}

// With the library's own folder not read no snapshot is taken, and the
// page's own read says why.
func TestNoSnapshotOfALibraryNotRead(t *testing.T) {
	b := newHistBed(t)
	b.take()
	b.close("")
	b.sync()
	if code, body, _ := b.do("POST", "/api/kb/history/capture", nil); code != 409 || !strings.Contains(fmt.Sprint(body["error"]), "could not be read") {
		t.Fatalf("%d %v", code, body)
	}
	if _, body, _ := b.do("GET", "/api/kb/history", nil); !strings.Contains(fmt.Sprint(body["waits"]), "no snapshot is taken") || len(body["snapshots"].([]any)) != 1 {
		t.Fatalf("%v", body)
	}
}

// A folder of the index that could not be read is as one of the library.
// Where its database is damaged no snapshot is taken, and it is said why.
func TestAnIndexFolderNotReadInHistory(t *testing.T) {
	b := newHistBed(t)
	first := b.take()
	dir := filepath.Join(b.ix.P.GufiIndex, "beta")
	os.Chmod(dir, 0)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	second := b.take()
	if len(second.NotRead) != 1 || second.NotRead[0].Path != "beta" || second.NotRead[0].Files != 2 {
		t.Fatalf("%+v", second.NotRead)
	}
	b.diff(first, second, diffCounts{})
	os.Chmod(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "db.db"), []byte(strings.Repeat("no database ", 100)), 0o644)
	if code, body, _ := b.do("POST", "/api/kb/history/capture", nil); code != 409 || !strings.Contains(fmt.Sprint(body["error"]), "damaged (beta)") {
		t.Fatalf("%d %v", code, body)
	}
}

// What a snapshot names is as the last pass left it, a sync or a build: a
// folder open again and read by either is named no more, by the record the
// Library page and the labels read too, and one closed since is.
func TestTheRecordOfFoldersNotReadFollowsEveryPass(t *testing.T) {
	passes := map[string]func(*histBed) func(){
		"sync":   func(b *histBed) func() { return b.sync },
		"build":  func(b *histBed) func() { return b.build },
		"folder": func(b *histBed) func() { return func() { b.ix.IndexDir(context.Background(), "beta") } },
	}
	for _, order := range [][2]string{{"sync", "build"}, {"build", "sync"}, {"sync", "folder"}, {"build", "folder"}} {
		t.Run(order[0]+" then "+order[1], func(t *testing.T) {
			b := newHistBed(t)
			write(t, filepath.Join(b.kb, "gamma", "g.md"), "g\n")
			b.sync()
			b.take()
			open := b.close("beta")
			b.close("gamma")
			passes[order[0]](b)()
			if s := b.take(); len(s.NotRead) != 2 {
				t.Fatalf("closed: %+v", s.NotRead)
			}
			open()
			passes[order[1]](b)()
			if s := b.take(); len(s.NotRead) != 1 || s.NotRead[0].Path != "gamma" {
				t.Fatalf("beta open again: %+v", s.NotRead)
			}
			if d := b.ix.ReadDenied(); d == nil || len(d.Folders) != 1 || d.Folders[0] != filepath.Join(b.kb, "gamma") {
				t.Fatalf("the record: %+v", d)
			}
		})
	}
}

// A folder closed since the last look, of which only the one above it was
// indexed again, is recorded: the index has lost it.
func TestAFolderClosedBeforeThePassOverItsParent(t *testing.T) {
	b := newHistBed(t)
	first := b.take()
	b.close("beta/inner")
	b.ix.IndexDir(context.Background(), "beta")
	second := b.take()
	if len(second.NotRead) != 1 || second.NotRead[0].Path != "beta/inner" {
		t.Fatalf("%+v", second.NotRead)
	}
	b.diff(first, second, diffCounts{})
}

// A folder open again that the index has not yet stays named until it has:
// its files are not gone meanwhile.
func TestAFolderOpenAgainStaysNamedUntilItIsIndexed(t *testing.T) {
	b := newHistBed(t)
	first := b.take()
	open := b.close("beta")
	b.build()
	open()
	b.ix.scanKbDirs()
	second := b.take()
	b.diff(first, second, diffCounts{})
	b.sync()
	if s := b.take(); len(s.NotRead) != 0 || s.Files != first.Files {
		t.Fatalf("%+v", s.NotRead)
	}
	if b.ix.ReadDenied() != nil {
		t.Fatal("still recorded")
	}
}

// With nothing refused, a build leaves no record.
func TestABuildThatReadAllLeavesNoRecordOfFoldersNotRead(t *testing.T) {
	b := newHistBed(t)
	open := b.close("beta")
	b.sync()
	if b.ix.ReadDenied() == nil {
		t.Fatal("no record of a closed folder")
	}
	open()
	b.build()
	if d := b.ix.ReadDenied(); d != nil {
		t.Fatalf("%+v", d)
	}
	if s := b.take(); len(s.NotRead) != 0 {
		t.Fatalf("%+v", s.NotRead)
	}
}

// A damaged index is read once for its refusal, until it or the damaged
// folder is another.
func TestADamagedIndexIsRefusedWithoutReadingItAgain(t *testing.T) {
	b := newHistBed(t)
	db := filepath.Join(b.ix.P.GufiIndex, "beta", "db.db")
	good, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Repeat("no database ", 100)), 0o644)
	waits := func() string {
		_, body, _ := b.do("GET", "/api/kb/history", nil)
		s, _ := body["waits"].(string)
		return s
	}
	first := waits()
	if !strings.Contains(first, "damaged (beta)") {
		t.Fatalf("%q", first)
	}
	was := b.ix.History.refused
	if second := waits(); second != first || b.ix.History.refused != was {
		t.Fatalf("%q, read again: %v", second, b.ix.History.refused != was)
	}
	os.WriteFile(db, good, 0o644)
	if w := waits(); w != "" || len(b.ix.History.List()) != 1 {
		t.Fatalf("whole again: %q", w)
	}
}

// Two that ask at once whether a snapshot is due take one.
func TestTwoAskingAtOnceTakeOneSnapshot(t *testing.T) {
	b := newHistBed(t)
	took := make(chan bool, 4)
	for range cap(took) {
		go func() {
			m, err := b.ix.History.CaptureIfStale(context.Background())
			took <- err == nil && m != nil
		}()
	}
	n := 0
	for range cap(took) {
		if <-took {
			n++
		}
	}
	if n != 1 || len(b.ix.History.List()) != 1 {
		t.Fatalf("%d taken, %d there", n, len(b.ix.History.List()))
	}
	// One asked for meanwhile counts as well.
	b.ix.History.delete(b.ix.History.List()[0].ID)
	m, err := b.ix.History.capture(context.Background(), func() bool {
		if b.ix.History.taking.TryLock() {
			t.Error("asked with no lock held")
		}
		return false
	})
	if m != nil || err != nil || len(b.ix.History.List()) != 0 {
		t.Fatalf("%v %v", m, err)
	}
}

// A folder not read before and deleted since has its files removed, and is
// said to have none.
func TestAFolderNotReadAndThenDeleted(t *testing.T) {
	b := newHistBed(t)
	first := b.take()
	open := b.close("beta")
	b.build()
	second := b.take()
	open()
	os.RemoveAll(filepath.Join(b.kb, "beta"))
	b.build()
	d := b.diff(second, b.take(), diffCounts{Removed: 2})
	if len(d.NotRead) != 1 || d.NotRead[0] != (notReadLine{Path: "beta", Files: 2, AsOf: first.TakenAt, Then: true, Gone: true}) {
		t.Fatalf("%+v", d.NotRead)
	}
}

// A file of History is written beside and put in place: one that cannot be
// leaves what is there, and what a stop left beside is removed.
func TestAFileOfHistoryIsPutInPlaceWhole(t *testing.T) {
	b := newHistBed(t)
	one := b.take()
	dir := b.ix.History.dir
	left := filepath.Join(dir, "5"+keptEnd+tmpEnd)
	write(t, left, "a part")
	if n := len(b.ix.History.List()); n != 1 {
		t.Fatalf("%d snapshots", n)
	}
	file := b.ix.History.fileFor(one.ID)
	was, _ := os.ReadFile(file)
	os.Mkdir(file+tmpEnd, 0o755)
	write(t, filepath.Join(file+tmpEnd, "x"), "in the way")
	if err := writeGz(file, one); err == nil {
		t.Fatal("no error")
	}
	if now, _ := os.ReadFile(file); string(now) != string(was) {
		t.Fatal("the one there is another")
	}
	os.RemoveAll(file + tmpEnd)
	b.take()
	if exists(left) {
		t.Fatal("a part is left")
	}
}
