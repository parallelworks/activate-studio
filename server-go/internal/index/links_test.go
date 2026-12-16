package index

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// linkFixture is a library with a link to a file outside it (docs/far.md),
// one to a file in it (docs/in.md), one to the Studio's own (docs/own.md)
// and a folder elsewhere (docs/away).
func linkFixture(t *testing.T) (*fixture, string) {
	f := newFixture(t)
	t.Cleanup(reach.Reset)
	out := filepath.Join(filepath.Dir(f.kb), "outside")
	write(t, filepath.Join(out, "far.md"), "the marlinquartz is elsewhere\n")
	write(t, filepath.Join(f.base, "users", "x.md"), "the heronvault is the Studio's\n")
	write(t, filepath.Join(f.kb, "docs", "plain.md"), "the plainotter is here\n")
	for name, to := range map[string]string{"far.md": filepath.Join(out, "far.md"), "in.md": "../README.md", "own.md": filepath.Join(f.base, "users", "x.md"), "away": out} {
		if err := os.Symlink(to, filepath.Join(f.kb, "docs", name)); err != nil {
			t.Fatal(err)
		}
	}
	return f, out
}

func (f *fixture) hold(hold bool) {
	p, _ := reach.Current()
	p.Hold = hold
	if len(p.Own) == 0 {
		p.Own = []string{f.base}
	}
	reach.Set(p)
}

func (f *fixture) build() {
	f.t.Helper()
	code, body, raw := f.do("POST", "/api/index/build", map[string]any{})
	if code != 200 {
		f.t.Fatalf("%d %s", code, raw)
	}
	if j := f.finished(int(body["id"].(float64))); j.State != "done" {
		f.t.Fatalf("%s: %v", j.State, j.Error)
	}
}

// settle waits for the jobs queued so far.
func (f *fixture) settle() {
	f.t.Helper()
	if j, err := f.ix.enqueue("folder", "", "settle", func(*jobCtx) error { return nil }, "settle"); err != nil {
		f.t.Fatal(err)
	} else {
		f.finished(j.pub.ID)
	}
}

// indexed is the files of docs with text, and whether any byte of the index
// or of the extracted text holds s.
func (f *fixture) indexed() []string {
	var out []string
	for _, w := range words(f.t, filepath.Join(f.ix.P.GufiIndex, "docs", "db.db")) {
		out = append(out, w[1])
	}
	return out
}

func (f *fixture) holds(s string) (at []string) {
	for _, root := range []string{f.ix.P.GufiIndex, f.ix.P.ExtractCache} {
		filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
			if err == nil && st.Mode().IsRegular() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), s) {
					at = append(at, p)
				}
			}
			return nil
		})
	}
	return at
}

func TestTheIndexHoldsNoTextOfALinkNotOpened(t *testing.T) {
	f, _ := linkFixture(t)
	f.hold(true)
	f.build()
	if got := f.indexed(); !slices.Equal(got, []string{"in.md", "plain.md"}) {
		t.Errorf("text of %v", got)
	}
	for _, s := range []string{"marlinquartz", "heronvault"} {
		if at := f.holds(s); len(at) > 0 {
			t.Errorf("%s is in %v", s, at)
		}
	}
}

func TestASingleUserIndexReadsLinksIntoTheLibraryAlone(t *testing.T) {
	f, _ := linkFixture(t)
	f.hold(false)
	f.build()
	if got := f.indexed(); !slices.Equal(got, []string{"in.md", "plain.md"}) {
		t.Errorf("text of %v", got)
	}
	if at := f.holds("heronvault"); len(at) > 0 {
		t.Errorf("the Studio's file is in %v", at)
	}
}

