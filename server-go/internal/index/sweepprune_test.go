package index

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A process's first sweep prunes the whole caches beside its folders: the
// entries of files gone and temporary files an hour old leave, the rest
// stay, and the sweep ends once they are pruned. A prune that fails fails
// the sweep, after its folders.
func TestASweepPrunesTheCachesBesideItsFolders(t *testing.T) {
	f := newFixture(t)
	// An office file never indexed (node_modules is skipped) keeps its
	// preview.
	write(t, filepath.Join(f.kb, "node_modules", "x", "deck.pptx"), "a deck")
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s %v", j.State, *j.Error)
	}
	ext, roots := f.ix.P.ExtractCache, kb.Roots{IndexBase: f.ix.P.IndexBase}
	made := roots.Renderings("")
	gone := []string{
		filepath.Join(ext, "alpha", "gone.pdf.txt"),
		filepath.Join(ext, "alpha", "old.tmp"),
		filepath.Join(made, "office", "alpha", "gone.pdf"),
		filepath.Join(made, "models", "old.tmp"),
	}
	kept := []string{
		filepath.Join(ext, "alpha", "note.md.txt"),
		filepath.Join(ext, "alpha", "new.tmp"),
		filepath.Join(made, "office", "node_modules", "x", "deck.pdf"),
		filepath.Join(made, "models", "m.json"),
		// Another library's are by its own files' paths.
		filepath.Join(roots.Renderings("u-space-studio@aaaa"), "office", "alpha", "gone.pdf"),
	}
	hourAgo := time.Now().Add(-61 * time.Minute)
	for _, p := range append(slices.Clone(gone), kept...) {
		write(t, p, "cached")
		if strings.HasSuffix(p, "old.tmp") {
			os.Chtimes(p, hourAgo, hourAgo)
		}
	}
	change := func(file, text string) {
		t.Helper()
		write(t, filepath.Join(f.kb, file), text)
		later := time.Now().Add(2 * time.Second)
		os.Chtimes(filepath.Join(f.kb, file), later, later)
	}
	synced := func(rel, word string) bool {
		c, err := sql.Open("sqlite", "file:"+filepath.Join(f.ix.P.GufiIndex, rel, "db.db")+"?mode=ro")
		if err != nil {
			return false
		}
		defer c.Close()
		var n int
		return c.QueryRow("SELECT count(*) FROM words WHERE wordf LIKE ?", "%"+word+"%").Scan(&n) == nil && n > 0
	}

	release := make(chan struct{})
	began := make(chan struct{}, 1)
	pruneStarted = func() {
		began <- struct{}{}
		<-release
	}
	t.Cleanup(func() { pruneStarted = nil })
	change("alpha/note.md", "now about the bilbyfish\n")
	swept := make(chan []string, 1)
	go func() { swept <- f.ix.Sweep(context.Background(), func(string) {}) }()
	select {
	case <-began:
	case <-time.After(30 * time.Second):
		t.Fatal("the sweep did not prune the caches")
	}
	for end := time.Now().Add(30 * time.Second); !synced("alpha", "bilbyfish"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			close(release)
			t.Fatal("the folder was not synced while the caches were pruned")
		}
	}
	select {
	case <-swept:
		close(release)
		t.Fatal("the sweep ended before its prune")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case changes := <-swept:
		if !slices.Contains(changes, "alpha") {
			t.Fatalf("the sweep's changes: %v", changes)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the sweep did not end")
	}
	for _, p := range gone {
		if exists(p) {
			t.Errorf("%s was not pruned", p)
		}
	}
	for _, p := range kept {
		if !exists(p) {
			t.Errorf("%s was pruned", p)
		}
	}

	pruneStarted = func() { panic("the prune broke") }
	f.ix.mu.Lock()
	f.ix.prunedAll = time.Now().Add(-pruneAllEvery)
	f.ix.mu.Unlock()
	change("beta/note.md", "now about the quollfish\n")
	f.ix.Sweep(context.Background(), func(string) {})
	f.ix.mu.Lock()
	last := f.ix.lastFinished
	f.ix.mu.Unlock()
	if last == nil || last.State != "error" || last.Error == nil || !strings.Contains(*last.Error, "internal error: the prune broke") {
		t.Fatalf("a sweep whose prune failed: %+v", last)
	}
	if !synced("beta", "quollfish") {
		t.Fatal("a sweep whose prune failed did not sync its folder")
	}
}

