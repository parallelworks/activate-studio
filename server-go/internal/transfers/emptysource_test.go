package transfers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// emptySourceSaid is the refusal of a sync with deleteExtra from a source
// with no files, for the source named so and n files at the destination.
func emptySourceSaid(source, deletes string) string {
	return "The source, " + source + ", has no files, so this sync would delete " + deletes + " at the destination. " +
		"If it is on a drive that is not connected, connect the drive and plan again. To empty the destination, delete its files there."
}

// A sync with deleteExtra whose source lists no file at all, a drive not
// connected most likely, would delete every file at the destination: it is
// refused when it is planned, and again where the source went between the
// plan and its start. A file manager's own files count as none. Without
// the tick, or with nothing to delete, it is planned as before.
func TestASyncFromAnEmptySourceDeletesNothing(t *testing.T) {
	r := newRig(t)
	drive := filepath.Join(r.hostA, "drive")
	os.MkdirAll(filepath.Join(drive, "empty-sub"), 0o755)
	write(t, filepath.Join(drive, "desktop.ini"), "[.ShellClassInfo]")
	write(t, filepath.Join(drive, ".DS_Store"), "x")
	mirror := filepath.Join(r.kb, "mirror")
	for _, f := range []string{"a.txt", "b.txt", "sub/c.txt"} {
		write(t, filepath.Join(mirror, f), "kept "+f)
	}
	q := req(ActionSync, "saved:a", []string{"drive"}, "library:kb", "mirror")
	if p := r.mustPlan(single, q); p.DeletesCount != 0 {
		t.Fatalf("without the tick %+v", p)
	}
	q.Options.DeleteExtra = true
	_, err := r.plan(single, q)
	if statusOf(err) != 400 || messageOf(err) != emptySourceSaid("drive in Host A", "all 3 files") {
		t.Fatalf("an empty source that deletes: %v", err)
	}
	// The whole location as the source is named by its label.
	whole := req(ActionSync, "saved:b", []string{""}, "library:kb", "mirror")
	whole.Options.DeleteExtra = true
	if _, err := r.plan(single, whole); messageOf(err) != emptySourceSaid("Host B", "all 3 files") {
		t.Fatalf("an empty location: %v", err)
	}
	// One file at the destination.
	one := req(ActionSync, "saved:a", []string{"drive"}, "library:kb", "mirror/sub")
	one.Options.DeleteExtra = true
	if _, err := r.plan(single, one); messageOf(err) != emptySourceSaid("drive in Host A", "the only file") {
		t.Fatalf("one file to delete: %v", err)
	}
	// Nothing to delete: planned as before.
	os.MkdirAll(filepath.Join(r.kb, "blank"), 0o755)
	blank := req(ActionSync, "saved:a", []string{"drive"}, "library:kb", "blank")
	blank.Options.DeleteExtra = true
	if p := r.mustPlan(single, blank); p.DeletesCount != 0 || p.Files != 1 {
		t.Fatalf("nothing to delete %+v", p)
	}

	// A plan made while the drive was there, of a destination that has only
	// files the source does not: the drive goes before the start, and the
	// start lists again and refuses. Nothing is deleted.
	write(t, filepath.Join(drive, "new.txt"), "new")
	p := r.mustPlan(single, q)
	if p.Files != 2 || p.DeletesCount != 3 { // new.txt and desktop.ini
		t.Fatalf("plan with the drive there %+v", p)
	}
	os.Remove(filepath.Join(drive, "new.txt"))
	if _, err := r.s.Start(context.Background(), single, p.ID, ByUser, ""); messageOf(err) != emptySourceSaid("drive in Host A", "all 3 files") {
		t.Fatalf("started after the drive went: %v", err)
	}
	for _, f := range []string{"a.txt", "b.txt", "sub/c.txt"} {
		read(t, filepath.Join(mirror, f))
	}

	// A library's folder as the source: one a sync holds as empty (a drive
	// not connected) has nothing in it, and is refused as any; one not
	// there at all is refused by its listing, as it was.
	lib := req(ActionSync, "library:ro", []string{""}, "library:kb", "mirror")
	lib.Options.DeleteExtra = true
	if _, err := r.plan(single, lib); messageOf(err) != emptySourceSaid("Reference", "all 3 files") {
		t.Fatalf("an empty library folder: %v", err)
	}
	os.RemoveAll(r.ro)
	if _, err := r.plan(single, lib); err == nil || strings.Contains(messageOf(err), "has no files") {
		t.Fatalf("a library folder not there: %v", err)
	}
	// A source folder not there at all is refused as it was.
	os.RemoveAll(drive)
	if _, err := r.plan(single, q); statusOf(err) != 400 || strings.Contains(messageOf(err), "has no files") {
		t.Fatalf("a source not there: %v", err)
	}
	for _, f := range []string{"a.txt", "b.txt", "sub/c.txt"} {
		read(t, filepath.Join(mirror, f))
	}
}

