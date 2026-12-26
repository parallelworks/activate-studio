package index

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// otherProcess is a second server process over the same INDEX_BASE, as far
// as its registration: whether it holds the index lock is not known yet.
func (f *fixture) otherProcess() *fixture {
	f.t.Helper()
	env := map[string]string{"KB_ROOT": f.kb, "INDEX_BASE": f.base, "GUFI_BIN": gufiBin, "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0"}
	for k, v := range testEnv {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		f.t.Fatal(err)
	}
	cfg.Auth.JWKSURL = signIn
	n := &fixture{t: f.t, kb: f.kb, base: f.base, a: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil), mux: http.NewServeMux()}
	Register(n.mux, n.a)
	n.ix = Of(n.a)
	return n
}

// A second Studio on the same INDEX_BASE, or a restart whose old process
// keeps the index lock: until it is known that it does not hold the lock,
// only administrators open the library, as an ordinary start being checked;
// once it is, it is on. Either way it closes nothing, notes nothing and
// says nothing of a look, and the tree the first keeps is as it was.
func TestASecondProcessClosesNothing(t *testing.T) {
	later(t, time.Hour)
	a := rollupFixture(t)
	tree := a.ix.P.GufiIndex
	notes := a.ix.rollFile(tree)
	top, noted := access(t, tree), read(t, notes)
	if top == closed || a.a.FolderState() != app.FoldersOn {
		t.Fatalf("the first: %s, %v", top, a.a.FolderState())
	}
	n := opens(t)
	b := a.otherProcess()
	if b.a.FolderState() != app.FoldersNotKnown || !b.a.FolderChecking() || b.accessView().Looking != checkingLine {
		t.Errorf("before the lock is known: %v, checking %v, %q", b.a.FolderState(), b.a.FolderChecking(), b.accessView().Looking)
	}
	b.ix.othersIndex()
	if b.a.FolderState() != app.FoldersOn || b.a.FolderChecking() || b.accessView().Looking != "" || b.accessView().State != "on" {
		t.Errorf("without the lock: %v, checking %v, %+v", b.a.FolderState(), b.a.FolderChecking(), b.accessView())
	}
	if access(t, tree) != top || !bytes.Equal(read(t, notes), noted) || n.Load() != 0 {
		t.Errorf("the second changed the first's: top %s, notes the same %v, databases opened %d", access(t, tree), bytes.Equal(read(t, notes), noted), n.Load())
	}
	if a.a.FolderState() != app.FoldersOn {
		t.Errorf("the first: %v", a.a.FolderState())
	}
}

// The one that holds the lock: while its start looks in every database, the
// card says it is checking and opens by itself, and people are refused as
// for a check, not a setting to decide; then it is on.
func TestAnOrdinaryStartIsBeingChecked(t *testing.T) {
	later(t, time.Hour)
	a := rollupFixture(t)
	os.RemoveAll(filepath.Join(a.base, rollDir))
	hold := filepath.Join(t.TempDir(), "hold")
	write(t, hold, "")
	t.Setenv("STUDIO_INDEX_HOLD_FILE", hold)
	b := a.otherProcess()
	b.ix.beginLooking()
	done := make(chan struct{})
	go func() { b.ix.openAtStart(context.Background()); close(done) }()
	time.Sleep(300 * time.Millisecond)
	v := b.accessView()
	if b.a.FolderState() != app.FoldersNotKnown || !b.a.FolderChecking() || !strings.Contains(v.Looking, "opens to people by itself") || !strings.Contains(v.Looking, "no administrator needs to do anything") {
		t.Errorf("while it looks: %v, checking %v, %q", b.a.FolderState(), b.a.FolderChecking(), v.Looking)
	}
	if access(t, b.ix.P.GufiIndex) != closed {
		t.Errorf("the top while it looks: %s", access(t, b.ix.P.GufiIndex))
	}
	os.Remove(hold)
	<-done
	if b.a.FolderState() != app.FoldersOn || b.a.FolderChecking() || b.accessView().Looking != "" {
		t.Errorf("after: %v, checking %v, %q", b.a.FolderState(), b.a.FolderChecking(), b.accessView().Looking)
	}
}

// What a build notes was looked in first: a database that holds what a
// rollup writes is not noted, so the next pass looks in it again.
func TestWhatIsBuiltIsLookedInBeforeItIsNoted(t *testing.T) {
	later(t, time.Hour)
	g := rollupFixture(t)
	tree := g.ix.P.GufiIndex
	rollUp(t, tree, "--min-level", "1")
	all, rolled := 0, 0
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" {
			all++
			if rolledUp(p) != "" {
				rolled++
			}
		}
		return nil
	})
	if rolled == 0 {
		t.Fatal("nothing rolled up")
	}
	n := opens(t)
	g.ix.noteBuilt(tree)
	h := *g
	if n.Load() != int64(all) || !h.ix.loadRolls() || len(h.ix.rolls.seen) != all-rolled {
		t.Errorf("looked in %d of %d; noted %d, of %d not rolled up", n.Load(), all, len(h.ix.rolls.seen), all-rolled)
	}
}

// A start that is not known (the place's disk not mounted yet) keeps what
// is noted: the start after, with the disk back, looks only in what changed.
// Only a Studio that is off removes the notes.
func TestNotKnownKeepsTheNotes(t *testing.T) {
	later(t, time.Hour)
	g := rollupFixture(t)
	tree := g.ix.P.GufiIndex
	place := filepath.Dir(tree)
	if err := os.Rename(place, place+"-away"); err != nil {
		t.Fatal(err)
	}
	h := g.boot(g.kb).settled()
	if h.a.FolderState() != app.FoldersNotKnown || !exists(filepath.Join(g.base, rollDir)) {
		t.Fatalf("the place away: %v, notes kept %v", h.a.FolderState(), exists(filepath.Join(g.base, rollDir)))
	}
	os.Rename(place+"-away", place)
	n := opens(t)
	k := g.bootBefore(g.kb)
	if k.accessView().Looking != checkingLine {
		t.Errorf("looks in every database: %q", k.accessView().Looking)
	}
	k.ix.openAtStart(context.Background())
	if k.a.FolderState() != app.FoldersOn || n.Load() != 0 {
		t.Errorf("back: %v, databases opened %d", k.a.FolderState(), n.Load())
	}
}

func read(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
