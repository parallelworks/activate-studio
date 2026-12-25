package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// The attributes of a file that fewer people can read than its folder are
// not in the folder's database, at any depth, nor is a label put on it in
// the Studio.
func TestAttributesOfANarrowerFile(t *testing.T) {
	for _, depth := range []string{"names", "text"} {
		f := newSignedIn(t)
		passed(filepath.Dir(f.kb))
		at := func(p string) string { return filepath.Join(f.kb, p) }
		set := func(p, value string) {
			t.Helper()
			if err := unix.Setxattr(at(p), "user.project", []byte(value), 0); err != nil {
				t.Skipf("no attributes here: %v", err)
			}
		}
		write(t, at("alpha/mine.bin"), "x")
		write(t, at("beta/mine.md"), "y\n")
		for p, m := range map[string]os.FileMode{"": 0o755, "alpha": 0o755, "beta": 0o755, "alpha/note.md": 0o644, "alpha/mine.bin": 0o600, "beta/mine.md": 0o600, "beta/note.md": 0o644} {
			os.Chmod(at(p), m)
		}
		set("alpha/note.md", "qopenvalue")
		set("alpha/mine.bin", "qzjvsecret")
		set("beta/mine.md", "kxwqsecret")
		set("alpha", "qfoldervalue")
		if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": depth}); err != nil {
			t.Fatal(err)
		}
		f.build()
		f.setAccess(true, "")
		alpha, beta := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db"), filepath.Join(f.ix.P.GufiIndex, "beta", "db.db")
		check := func(when string) {
			t.Helper()
			if access(t, alpha) != "group::r-- other::r--" {
				t.Fatalf("%s, %s: alpha's database is %s", depth, when, access(t, alpha))
			}
			if raw(t, alpha, "qzjvsecret") || raw(t, beta, "kxwqsecret") {
				t.Errorf("%s, %s: the value of a file its owner alone can read is in a database open to everyone", depth, when)
			}
			if !raw(t, alpha, "qopenvalue") || !raw(t, alpha, "qfoldervalue") {
				t.Errorf("%s, %s: the value of an open file, or of the folder, is gone", depth, when)
			}
		}
		check("built")
		// One closed since, and one that gets its value now.
		write(t, at("alpha/late.md"), "z\n")
		os.Chmod(at("alpha/late.md"), 0o600)
		set("alpha/late.md", "jqxzsecret")
		set("beta/note.md", "vbnqsecret")
		f.ix.Sweep(context.Background(), func(string) {})
		if !raw(t, beta, "vbnqsecret") {
			t.Errorf("%s: an open file's value is not in the index", depth)
		}
		os.Chmod(at("beta/note.md"), 0o600)
		f.ix.Sweep(context.Background(), func(string) {})
		check("a sync")
		if raw(t, alpha, "jqxzsecret") || raw(t, beta, "vbnqsecret") {
			t.Errorf("%s: after a sync, the value of a file closed or new is in the database", depth)
		}

		// Labels, put on the files and in the index at once.
		r := kb.Roots{KBRoot: f.kb, IndexBase: f.base, IndexDir: f.ix.P.IndexDir, GufiIndex: f.ix.P.GufiIndex}
		tags := &kb.Tags{Roots: r, Overlay: &kb.Overlay{Roots: r}, Indexer: kb.NoIndexer{}}
		if _, err := tags.Apply(context.Background(), []string{"alpha/mine.bin", "alpha/note.md"}, []string{"wqjvlabel"}, nil); err != nil {
			t.Fatal(err)
		}
		var mine, open int
		sqlOne(t, alpha, &mine, "SELECT count(*) FROM xattrs_pwd x JOIN entries e ON e.inode = x.inode WHERE e.name = 'mine.bin'")
		sqlOne(t, alpha, &open, "SELECT count(*) FROM xattrs_pwd x JOIN entries e ON e.inode = x.inode WHERE e.name = 'note.md' AND CAST(x.value AS TEXT) = 'wqjvlabel'")
		if mine != 0 || open != 1 {
			t.Errorf("%s: labels in the index: %d of the closed file, %d of the open one", depth, mine, open)
		}
		if got := kb.ReadTags(at("alpha/mine.bin")); len(got) != 1 || got[0] != "wqjvlabel" {
			t.Errorf("%s: the closed file's label: %v", depth, got)
		}
	}
}

// A file put in place of a closed one after GUFI read it: the value is the
// closed file's.
func TestAttributesOfAFileReplaced(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	mine := filepath.Join(f.kb, "alpha", "mine.md")
	write(t, mine, "x\n")
	if err := unix.Setxattr(mine, "user.project", []byte("qzjvsecret"), 0); err != nil {
		t.Skip(err)
	}
	os.Chmod(mine, 0o600)
	f.ix.gufiDone = func() {
		os.Rename(mine, mine+".kept")
		write(t, mine, "open\n")
		os.Chmod(mine, 0o644)
	}
	if err := f.job(func(c *jobCtx) error { return c.indexSubtree("alpha") }); err != nil {
		t.Fatal(err)
	}
	if raw(t, filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db"), "qzjvsecret") {
		t.Error("a closed file's value is in the database, with an open file by its name")
	}
}