// A sweep prunes the caches of the folders it syncs and of those gone, and
// the whole caches once an hour: what no sync covers waits for that.
func TestASweepPrunesItsFoldersCachesAndTheWholeHourly(t *testing.T) {
	f := newFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s %v", j.State, *j.Error)
	}
	f.ix.mu.Lock()
	f.ix.prunedAll = time.Now()
	f.ix.mu.Unlock()
	alls := 0
	pruneStarted = func() { alls++ }
	t.Cleanup(func() { pruneStarted = nil })
	ext, roots := f.ix.P.ExtractCache, kb.Roots{IndexBase: f.ix.P.IndexBase}
	made := roots.Renderings("")
	now := []string{
		filepath.Join(ext, "alpha", "gone.pdf.txt"),
		filepath.Join(ext, "alpha", "old.tmp"),
		filepath.Join(made, "office", "alpha", "gone.pdf"),
		filepath.Join(ext, "beta", "gone.pdf.txt"),
		filepath.Join(ext, "beta", "inner", "note.md.txt"),
		filepath.Join(made, "office", "beta", "inner", "gone.pdf"),
		filepath.Join(made, "models", "alpha", "old.tmp"),
	}
	hourly := []string{
		filepath.Join(ext, "gone-top.md.txt"),
		filepath.Join(ext, "old.tmp"),
		filepath.Join(ext, "alpha", "sub", "gone.pdf.txt"),
		filepath.Join(made, "office", "node_modules", "x", "gone.pdf"),
		filepath.Join(made, "models", "old.tmp"),
	}
	kept := []string{
		filepath.Join(ext, "alpha", "note.md.txt"),
		filepath.Join(ext, "alpha", "new.tmp"),
		filepath.Join(ext, "README.md.txt"),
		filepath.Join(made, "models", "alpha", "m.json"),
		// Another library's are by its own files' paths.
		filepath.Join(roots.Renderings("u-space-studio@aaaa"), "office", "alpha", "gone.pdf"),
	}
	hourAgo := time.Now().Add(-61 * time.Minute)
	for _, p := range slices.Concat(now, hourly, kept) {
		write(t, p, "cached")
		if strings.HasSuffix(p, "old.tmp") {
			os.Chtimes(p, hourAgo, hourAgo)
		}
	}
	later := func(file string) {
		t.Helper()
		at := time.Now().Add(2 * time.Second)
		if err := os.Chtimes(filepath.Join(f.kb, file), at, at); err != nil {
			t.Fatal(err)
		}
	}
	check := func(gone, there []string) {
		t.Helper()
		for _, p := range gone {
			if exists(p) {
				t.Errorf("%s was not pruned", p)
			}
		}
		for _, p := range there {
			if !exists(p) {
				t.Errorf("%s was pruned", p)
			}
		}
	}

	write(t, filepath.Join(f.kb, "alpha", "note.md"), "now about the bilbyfish\n")
	later("alpha/note.md")
	if err := os.RemoveAll(filepath.Join(f.kb, "beta", "inner")); err != nil {
		t.Fatal(err)
	}
	later("beta")
	f.ix.Sweep(context.Background(), func(string) {})
	f.ix.mu.Lock()
	changes := slices.Clone(f.ix.status.LastChanges)
	f.ix.mu.Unlock()
	for _, rel := range []string{"alpha", "beta", "beta/inner (removed)"} {
		if !slices.Contains(changes, rel) {
			t.Fatalf("the sweep's changes %v lack %s", changes, rel)
		}
	}
	check(now, slices.Concat(hourly, kept))
	if alls != 0 {
		t.Fatalf("the whole caches were pruned %d times within the hour", alls)
	}

	f.ix.mu.Lock()
	f.ix.prunedAll = time.Now().Add(-pruneAllEvery)
	f.ix.mu.Unlock()
	write(t, filepath.Join(f.kb, "alpha", "note.md"), "now about the numbatfish\n")
	later("alpha/note.md")
	f.ix.Sweep(context.Background(), func(string) {})
	check(hourly, kept)
	if alls != 1 {
		t.Fatalf("the whole caches were pruned %d times an hour on, want 1", alls)
	}
	// A file added at the top changes the top folder, whose cache entries
	// of files gone leave without the whole caches pruned again.
	top := filepath.Join(ext, "gone-again.md.txt")
	write(t, top, "cached")
	write(t, filepath.Join(f.kb, "added.md"), "about the dunnartfish\n")
	later(".")
	f.ix.Sweep(context.Background(), func(string) {})
	check([]string{top}, kept)
	if alls != 1 {
		t.Fatalf("the whole caches were pruned %d times, want 1 within the hour of the last", alls)
	}
}

