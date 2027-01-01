//go:build linux

package search

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A label condition over the shared library read as the person has the
// main library's folder labels, and puts every labelled folder in one
// lookup: with 3,000 of them (paths of 60 characters) its longest argument
// is a few hundred bytes, where main's is past the 128 KiB Linux allows
// each argument from about 800. Run as gufi_query runs it there, it finds
// the files under the labelled folders and no other.
func TestAPersonsLabelQueryHasTheFolderLabelsInOneLookup(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skipf("no gufi_dir2index in %s", bin)
	}
	dir := t.TempDir()
	kbRoot, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	for _, f := range []string{"a/x.md", "b/deep/y.md", "c/z.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(kbRoot, f)), 0o755)
		os.WriteFile(filepath.Join(kbRoot, f), []byte("x"), 0o644)
	}
	for _, d := range []string{"a", "b"} {
		if err := unix.Setxattr(filepath.Join(kbRoot, d), "user.studio.tags", []byte("finance"), 0); err != nil {
			t.Skipf("no user attributes here: %v", err)
		}
	}
	os.MkdirAll(ix, 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kbRoot, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root := filepath.Join(ix, "kb")
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{})
	roots := kb.Roots{KBRoot: kbRoot, IndexBase: t.TempDir(), GufiIndex: root}
	e := &Engine{GufiBin: bin, GufiIndex: root, Tags: &kb.Tags{Roots: roots, Overlay: &kb.Overlay{Roots: roots}, Library: &kb.LibraryLabels{Roots: roots},
		Runner: local, GufiAvailable: func() bool { return true }}}
	// The person's planner, as plannerLabels makes it: one list, and the
	// folder labels of their reading (here the Studio's, as one who may
	// open every folder reads them).
	p := &gufi.Planner{IndexRoot: root, OneList: true}
	p.Labels.Dirs = e.Tags.DirEntries(t.Context())
	if !p.OneList || len(p.Labels.Dirs) < 2 {
		t.Fatalf("the person's planner: one list %v, folder labels %v", p.OneList, p.Labels.Dirs)
	}
	for i := 0; i < 3000; i++ {
		rel := fmt.Sprintf("projects/alpha/reports/%04d/quarter-%04d-final", i, i)
		p.Labels.Dirs = append(p.Labels.Dirs, gufi.LabelEntry{Rel: rel + strings.Repeat("x", 60-len(rel)), Tags: []string{"finance"}})
	}
	body := json.RawMessage(`{"builder": {"source": "files", "filters": [{"field": "label", "op": "eq", "value": "finance"}], "sort": "name", "dir": "asc"}}`)
	longest := func(a []string) int {
		m := 0
		for _, x := range a {
			m = max(m, len(x))
		}
		return m
	}
	main := &gufi.Planner{IndexRoot: root, Labels: p.Labels}
	mp, err := main.PlanFor(body)
	if err != nil {
		t.Fatal(err)
	}
	if n := longest(mp.Args()); n < 128*1024 {
		t.Fatalf("main's longest argument is %d bytes: the test does not reach the limit", n)
	}
	plan, err := p.PlanFor(body)
	if err != nil {
		t.Fatal(err)
	}
	hidden, vals := gufi.HideValues(plan.Args())
	if n := longest(hidden); n > 4096 {
		t.Fatalf("the person's longest argument is %d bytes", n)
	}
	db, err := hiddenValuesDB(vals)
	if err != nil {
		t.Fatal(err)
	}
	q := filepath.Join(dir, "q.db")
	os.WriteFile(q, db, 0o600)
	args := make([]string, len(hidden))
	for i, a := range hidden {
		args[i] = strings.ReplaceAll(a, gufi.HiddenPlace, q)
	}
	out, err := exec.Command(filepath.Join(bin, "gufi_query"), append(args, root)...).CombinedOutput()
	if err != nil {
		t.Fatalf("gufi_query: %v %s", err, out)
	}
	if s := string(out); !strings.Contains(s, "x.md") || !strings.Contains(s, "y.md") || strings.Contains(s, "z.md") {
		t.Fatalf("the files under the labelled folders: %q", s)
	}
}
