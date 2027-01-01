package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// nestedLib is a library of the bed's folder src, indexed as the Studio's
// account, for libraries.json.
func (b *twoAccountBed) nestedLib(id, label, src string) string {
	b.t.Helper()
	gufi := os.Getenv("STUDIO_GUFI_BIN")
	if gufi == "" {
		gufi = "/opt/gufi/bin"
	}
	dst := filepath.Join(filepath.Dir(b.ix), "ix-"+id)
	os.MkdirAll(dst, 0o755)
	if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-n", "1", src, dst).CombinedOutput(); err != nil {
		b.t.Fatalf("gufi_dir2index %s: %v %s", id, err, out)
	}
	root := filepath.Join(dst, filepath.Base(src))
	if _, err := index.WriteWords(b.t.Context(), index.WordsOptions{KBRoot: src, Index: root, Cache: filepath.Join(dst, "extract"), Jobs: 1}); err != nil {
		b.t.Fatal(err)
	}
	return fmt.Sprintf(`{"id":%q,"label":%q,"indexRoot":%q,"sourceRoot":%q}`, id, label, root, src)
}

// addLibraries registers libs as added libraries (libraries.json), in
// place of those before.
func (b *twoAccountBed) addLibraries(libs ...string) {
	b.t.Helper()
	p := filepath.Join(b.ix, "libraries.json")
	if err := os.WriteFile(p, []byte("["+strings.Join(libs, ",")+"]"), 0o644); err != nil {
		b.t.Fatal(err)
	}
	// A new stamp, whatever the clock's grain.
	later := time.Now().Add(time.Duration(len(libs)) * time.Minute)
	os.Chtimes(p, later, later)
}

type nestedStats struct {
	Files     int64  `json:"files"`
	Nested    string `json:"nested"`
	Libraries []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		Files int64  `json:"files"`
	} `json:"libraries"`
}

func (b *twoAccountBed) allStats(who string) (nestedStats, string) {
	b.t.Helper()
	code, body := b.get(who, "/api/kb/stats?library=all")
	var st nestedStats
	if err := json.Unmarshal([]byte(body), &st); code != 200 || err != nil {
		b.t.Fatalf("%s stats: %d %v %.300s", who, code, err, body)
	}
	return st, body
}

func hitsAcross(hs []searchHit) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Library.ID+":"+h.Path)
	}
	slices.Sort(out)
	return out
}

// While the shared library follows its folders' permissions, a library
// inside one of its folders, or beside it on the same folder, tells a
// person nothing the page did not before: the Stats total over all
// libraries is the lines' sum where the shared library is one of the two
// (the person's reading of it counts only what they may read, so nothing
// is taken off it), and the sentence names only libraries they see. And a
// file they may read through one library and not through the other
// stays found, also where the closer library is the one they may not
// read: a hit moves only to a library that found it for them.
func TestNestedLibrariesAsThePerson(t *testing.T) {
	b := newTwoAccountBed(t, false)
	inner := b.nestedLib("inner", "Inner", filepath.Join(b.kbRoot, "nolist"))
	mirror := b.nestedLib("mirror", "Mirror", b.kbRoot)
	all := url.Values{"library": {"all"}}
	sum := func(st nestedStats) (n int64) {
		for _, l := range st.Libraries {
			n += l.Files
		}
		return n
	}
	mainLabel := func(st nestedStats) string {
		for _, l := range st.Libraries {
			if l.ID == "kb" {
				return l.Label
			}
		}
		t.Fatalf("no main library in %+v", st.Libraries)
		return ""
	}

	// A library of the folder nob may not enter: nob reads it there
	// through that library only.
	b.addLibraries(inner)
	st, body := b.allStats("nob")
	if len(st.Libraries) != 2 || st.Files != sum(st) || st.Nested != "" {
		t.Fatalf("nob, inner in the closed folder: total %d, lines %+v, nested %q: %.400s", st.Files, st.Libraries, st.Nested, body)
	}
	code, out, body := b.search("nob", secretName, all)
	if got := hitsAcross(out.Hits); code != 200 || !slices.Contains(got, "inner:"+secretName+".md") || slices.ContainsFunc(got, func(h string) bool { return strings.HasPrefix(h, "kb:") }) {
		t.Fatalf("nob %s across all, inner in the closed folder: %d %q %.300s", secretName, code, got, body)
	}

	// A library of the shared library's own folder, listed after it: the
	// shared library is the closer of the two, and nob may not read the
	// closed folder through it. Their hit there is the mirror's.
	b.addLibraries(mirror)
	st, body = b.allStats("nob")
	if st.Files != sum(st) || st.Nested != "" {
		t.Fatalf("nob, mirror of the shared folder: total %d, lines %+v, nested %q: %.400s", st.Files, st.Libraries, st.Nested, body)
	}
	for _, q := range []string{secretName, secretWord} {
		code, out, body = b.search("nob", q, all)
		got := hitsAcross(out.Hits)
		if code != 200 || !slices.Contains(got, "mirror:nolist/"+secretName+".md") && !slices.Contains(got, "mirror:nolist/secret.md") {
			t.Fatalf("nob %s across all, mirror of the shared folder: %d %q %.300s", q, code, got, body)
		}
		if slices.ContainsFunc(got, func(h string) bool { return strings.HasPrefix(h, "kb:nolist/") }) {
			t.Fatalf("nob %s found the closed folder through the shared library: %q", q, got)
		}
	}
	// What nob may read through both is still found.
	code, out, body = b.search("nob", openWord, all)
	if got := hitsAcross(out.Hits); code != 200 || !slices.ContainsFunc(got, func(h string) bool { return strings.HasSuffix(h, ":open/alpha.md") }) {
		t.Fatalf("nob %s across all, mirror of the shared folder: %d %q %.300s", openWord, code, got, body)
	}

	// Both: the inner library is inside the mirror, which every person
	// reads as the Studio does. The total takes the inner library's files
	// off once, and the sentence names those two, not the shared library.
	b.addLibraries(mirror, inner)
	st, body = b.allStats("nob")
	var innerFiles int64
	for _, l := range st.Libraries {
		if l.ID == "inner" {
			innerFiles = l.Files
		}
	}
	if innerFiles == 0 || st.Files != sum(st)-innerFiles {
		t.Fatalf("nob, inner inside mirror: total %d, lines %+v: %.400s", st.Files, st.Libraries, body)
	}
	if st.Nested != "Inner is inside Mirror: its files are counted once in these totals." || strings.Contains(st.Nested, mainLabel(st)) {
		t.Fatalf("nob, inner inside mirror says: %q", st.Nested)
	}
	code, out, body = b.search("nob", secretName, all)
	if got := hitsAcross(out.Hits); code != 200 || !slices.Contains(got, "inner:"+secretName+".md") || slices.Contains(got, "mirror:nolist/"+secretName+".md") {
		t.Fatalf("nob %s across all, inner inside mirror: %d %q %.300s", secretName, code, got, body)
	}
}