// An index built while every link was followed is put right at the start,
// and follows the administrators' list from then on.
func TestAnIndexIsBroughtInStepWithTheRuleForLinks(t *testing.T) {
	f, out := linkFixture(t)
	// As an earlier version read every link.
	reach.Set(reach.Policy{Hold: true, Allow: []string{out, f.base}})
	f.build()
	if len(f.holds("marlinquartz")) == 0 || len(f.holds("heronvault")) == 0 {
		t.Fatal("the test's index does not hold what it should lose")
	}
	reach.Reset()
	f.hold(true)
	if err := f.ix.applyLinks(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.settle()
	for _, s := range []string{"marlinquartz", "heronvault"} {
		if at := f.holds(s); len(at) > 0 {
			t.Errorf("%s is still in %v", s, at)
		}
	}
	if got := f.indexed(); !slices.Equal(got, []string{"in.md", "plain.md"}) {
		t.Errorf("text of %v", got)
	}
	// Once: nothing is queued at the next start.
	n := f.ix.readLinks()
	if n.Applied != reach.Rule() {
		t.Errorf("applied %q", n.Applied)
	}

	code, body, raw := f.do("GET", "/api/index/links", nil)
	if code != 200 || body["count"] != float64(3) {
		t.Errorf("%d %s", code, raw)
	}
	var got struct{ Refused []Link }
	json.Unmarshal([]byte(raw), &got)
	want := []Link{{Path: "docs/away", Target: out}, {Path: "docs/far.md", Target: filepath.Join(out, "far.md")}, {Path: "docs/own.md", Target: filepath.Join(f.base, "users", "x.md"), Own: true}}
	if !slices.Equal(got.Refused, want) {
		t.Errorf("refused %+v", got.Refused)
	}

	// Refused as a folder to name.
	for _, bad := range []any{"x", []any{1}, []any{"relative"}, []any{"/"}, []any{f.base}, []any{filepath.Join(out, "far.md")}, []any{filepath.Join(out, "none")}} {
		if code, _, raw := f.do("PUT", "/api/index/links", map[string]any{"folders": bad}); code != 400 {
			t.Errorf("%v: %d %s", bad, code, raw)
		}
	}
	code, body, raw = f.do("PUT", "/api/index/links", map[string]any{"folders": []string{out}})
	if code != 200 || body["count"] != float64(1) {
		t.Fatalf("%d %s", code, raw)
	}
	f.settle()
	if got := f.indexed(); !slices.Equal(got, []string{"far.md", "in.md", "plain.md"}) {
		t.Errorf("text of %v once allowed", got)
	}
	if at := f.holds("heronvault"); len(at) > 0 {
		t.Errorf("the Studio's file is in %v", at)
	}
	if code, _, raw = f.do("PUT", "/api/index/links", map[string]any{"folders": []string{}}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	f.settle()
	if at := f.holds("marlinquartz"); len(at) > 0 {
		t.Errorf("still in %v once taken off the list", at)
	}
}

// The Studio's folder kept in the library is no part of its index.
func TestTheStudiosFolderInTheLibraryIsNotIndexed(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(reach.Reset)
	reach.Reset()
	own := filepath.Join(f.kb, "state")
	write(t, filepath.Join(own, "deep", "x.md"), "the heronvault is the Studio's\n")
	write(t, filepath.Join(f.kb, "alpha", "studio.env"), "heronvault\n")
	f.build()
	if len(f.holds("heronvault")) == 0 {
		t.Fatal("the test's index does not hold what it should lose")
	}
	reach.Set(reach.Policy{Own: []string{f.base, own, filepath.Join(f.kb, "alpha", "studio.env")}})
	if err := f.ix.applyLinks(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.settle()
	if at := f.holds("heronvault"); len(at) > 0 {
		t.Errorf("after the start: still in %v", at)
	}
	f.build()
	if at := f.holds("heronvault"); len(at) > 0 || exists(filepath.Join(f.ix.P.GufiIndex, "state")) {
		t.Errorf("after a build: in %v", at)
	}
}

// Extracted text kept for another file is not used for the one there now.
func TestExtractedTextOfAnotherFileIsNotUsed(t *testing.T) {
	f := newFixture(t)
	t.Cleanup(reach.Reset)
	f.hold(true)
	f.build()
	write(t, extract.CacheFile(f.ix.P.ExtractCache, "alpha/new.pdf"), "marlinquartz\n")
	write(t, filepath.Join(f.kb, "alpha", "new.pdf"), "not a pdf\n")
	os.Chtimes(extract.CacheFile(f.ix.P.ExtractCache, "alpha/new.pdf"), f.longAgo(), f.longAgo())
	f.build()
	for _, w := range words(t, filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")) {
		if strings.Contains(w[2], "marlinquartz") {
			t.Errorf("%s has another file's text", w[1])
		}
	}
}

func (f *fixture) longAgo() time.Time { return time.Now().Add(-24 * time.Hour) }

// Files and folders turned into links, and back, while the index is built.
func TestNothingFromOutsideIsIndexedWhileFoldersAreSwapped(t *testing.T) {
	f, out := linkFixture(t)
	os.RemoveAll(filepath.Join(f.kb, "docs"))
	f.hold(true)
	write(t, filepath.Join(out, "note.md"), "the marlinquartz is elsewhere\n")
	write(t, filepath.Join(out, "heronname.md"), "elsewhere\n")
	os.Symlink(filepath.Join(out, "note.md"), filepath.Join(f.kb, ".file"))
	os.Symlink(out, filepath.Join(f.kb, ".folder"))
	var end atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		swap := func(at, link string) {
			os.Rename(at, at+".aside")
			os.Rename(link, at)
			time.Sleep(200 * time.Microsecond)
			os.Rename(at, link)
			os.Rename(at+".aside", at)
			time.Sleep(200 * time.Microsecond)
		}
		for !end.Load() {
			swap(filepath.Join(f.kb, "alpha", "note.md"), filepath.Join(f.kb, ".file"))
			swap(filepath.Join(f.kb, "beta"), filepath.Join(f.kb, ".folder"))
		}
	}()
	finished := 0
	for range 15 {
		_, body, _ := f.do("POST", "/api/index/build", map[string]any{})
		if id, ok := body["id"].(float64); ok {
			// A folder that comes and goes may fail a build.
			if f.finished(int(id)).State == "done" {
				finished++
			}
		}
		for _, s := range []string{"marlinquartz", "heronname"} {
			if at := f.holds(s); len(at) > 0 {
				t.Fatalf("%s is in %v", s, at)
			}
		}
	}
	end.Store(true)
	<-done
	if finished == 0 {
		t.Error("no build finished: the test shows nothing")
	}
	t.Log(finished, "of 15 builds finished")
}

// What was indexed through links goes also where a link's file is not there
// at the start, and where the link was removed or replaced since.
func TestTheTextOfLinksNotThereAnyMoreGoes(t *testing.T) {
	for name, change := range map[string]func(f *fixture, out string){
		"its file is missing for now": func(f *fixture, out string) { os.Rename(out, out+".aside") },
		"removed":                     func(f *fixture, _ string) { os.Remove(filepath.Join(f.kb, "docs", "far.md")) },
		"replaced by a file": func(f *fixture, _ string) {
			os.Remove(filepath.Join(f.kb, "docs", "far.md"))
			write(f.t, filepath.Join(f.kb, "docs", "far.md"), "now here\n")
		},
		"leads into the library now": func(f *fixture, _ string) {
			os.Remove(filepath.Join(f.kb, "docs", "far.md"))
			os.Symlink("plain.md", filepath.Join(f.kb, "docs", "far.md"))
		},
		"a folder now": func(f *fixture, _ string) {
			os.Remove(filepath.Join(f.kb, "docs", "far.md"))
			os.Mkdir(filepath.Join(f.kb, "docs", "far.md"), 0o755)
		},
		"its folder removed": func(f *fixture, _ string) { os.RemoveAll(filepath.Join(f.kb, "docs")) },
		"its folder a link now": func(f *fixture, out string) {
			os.RemoveAll(filepath.Join(f.kb, "docs"))
			os.Symlink(out, filepath.Join(f.kb, "docs"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, out := linkFixture(t)
			for _, other := range []string{"own.md", "away"} {
				os.Remove(filepath.Join(f.kb, "docs", other))
			}
			reach.Reset()
			reach.Set(reach.Policy{Hold: true, Allow: []string{out, f.base}})
			f.build()
			if len(f.holds("marlinquartz")) == 0 {
				t.Fatal("the test's index does not hold what it should lose")
			}
			// What its pages and shape were drawn as.
			roots := kb.Roots{KBRoot: f.kb, IndexBase: f.ix.P.IndexBase}
			pdf, pages := (&kb.Previews{Roots: roots}).PreviewPaths("docs/far.md")
			kept := []string{pdf, filepath.Join(pages, "p1.png"), roots.ModelCachePath("", "docs/far.md")}
			for _, p := range kept {
				write(t, p, "drawn")
			}
			reach.Reset()
			change(f, out)
			f.hold(true)
			if err := f.ix.applyLinks(context.Background()); err != nil {
				t.Fatal(err)
			}
			f.settle()
			if at := f.holds("marlinquartz"); len(at) > 0 {
				t.Errorf("still in %v", at)
			}
			if f.ix.readLinks().Applied != reach.Rule() {
				t.Error("not recorded as done")
			}
			for _, p := range kept {
				if exists(p) {
					t.Errorf("%s is kept", p)
				}
			}
		})
	}
}