// Stopping a sweep stops its prune of the whole caches, which can take
// minutes over a large cache and holds every queued job behind it; the
// next sweep prunes them.
func TestStoppingASweepStopsItsPrune(t *testing.T) {
	f := newFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s %v", j.State, *j.Error)
	}
	gone := filepath.Join(f.ix.P.ExtractCache, "gone-top.md.txt")
	write(t, gone, "cached")
	f.ix.mu.Lock()
	f.ix.prunedAll = time.Now().Add(-pruneAllEvery)
	f.ix.mu.Unlock()
	change := func(file, text string) {
		t.Helper()
		write(t, filepath.Join(f.kb, file), text)
		later := time.Now().Add(2 * time.Second)
		os.Chtimes(filepath.Join(f.kb, file), later, later)
	}

	release := make(chan struct{})
	began := make(chan struct{}, 1)
	pruneStarted = func() {
		began <- struct{}{}
		<-release
	}
	t.Cleanup(func() { pruneStarted = nil })
	change("alpha/note.md", "now about the bilbyfish\n")
	swept := make(chan struct{})
	go func() {
		f.ix.Sweep(context.Background(), func(string) {})
		close(swept)
	}()
	select {
	case <-began:
	case <-time.After(30 * time.Second):
		close(release)
		t.Fatal("the sweep did not prune the whole caches")
	}
	f.ix.CancelAll()
	close(release)
	select {
	case <-swept:
	case <-time.After(60 * time.Second):
		t.Fatal("the stopped sweep did not end")
	}
	f.ix.mu.Lock()
	last := f.ix.lastFinished
	f.ix.mu.Unlock()
	if last == nil || last.State != "cancelled" {
		t.Fatalf("the stopped sweep: %+v", last)
	}
	if !exists(gone) {
		t.Fatal("the prune walked on after its sweep was stopped")
	}

	pruneStarted = nil
	change("beta/note.md", "now about the quollfish\n")
	f.ix.Sweep(context.Background(), func(string) {})
	if exists(gone) {
		t.Fatal("the next sweep did not prune what the stopped one left")
	}
}

// Another main folder, and the main index deleted, take the main library's
// renderings with them and leave another library's.
func TestTheMainFoldersRenderingsGoWithIt(t *testing.T) {
	f := newFixture(t)
	roots := kb.Roots{IndexBase: f.ix.P.IndexBase}
	theirs := filepath.Join(roots.Renderings("u-space-studio@aaaa"), "office", "a.pdf")
	write(t, theirs, "theirs")
	mains := []string{filepath.Join(roots.Renderings(""), "office", "a.pdf"), filepath.Join(roots.Renderings(""), "pages", "a.pdf", "p1.png"), roots.ModelCachePath("", "a.stl")}
	put := func() {
		for _, p := range mains {
			write(t, p, "main's")
		}
	}
	check := func(when string) {
		t.Helper()
		for _, p := range mains {
			if exists(p) {
				t.Errorf("%s: %s is left", when, p)
			}
		}
		if !exists(theirs) {
			t.Errorf("%s: another library's went", when)
		}
	}
	put()
	write(t, f.ix.P.RootMark, filepath.Join(t.TempDir(), "before")+"\n")
	if err := f.ix.ReconcileFolder(func(string) {}); err != nil {
		t.Fatal(err)
	}
	check("another main folder")
	put()
	j, err := f.ix.StartDelete()
	if err != nil {
		t.Fatal(err)
	}
	if d := f.finished(j.ID); d.State != "done" {
		t.Fatalf("%v", d)
	}
	check("index deleted")
}
