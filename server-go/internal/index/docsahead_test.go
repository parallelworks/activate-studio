//go:build unix

package index

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// docsRig holds a sync where the test says: gufi_dir2index waits while
// names exists and then exits 3 where fail exists; each extraction child
// records its pid in pids and waits while extract exists.
type docsRig struct {
	names, fail, extract, pids string
}

func docsFixture(t *testing.T) (*fixture, *docsRig) {
	t.Helper()
	f := newFixture(t)
	dir := t.TempDir()
	r := &docsRig{names: filepath.Join(dir, "names-hold"), fail: filepath.Join(dir, "names-fail"),
		extract: filepath.Join(dir, "extract-hold"), pids: filepath.Join(dir, "pids")}
	bin := filepath.Join(dir, "gufi", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(gufi.LibDir(gufiBin)); err == nil {
		os.Symlink(gufi.LibDir(gufiBin), gufi.LibDir(bin))
	}
	tools, err := os.ReadDir(gufiBin)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range tools {
		if e.Name() != "gufi_dir2index" {
			os.Symlink(filepath.Join(gufiBin, e.Name()), filepath.Join(bin, e.Name()))
		}
	}
	held := func(file, hold, then string) {
		write(t, file, "#!/bin/sh\n"+then+"while [ -e '"+hold+"' ]; do sleep 0.02; done\n")
	}
	held(filepath.Join(bin, "gufi_dir2index"), r.names, "")
	appendTo(t, filepath.Join(bin, "gufi_dir2index"), "[ -e '"+r.fail+"' ] && exit 3\nexec '"+filepath.Join(gufiBin, "gufi_dir2index")+"' \"$@\"\n")
	f.ix.P.GufiBin = bin
	wrapper := filepath.Join(dir, "extract")
	held(wrapper, r.extract, "echo $$ >> '"+r.pids+"'\n")
	appendTo(t, wrapper, "exec '"+os.Getenv("STUDIO_EXTRACT_BIN")+"' \"$@\"\n")
	for _, s := range []string{wrapper, filepath.Join(bin, "gufi_dir2index")} {
		os.Chmod(s, 0o755)
	}
	t.Setenv("STUDIO_EXTRACT_BIN", wrapper)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s %v", j.State, j.Error)
	}
	return f, r
}

func appendTo(t *testing.T, file, text string) {
	t.Helper()
	b, _ := os.ReadFile(file)
	write(t, file, string(b)+text)
}

func (r *docsRig) started() []int {
	b, _ := os.ReadFile(r.pids)
	var out []int
	for _, l := range strings.Fields(string(b)) {
		n, _ := strconv.Atoi(l)
		out = append(out, n)
	}
	return out
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(end) {
			t.Fatal(what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func gone(pid int) bool { return syscall.Kill(pid, 0) != nil }

func paperFound(t *testing.T, f *fixture) {
	t.Helper()
	if w := words(t, filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")); !strings.Contains(fmtRows(w), "the paper about a bilby") {
		t.Fatalf("alpha's words lack the paper: %q", w)
	}
}

func fmtRows(rows [][3]string) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r[1] + ": " + r[2] + "\n")
	}
	return b.String()
}

func TestADocumentsPassRunsBesideNames(t *testing.T) {
	f, r := docsFixture(t)
	write(t, filepath.Join(f.kb, "alpha", "paper.pdf"), "the paper about a bilby\n")
	write(t, r.names, "")
	j, err := f.ix.Enqueue("alpha")
	if err != nil {
		t.Fatal(err)
	}
	entry := extract.CacheFile(f.ix.P.ExtractCache, "alpha/paper.pdf")
	until(t, "no extraction while the names phase was held", func() bool {
		p := r.started()
		return len(p) == 1 && gone(p[0]) && exists(entry)
	})
	cur, _ := f.ix.Job(j.ID)
	if phaseStates(cur) != "names:running documents:pending text:pending meaning:skipped" || cur.Phases[1].Total != 0 {
		t.Fatalf("with the pass done and names held: %s, documents total %d", phaseStates(cur), cur.Phases[1].Total)
	}
	os.Remove(r.names)
	j = f.finished(j.ID)
	if j.State != "done" {
		t.Fatalf("%s %v", j.State, j.Error)
	}
	if p := j.Phases[1]; p.Note == nil || *p.Note != "1 converted" || p.Total != 1 || p.Done != 1 {
		t.Fatalf("documents phase %s %d/%d", noteOf(p.Note), p.Done, p.Total)
	}
	if n := len(r.started()); n != 1 {
		t.Fatalf("%d extraction children", n)
	}
	paperFound(t, f)
}

func TestTextWaitsForTheDocumentsPass(t *testing.T) {
	f, r := docsFixture(t)
	write(t, filepath.Join(f.kb, "alpha", "paper.pdf"), "the paper about a bilby\n")
	write(t, r.extract, "")
	j, err := f.ix.Enqueue("alpha")
	if err != nil {
		t.Fatal(err)
	}
	until(t, "the documents phase did not start", func() bool {
		cur, _ := f.ix.Job(j.ID)
		return len(cur.Phases) == 4 && cur.Phases[1].State == "running"
	})
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if cur, _ := f.ix.Job(j.ID); cur.Phases[2].State != "pending" {
			t.Fatalf("the text phase began before the extraction: %s", phaseStates(cur))
		}
	}
	os.Remove(r.extract)
	if j = f.finished(j.ID); j.State != "done" {
		t.Fatalf("%s %v", j.State, j.Error)
	}
	paperFound(t, f)
}

func TestAFailedSyncStopsItsDocumentsPass(t *testing.T) {
	for _, how := range []string{"names fails", "stopped"} {
		f, r := docsFixture(t)
		write(t, filepath.Join(f.kb, "alpha", "paper.pdf"), "the paper about a bilby\n")
		write(t, r.extract, "")
		write(t, r.names, "")
		if how == "names fails" {
			write(t, r.fail, "")
		}
		j, err := f.ix.Enqueue("alpha")
		if err != nil {
			t.Fatal(err)
		}
		until(t, how+": no extraction while the names phase was held", func() bool { return len(r.started()) == 1 })
		want := "error"
		if how == "names fails" {
			os.Remove(r.names)
		} else {
			want = "cancelled"
			if n := f.ix.CancelAll(); n != 1 {
				t.Fatalf("stopped %d", n)
			}
		}
		if j = f.finished(j.ID); j.State != want {
			t.Fatalf("%s: %s %v", how, j.State, j.Error)
		}
		// Signal 0 reaches a zombie too: the job reaped its child.
		if !gone(r.started()[0]) {
			t.Fatalf("%s: the extraction child outlived its sync", how)
		}
		os.Remove(r.extract)
		os.Remove(r.names)
	}
}
