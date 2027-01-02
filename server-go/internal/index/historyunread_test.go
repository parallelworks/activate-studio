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
