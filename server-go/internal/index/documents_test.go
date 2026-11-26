package index

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtractionStartsOnlyWhereSomethingIsRead(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	child := os.Getenv("STUDIO_EXTRACT_BIN")
	starts := filepath.Join(dir, "starts")
	wrapper := filepath.Join(dir, "extract")
	write(t, wrapper, "#!/bin/sh\necho \"$*\" >> '"+starts+"'\nexec '"+child+"' \"$@\"\n")
	os.Chmod(wrapper, 0o755)
	t.Setenv("STUDIO_EXTRACT_BIN", wrapper)
	ran := func() int {
		b, _ := os.ReadFile(starts)
		return strings.Count(string(b), "\n")
	}
	build := func() IndexJob {
		t.Helper()
		_, body, _ := f.do("POST", "/api/index/build", map[string]any{})
		j := f.finished(int(body["id"].(float64)))
		if j.State != "done" {
			t.Fatalf("%s: %v", j.State, j.Error)
		}
		return j
	}
	sweep := func(want string) {
		t.Helper()
		if _, body, _ := f.do("POST", "/api/index/sweep", nil); fmt.Sprint(body["changed"]) != want {
			t.Fatalf("sweep %v, want %s", body, want)
		}
	}

	// Text files alone: the child, run, finds nothing to read.
	out, err := exec.Command(child, "--kb-root", f.kb, "--extract-cache", filepath.Join(dir, "cache")).Output()
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Converted, Reused, Failed int }
	if err := json.Unmarshal(out, &s); err != nil || s.Converted != 0 || s.Reused != 0 || s.Failed != 0 {
		t.Fatalf("the child on text alone: %s (%v)", out, err)
	}
	j := build()
	if p := j.Phases[1]; p.ID != "documents" || p.State != "done" || p.Note == nil || *p.Note != "0 converted" {
		t.Fatalf("documents phase %+v", p)
	}
	if n := ran(); n != 0 {
		t.Fatalf("the child started %d times for text alone", n)
	}

	// A document in one folder (downmark reads it as plain text): the child
	// starts for a sync of that folder while its entry is missing or older
	// than it, and not for another folder or once the entry is current.
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "paper.pdf"), "not really a pdf\n")
	sweep("[alpha]")
	if n := ran(); n != 1 {
		t.Fatalf("the child started %d times for a folder with a new document", n)
	}
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "beta", "note.md"), "notes in beta about a numbat\n")
	sweep("[beta]")
	if n := ran(); n != 1 {
		t.Fatalf("the child started for a folder of text: %d", n)
	}
	if w := words(t, filepath.Join(f.ix.P.GufiIndex, "beta", "db.db")); len(w) != 1 || w[0][2] != "notes in beta about a numbat\n" {
		t.Fatalf("beta %q", w)
	}
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "note.md"), "a note beside the paper\n")
	sweep("[alpha]")
	if n := ran(); n != 1 {
		t.Fatalf("the child started for a document whose entry is current: %d", n)
	}
	alpha := fmt.Sprint(words(t, filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")))
	if !strings.Contains(alpha, "not really a pdf") || !strings.Contains(alpha, "a note beside the paper") {
		t.Fatalf("alpha %s", alpha)
	}
	j = build()
	if p := j.Phases[1]; p.ID != "documents" || p.Note == nil || *p.Note != "0 converted, 1 unchanged" {
		t.Fatalf("documents phase %+v", p)
	}
	if n := ran(); n != 1 {
		t.Fatalf("the child started for a build whose entries are current: %d", n)
	}
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "paper.pdf"), "still not really a pdf\n")
	sweep("[alpha]")
	if n := ran(); n != 2 {
		t.Fatalf("the child started %d times for a document newer than its entry", n)
	}

	// A document it can't read has no entry: every sync of its folder and
	// every build starts the child.
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "gamma", "broken.docx"), "PK\x03\x04\x00\x00garbage\x00\x01\x02")
	sweep("[gamma]")
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "gamma", "note.md"), "a note beside the broken file\n")
	sweep("[gamma]")
	if n := ran(); n != 4 {
		t.Fatalf("the child started %d times for two syncs of a folder with an unreadable document", n)
	}
	build()
	if n := ran(); n != 5 {
		t.Fatalf("the child started %d times after a build of a tree with an unreadable document", n)
	}
}
