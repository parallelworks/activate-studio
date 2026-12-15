package extractfiles

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
)

// hasObject says whether a sqlite db has a table or view of that name.
func hasObject(t *testing.T, db, name string) bool {
	t.Helper()
	d, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	if err := d.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

// fakeIndexDir writes a db.db with the GUFI columns shards reads: one
// folder of this account's files, readable by all.
// fileKey is a file's inode and mtime.
type fileKey struct {
	ino   uint64
	mtime int64
}

func fakeIndexDir(t *testing.T, dir string, files []fileKey) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	db, err := sql.Open("sqlite", filepath.Join(dir, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	uid, gid := os.Getuid(), os.Getgid()
	for _, s := range []string{
		"CREATE TABLE summary (name TEXT, uid INT64, gid INT64, isroot INT64)",
		"CREATE TABLE entries (name TEXT, type TEXT, inode TEXT, mode INT64, uid INT64, gid INT64, mtime INT64, size INT64)",
		fmt.Sprintf("INSERT INTO summary VALUES ('d', %d, %d, 1)", uid, gid),
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files { // inode, mtime
		if _, err := db.Exec("INSERT INTO entries VALUES (?, 'f', ?, ?, ?, ?, ?, 10)", fmt.Sprintf("f%d", f.ino), fmt.Sprint(f.ino), 0o100644, uid, gid, f.mtime); err != nil {
			t.Fatal(err)
		}
	}
}

// With no --prefix, files, spread and shards write GUFI's common external
// database format: the artifact's schema, a spread tree under ext/ and
// ext_*.db shards, every record keyed by the site's file system id.
// --prefix studio still writes the Studio's older format, as before.
func TestCLIDefaultIsExt(t *testing.T) {
	t.Setenv("STUDIO_EXTRACTORS", "")
	t.Setenv("INDEX_BASE", t.TempDir())
	t.Setenv(extdb.FsidEnv, "site-fs-7")
	root := t.TempDir()
	lines := tree(t, root, map[string][]byte{"a.txt": []byte("alpha beta"), "b.md": []byte("# gamma delta")})
	list := strings.Join(lines, "\n") + "\n"
	var keys []fileKey
	for _, l := range lines {
		e, _ := ParseLine(l, DefaultDelim)
		keys = append(keys, fileKey{e.Inode, e.Mtime})
	}

	for _, c := range []struct {
		name  string
		flags []string
		ext   bool
	}{
		{"default", nil, true},
		{"ext", []string{"--prefix", "ext"}, true},
		{"studio", []string{"--prefix", "studio"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := t.TempDir()
			art := filepath.Join(base, "a.db")
			var out, errb bytes.Buffer
			args := append([]string{"files", "--out", art, "--root", root, "--strip", "ix/top", "--no-ocr"}, c.flags...)
			if rc := Main(args, strings.NewReader(list), &out, &errb); rc != 0 {
				t.Fatalf("files %d: %s", rc, errb.String())
			}
			// GUFI's artifact has the vector rows and the _sv views; the
			// Studio's older one neither.
			if got := hasObject(t, art, "studio_vectors") && hasObject(t, art, "ext_assets_by_file_sv"); got != c.ext {
				t.Errorf("artifact in GUFI's schema: %v, want %v", got, c.ext)
			}
			prefix, extra := extdb.LegacyPrefix, ""
			if c.ext {
				prefix, extra = extdb.Prefix, "site-fs-7"
			}
			a, err := extdb.CreateAs(art, prefix)
			if err != nil {
				t.Fatal(err)
			}
			st, _ := a.States()
			a.Close()
			for _, k := range keys {
				if got := st[extdb.Key{Inode: k.ino, Mtime: k.mtime, ExtraInfo: extra}]; got != extdb.StateText {
					t.Errorf("inode %d with extra_info %q: %q", k.ino, extra, got)
				}
			}

			spread := filepath.Join(base, "spread")
			out.Reset()
			if rc := Main(append(append([]string{"spread", "--spread", spread, "--fsid", "local"}, c.flags...), art), nil, &out, &errb); rc != 0 || !strings.Contains(out.String(), `"files":2`) {
				t.Fatalf("spread %d: %s %s", rc, out.String(), errb.String())
			}
			ents, _ := os.ReadDir(spread)
			var names []string
			for _, e := range ents {
				if e.IsDir() {
					names = append(names, e.Name())
				}
			}
			if len(names) != 1 || names[0] != prefix {
				t.Errorf("spread tree folders %v, want [%s]", names, prefix)
			}

			top := filepath.Join(base, "ix", "top")
			fakeIndexDir(t, top, keys)
			out.Reset()
			sargs := append([]string{"shards", "--spread", spread, "--fsid", "local", "--index", top}, c.flags...)
			if c.ext {
				sargs = append(sargs, "--extra-info", "site-fs-7")
			}
			if rc := Main(sargs, nil, &out, &errb); rc != 0 || !strings.Contains(out.String(), `"files":2`) {
				t.Fatalf("shards %d: %s %s", rc, out.String(), errb.String())
			}
			shards, _ := filepath.Glob(filepath.Join(top, "*.db"))
			var got []string
			for _, s := range shards {
				if n := filepath.Base(s); n != "db.db" {
					got = append(got, n)
				}
			}
			if len(got) == 0 {
				t.Fatal("no shards")
			}
			for _, n := range got {
				if !strings.HasPrefix(n, prefix+"_") {
					t.Errorf("shard %s, want %s_*.db (all: %v)", n, prefix, got)
				}
			}
		})
	}
}

// A --prefix that is neither format is refused, not taken for GUFI's, and
// --socket in GUFI's format needs the id of what the socket reads.
func TestCLIPrefixChecked(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{
		{"files", "--out", filepath.Join(t.TempDir(), "a.db"), "--prefix", "studo"},
		{"spread", "--spread", t.TempDir(), "--fsid", "local", "--prefix", "gufi", "a.db"},
		{"shards", "--spread", t.TempDir(), "--fsid", "local", "--index", t.TempDir(), "--prefix", ""},
		{"files", "--out", filepath.Join(t.TempDir(), "a.db"), "--socket", filepath.Join(t.TempDir(), "s")},
	} {
		errb.Reset()
		if rc := Main(args, strings.NewReader(""), &out, &errb); rc != 2 {
			t.Errorf("%v: %d %s", args, rc, errb.String())
		}
	}
	if !strings.Contains(errb.String(), "--extra-info") {
		t.Errorf("--socket without --extra-info: %s", errb.String())
	}
}
