package index

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// setfacl runs setfacl, and skips where it cannot.
func setfacl(t *testing.T, args ...string) {
	t.Helper()
	if b, err := exec.Command("setfacl", args...).CombinedOutput(); err != nil {
		t.Skipf("setfacl: %s", b)
	}
}

// otherGroup is a group this account is in besides its own.
func otherGroup(t *testing.T) int {
	t.Helper()
	gs, _ := os.Getgroups()
	for _, g := range gs {
		if g != os.Getgid() {
			return g
		}
	}
	t.Skip("this account is in no other group")
	return 0
}

// A file whose permissions, or whose place, change after it is listed is
// asked again as it is read, its text read from it or from the cache: it
// is the file listed, and everyone who can read its folder's database can
// read it.
func TestTextOfAFileThatChangesOnceListed(t *testing.T) {
	for _, change := range []struct {
		name string
		do   func(t *testing.T, p string)
	}{
		{"nothing", func(*testing.T, string) {}},
		{"made its owner's and its group's", func(t *testing.T, p string) { os.Chmod(p, 0o640) }},
		{"its access list narrowed", func(t *testing.T, p string) { setfacl(t, "-m", "u:54321:-", p) }},
		{"another file put in its place", func(t *testing.T, p string) {
			other := p + ".new"
			write(t, other, "kept\n")
			os.Chmod(other, 0o600)
			if err := os.Rename(other, p); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		for _, name := range []string{"note.md", "paper.pdf"} {
			t.Run(change.name+", "+name, func(t *testing.T) {
				dir := t.TempDir()
				src := filepath.Join(dir, "kb")
				os.MkdirAll(src, 0o755)
				os.Chmod(src, 0o755)
				p := filepath.Join(src, name)
				write(t, p, "qzjvokapi\n")
				os.Chmod(p, 0o644)
				o := WordsOptions{KBRoot: src, Index: filepath.Join(dir, "index"), Cache: filepath.Join(dir, "cache"), Jobs: 1, Mirror: &posixaccess.Mirror{Src: src}}
				if name == "paper.pdf" {
					// The text read from it before, newer than it.
					time.Sleep(10 * time.Millisecond)
					entry := extract.CacheFile(o.Cache, name)
					os.MkdirAll(filepath.Dir(entry), 0o700)
					write(t, entry, "qzjvokapi\n")
				}
				srcSt, _ := os.Stat(src)
				files, _, ok := listWordFiles(src, srcSt, "", map[string]bool{".pdf": true}, o, func(string) {})
				if !ok || len(files) != 1 {
					t.Fatalf("listed %v", files)
				}
				change.do(t, p)
				text, read := readWordText(files[0], "", o)
				if want := change.name == "nothing"; read != want {
					t.Errorf("read %v (%q), want %v", read, text, want)
				}
			})
		}
	}
}

// A label goes into a folder's database only on the file the index has
// there, asked as it is opened: not on another put in its place since.
func TestALabelOnAnotherFileThanTheIndexHas(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "beta": 0o755, "away": 0o700})
	p := filepath.Join(f.kb, "beta", "a.md")
	write(t, p, "its owner's\n")
	os.Chmod(p, 0o600)
	f.ix.Sweep(context.Background(), func(string) {})
	db := filepath.Join(f.ix.P.GufiIndex, "beta", "db.db")
	var n int
	sqlOne(t, db, &n, "SELECT count(*) FROM entries WHERE name = 'a.md'")
	if n != 1 {
		t.Fatal("a.md is not in the index")
	}
	// The one the index has goes elsewhere, and one everyone reads takes its name.
	if err := os.Rename(p, filepath.Join(f.kb, "away", "a.md")); err != nil {
		t.Fatal(err)
	}
	write(t, p, "everyone's\n")
	os.Chmod(p, 0o644)
	r := kb.Roots{KBRoot: f.kb, IndexBase: f.base, IndexDir: f.ix.P.IndexDir, GufiIndex: f.ix.P.GufiIndex}
	tags := &kb.Tags{Roots: r, Overlay: &kb.Overlay{Roots: r}, Indexer: kb.NoIndexer{}}
	if _, err := tags.Apply(context.Background(), []string{"beta/a.md"}, []string{"zqjvlabel"}, nil); err != nil {
		t.Fatal(err)
	}
	if raw(t, db, "zqjvlabel") {
		t.Error("the label went on the row of the file its owner kept")
	}
}

// Where the Studio reads each file's permissions against its folder's
// (STUDIO_TEXT_ACCESS=file), a file is asked that as well as who can read
// its folder's database: one its access list opens to the folder's group,
// though its own group is another, keeps its text, attributes and labels
// out.
func TestAFileAskedBothQuestions(t *testing.T) {
	t.Setenv(posixaccess.Env, "file")
	g := otherGroup(t)
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "gamma": 0o750})
	p := filepath.Join(f.kb, "gamma", "g.md")
	write(t, p, "qzjvtapir\n")
	if err := os.Chown(p, -1, g); err != nil {
		t.Skip(err)
	}
	os.Chmod(p, 0o640)
	setfacl(t, "-m", "g:"+strconv.Itoa(os.Getgid())+":r", p)
	if err := unix.Setxattr(p, "user.project", []byte("qzjvattr"), 0); err != nil {
		t.Skip(err)
	}
	st, _ := os.Stat(filepath.Join(f.kb, "gamma"))
	fst, _ := os.Stat(p)
	if posixaccess.Shared(st, fst) {
		t.Fatal("the file shares its folder's permissions; the test needs one that does not")
	}
	f.build()
	db := filepath.Join(f.ix.P.GufiIndex, "gamma", "db.db")
	r := kb.Roots{KBRoot: f.kb, IndexBase: f.base, IndexDir: f.ix.P.IndexDir, GufiIndex: f.ix.P.GufiIndex}
	tags := &kb.Tags{Roots: r, Overlay: &kb.Overlay{Roots: r}, Indexer: kb.NoIndexer{}}
	if _, err := tags.Apply(context.Background(), []string{"gamma/g.md"}, []string{"zqjvlabel"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"qzjvtapir", "qzjvattr", "zqjvlabel"} {
		if raw(t, db, s) {
			t.Errorf("%s is in the database", s)
		}
	}
}
