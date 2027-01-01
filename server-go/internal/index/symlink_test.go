package index

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// A file that is a symbolic link to a file in the library is found by its
// text, as the viewer shows it. One to a file outside the library is found
// by name alone, its target's text never read, and one that loops is
// passed over.
func TestLinksAreFoundByTextOnlyInsideTheLibrary(t *testing.T) {
	f := newFixture(t)
	alpha := filepath.Join(f.kb, "alpha")
	write(t, filepath.Join(f.kb, "beta", "protocol.md"), "the protocol for the narwhal survey\n")
	if err := os.Symlink(filepath.Join(f.kb, "beta", "protocol.md"), filepath.Join(alpha, "protocol.md")); err != nil {
		t.Fatal(err)
	}
	away := t.TempDir()
	write(t, filepath.Join(away, "id_rsa.txt"), "the private key of the pangolin\n")
	write(t, filepath.Join(away, "salaries.eml"), mailOf("the salary of the okapi keeper"))
	os.Symlink(filepath.Join(away, "id_rsa.txt"), filepath.Join(alpha, "key.txt"))
	os.Symlink(filepath.Join(away, "salaries.eml"), filepath.Join(alpha, "salaries.eml"))
	os.Symlink(filepath.Join(alpha, "loop.eml"), filepath.Join(alpha, "loop.eml"))
	buildDone(t, f)

	found := func(word string) string {
		t.Helper()
		out, err := exec.Command(filepath.Join(gufiBin, "gufi_query"), "-d", "|", "-I", gufi.WordsInit, "-E", gufi.FtsSQL(`"`+word+`"`, 10), f.ix.P.GufiIndex).Output()
		if err != nil {
			t.Fatalf("gufi_query: %v %s", err, out)
		}
		return string(out)
	}
	if out := found("narwhal"); !strings.Contains(out, "alpha/protocol.md") {
		t.Errorf("a word search for narwhal finds %q, not alpha/protocol.md", out)
	}
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	for word, name := range map[string]string{"pangolin": "key.txt", "okapi": "salaries.eml"} {
		if out := found(word); strings.Contains(out, name) {
			t.Errorf("a word search for %s finds the link out of the library: %q", word, out)
		}
		if got := textOf(t, db, name); got != "" {
			t.Errorf("alpha/%s has the text of its target outside the library: %q", name, got)
		}
	}
	if exists(extract.CacheFile(f.ix.P.ExtractCache, "alpha/salaries.eml")) {
		t.Error("the target outside the library was extracted")
	}
}