// A copy library's pull from an empty source still empties the copy: it
// is the Studio's own, and the next pull brings it back.
func TestAPullFromAnEmptySourceStillDeletes(t *testing.T) {
	r := newRig(t)
	os.MkdirAll(filepath.Join(r.hostA, "share"), 0o755)
	dir := filepath.Join(r.dir, "copy")
	write(t, filepath.Join(dir, "a.txt"), "alpha")
	res, err := r.s.Pull(context.Background(), single, PullRequest{Location: "saved:a", Path: "share", LibraryID: "share", Label: "Share", Dir: dir})
	if err != nil || res.Deleted != 1 {
		t.Fatalf("pull %+v %v", res, err)
	}
	gone(t, filepath.Join(dir, "a.txt"))
}

// The same refusal from a host reached over SFTP alone.
func TestASyncFromAnEmptySFTPFolderDeletesNothing(t *testing.T) {
	_, run, dir := sftpFS(t)
	drop := filepath.Join(dir, "drop")
	os.MkdirAll(filepath.Join(drop, "drive"), 0o755)
	kb := filepath.Join(dir, "kb")
	write(t, filepath.Join(kb, "mirror", "a.txt"), "a")
	write(t, filepath.Join(kb, "mirror", "b.txt"), "b")
	set := DefaultSettings()
	set.SavedLocations = []SavedLocation{{ID: "drop", Label: "Drop", Host: "drop@files.example.com", Root: drop}}
	shell := func(site, key string) ([]string, []string, error) { return []string{"false"}, nil, nil }
	s := New(Deps{IndexBase: filepath.Join(dir, "ix"), Getenv: func(string) string { return "" }, Runner: run, Shell: shell,
		Libraries: func(context.Context, Viewer) []LibraryLoc {
			return []LibraryLoc{{ID: "kb", Label: "Knowledge base", Writable: true, Reindexed: true, FS: &LocalFS{Dir: kb}}}
		},
		Settings: &MemorySettings{S: set}, Index: &recIndex{}})
	r := &rig{t: t, s: s, ix: &recIndex{}}
	q := req(ActionSync, "saved:drop", []string{"drive"}, "library:kb", "mirror")
	if p := r.mustPlan(single, q); p.DeletesCount != 0 {
		t.Fatalf("without the tick %+v", p)
	}
	q.Options.DeleteExtra = true
	if _, err := r.plan(single, q); statusOf(err) != 400 || messageOf(err) != emptySourceSaid("drive in Drop", "all 2 files") {
		t.Fatalf("an empty SFTP folder that deletes: %v", err)
	}
	// With a file there, the sync deletes what the source does not have.
	write(t, filepath.Join(drop, "drive", "a.txt"), "a")
	if p := r.mustPlan(single, q); p.DeletesCount != 1 {
		t.Fatalf("with a file %+v", p)
	}
	read(t, filepath.Join(kb, "mirror", "b.txt"))
}
