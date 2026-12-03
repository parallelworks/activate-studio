//go:build unix

package index

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// embedderFixture is a fixture whose meaning phase runs, the test binary
// standing in for the embedder; started is the pid of each start.
func embedderFixture(t *testing.T) (f *fixture, started func() []int) {
	t.Helper()
	f = newFixture(t)
	if _, err := os.Stat(filepath.Join(gufiBin, "gufi_sqlite3")); err != nil {
		t.Skip("needs gufi_sqlite3")
	}
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "meaning-documents"}); err != nil {
		t.Fatal(err)
	}
	// The phase only looks for the model: the notes are no documents, so
	// nothing is embedded with it.
	write(t, f.ix.P.EmbedModel, "")
	dir := t.TempDir()
	pids := filepath.Join(dir, "pids")
	exe, _ := os.Executable()
	wrapper := filepath.Join(dir, "embed")
	write(t, wrapper, "#!/bin/sh\necho $$ >> '"+pids+"'\nINDEX_TEST_CHILD=embed exec '"+exe+"' \"$@\"\n")
	os.Chmod(wrapper, 0o755)
	t.Setenv("STUDIO_EMBED_BIN", wrapper)
	return f, func() []int {
		b, _ := os.ReadFile(pids)
		var out []int
		for _, l := range strings.Fields(string(b)) {
			n, _ := strconv.Atoi(l)
			out = append(out, n)
		}
		return out
	}
}

func phaseStates(j IndexJob) string {
	var s []string
	for _, p := range j.Phases {
		s = append(s, p.ID+":"+p.State)
	}
	return strings.Join(s, " ")
}

const allDone = "names:done documents:done text:done meaning:done"

var passagesNote = regexp.MustCompile(`^[0-9,]+ passages, [0-9,]+ new$`)

// heldSync is a sync of rel held at the start of its text phase, once its
// embedder has started: that start's pid.
func heldSync(t *testing.T, f *fixture, started func() []int, rel string) (IndexJob, int) {
	t.Helper()
	before := len(started())
	hold := filepath.Join(t.TempDir(), "hold")
	write(t, hold, "")
	f.ix.holdFile = hold
	j, err := f.ix.Enqueue(rel)
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(30 * time.Second)
	for {
		cur, _ := f.ix.Job(j.ID)
		if len(cur.Phases) == 4 && cur.Phases[2].State == "running" && len(started()) > before {
			if cur.Phases[3].State != "pending" || len(started()) != before+1 {
				t.Fatalf("%q: %s, %d embedders started", rel, phaseStates(cur), len(started())-before)
			}
			return cur, started()[before]
		}
		if time.Now().After(end) {
			t.Fatalf("%q: no embedder started while the text phase was held: %s", rel, phaseStates(cur))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestASyncStartsItsEmbedderAhead(t *testing.T) {
	f, started := embedderFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" || phaseStates(j) != allDone || len(started()) != 1 {
		t.Fatalf("build %s %v: %s, %d embedders", j.State, j.Error, phaseStates(j), len(started()))
	}
	for i, c := range []struct{ rel, file string }{{"alpha", "alpha/note.md"}, {"", "README.md"}} {
		write(t, filepath.Join(f.kb, c.file), "now about the numbat\n")
		held, pid := heldSync(t, f, started, c.rel)
		if err := syscall.Kill(pid, 0); err != nil {
			t.Fatalf("%q: the embedder started ahead is gone: %v", c.rel, err)
		}
		os.Remove(f.ix.holdFile)
		j := f.finished(held.ID)
		if j.State != "done" || phaseStates(j) != allDone {
			t.Fatalf("%q: %s %v: %s", c.rel, j.State, j.Error, phaseStates(j))
		}
		// The note is read from the output of the embedder started ahead.
		if n := j.Phases[3].Note; n == nil || !passagesNote.MatchString(*n) {
			t.Fatalf("%q: meaning note %s", c.rel, noteOf(n))
		}
		if n := len(started()); n != i+2 {
			t.Fatalf("%q: %d embedders started in all, want %d", c.rel, n, i+2)
		}
	}
}

func TestAStoppedSyncEndsItsEmbedder(t *testing.T) {
	f, started := embedderFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s %v", j.State, j.Error)
	}
	write(t, filepath.Join(f.kb, "alpha", "note.md"), "now about the numbat\n")
	held, pid := heldSync(t, f, started, "alpha")
	if n := f.ix.CancelAll(); n != 1 {
		t.Fatalf("stopped %d", n)
	}
	if j := f.finished(held.ID); j.State != "cancelled" {
		t.Fatalf("%s %v", j.State, j.Error)
	}
	// Signal 0 reaches a zombie too: the job reaped its embedder.
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatal("the embedder started ahead outlived its sync")
	}
	if n := len(started()); n != 2 {
		t.Fatalf("%d embedders started", n)
	}
	os.Remove(f.ix.holdFile)
}

func noteOf(n *string) string {
	if n == nil {
		return "none"
	}
	return strconv.Quote(*n)
}
