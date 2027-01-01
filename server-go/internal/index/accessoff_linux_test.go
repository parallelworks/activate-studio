package index

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// layout gives f's library folders of several modes.
func layout(t *testing.T, f *fixture) {
	t.Helper()
	passed(filepath.Dir(f.kb))
	passed(filepath.Dir(f.ix.P.GufiIndex))
	for p, m := range map[string]os.FileMode{"": 0o755, "alpha": 0o750, "beta": 0o755, "beta/inner": 0o700} {
		if err := os.Chmod(filepath.Join(f.kb, p), m); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(filepath.Join(f.kb, "beta", "note.md"), 0o600)
}

// hasACL reports whether p carries an access control list.
func hasACL(p string) bool {
	_, err := unix.Lgetxattr(p, "system.posix_acl_access", nil)
	return err == nil
}

// shape is what an index tree holds, by path: each folder's and file's
// mode, whether it has an access list, and each database's tables, rows
// of entries, and text by file name.
func shape(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, p)
		st, _ := os.Lstat(p)
		s := fmt.Sprintf("%v acl=%v", st.Mode(), hasACL(p))
		if d.Name() == "db.db" {
			s += " " + tablesOf(t, p)
		}
		out[rel] = s
		return nil
	})
	return out
}

func tablesOf(t *testing.T, db string) string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var tables []string
	rows, err := c.Query("SELECT name FROM sqlite_master WHERE type IN ('table', 'view') ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	var n int
	c.QueryRow("SELECT count(*) FROM entries").Scan(&n)
	var text []string
	if slices.Contains(tables, "words") {
		for _, w := range words(t, db) {
			text = append(text, w[1]+":"+w[2])
		}
	}
	return fmt.Sprintf("tables=%s entries=%d text=%s", strings.Join(tables, ","), n, strings.Join(text, "|"))
}

// disk is each path of a tree as the file system has it: what a rewrite,
// a change of mode or a file put in its place changes.
func disk(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		st, _ := os.Lstat(p)
		s := st.Sys().(*syscall.Stat_t)
		rel, _ := filepath.Rel(root, p)
		out[rel] = fmt.Sprintf("%v %d %d %d.%d %d.%d acl=%v", st.Mode(), st.Size(), s.Ino, s.Mtim.Sec, s.Mtim.Nsec, s.Ctim.Sec, s.Ctim.Nsec, hasACL(p))
		return nil
	})
	return out
}

func differ(a, b map[string]string) []string {
	var out []string
	for k, v := range a {
		if b[k] != v {
			out = append(out, fmt.Sprintf("%s: %q, then %q", k, v, b[k]))
		}
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			out = append(out, fmt.Sprintf("%s: none, then %q", k, v))
		}
	}
	slices.Sort(out)
	return out
}

// With the setting never turned on, the index is GUFI's as before: no
// record of the choice or of groups, no access list, each folder with its
// source folder's mode; and a start and a sync with nothing changed leave
// every file of it as it was.
func TestTheSettingNeverTurnedOn(t *testing.T) {
	f := newSignedIn(t)
	layout(t, f)
	f.build()
	for _, name := range []string{"index-access.json", "index-access-groups.json"} {
		if exists(filepath.Join(f.base, name)) {
			t.Errorf("%s is there", name)
		}
	}
	if f.a.FolderPermissions() || f.ix.FollowsFiles() {
		t.Error("on")
	}
	for rel, s := range shape(t, f.ix.P.GufiIndex) {
		if strings.Contains(s, "acl=true") {
			t.Errorf("%s has an access list", rel)
		}
		if src, err := os.Stat(filepath.Join(f.kb, rel)); err == nil && src.IsDir() {
			if idx, _ := os.Stat(filepath.Join(f.ix.P.GufiIndex, rel)); idx.Mode().Perm() != src.Mode().Perm() {
				t.Errorf("%s: %v, its source %v", rel, idx.Mode().Perm(), src.Mode().Perm())
			}
		}
	}
	before := disk(t, f.ix.P.GufiIndex)
	g := f.again()
	g.ix.openAtStart(context.Background())
	g.ix.Sweep(context.Background(), func(string) {})
	if d := differ(before, disk(t, g.ix.P.GufiIndex)); len(d) > 0 {
		t.Errorf("a start and a sync changed the index:\n%s", strings.Join(d, "\n"))
	}
}

// Turned on and off again, the index is the one built with it never on:
// the same folders and files, modes, tables and text, and no access list;
// and the record of groups is gone.
func TestTheSettingOnAndOffAgain(t *testing.T) {
	never := newSignedIn(t)
	layout(t, never)
	never.build()
	f := newSignedIn(t)
	layout(t, f)
	f.build()
	f.setAccess(true, "")
	if f.a.FolderPermissions() == false {
		t.Fatal("not on")
	}
	f.setAccess(false, "")
	if f.a.FolderPermissions() || f.ix.FollowsFiles() {
		t.Error("still on")
	}
	if d := differ(shape(t, never.ix.P.GufiIndex), shape(t, f.ix.P.GufiIndex)); len(d) > 0 {
		t.Errorf("not the index built with it never on:\n%s", strings.Join(d, "\n"))
	}
	if exists(filepath.Join(f.base, "index-access-groups.json")) {
		t.Error("the record of groups is still there")
	}
}
