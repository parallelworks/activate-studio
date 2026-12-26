package posixaccess

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// tree makes folders of the modes given, each with a db.db as an index has.
func tree(t *testing.T, root string, modes map[string]os.FileMode, db bool) {
	t.Helper()
	for rel := range modes {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatal(err)
		}
		if db {
			if err := os.WriteFile(filepath.Join(root, rel, "db.db"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for rel, m := range modes {
		if err := os.Chmod(filepath.Join(root, rel), m); err != nil {
			t.Fatal(err)
		}
	}
}

func facl(t *testing.T, args ...string) {
	t.Helper()
	if b, err := exec.Command("setfacl", args...).CombinedOutput(); err != nil {
		t.Skipf("setfacl %v: %v %s", args, err, b)
	}
}

func modeAt(t *testing.T, p string) os.FileMode {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func listed(p string) bool { _, err := getxattr(p, aclAccess); return err == nil }

// allows is what an index path gives an account in groups it is in.
func allows(t *testing.T, p string, who uint32, gs ...uint32) uint16 {
	t.Helper()
	st, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	uid, gid, mode, _ := idsOf(st)
	es := []entry{{tagUserObj, uint16(mode >> 6 & 7), noID}, {tagGroupObj, uint16(mode >> 3 & 7), noID}, {tagOther, uint16(mode & 7), noID}}
	if b, err := getxattr(p, aclAccess); err == nil {
		if es, err = decode(b); err != nil {
			t.Fatal(err)
		}
	}
	got := uint16(0)
	for _, w := range []uint16{1, 2, 4} {
		if kernel(uid, gid, es, who, gs, w) {
			got |= w
		}
	}
	return got
}

func TestTheIndexTakesItsSourcesPermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	base := t.TempDir()
	src, index := filepath.Join(base, "lib"), filepath.Join(base, "index")
	tree(t, src, map[string]os.FileMode{"": 0o755, "open": 0o755, "closed": 0o700, "lent": 0o700, "pass": 0o711, "pass/in": 0o755, "team": 0o750}, false)
	tree(t, index, map[string]os.FileMode{"": 0o777, "open": 0o755, "closed": 0o700, "lent": 0o750, "pass": 0o711, "pass/in": 0o755, "team": 0o750, "gone": 0o755, "gone/in": 0o755, "linked": 0o755, "linked/in": 0o755}, true)
	facl(t, "-m", "u:54321:rx", filepath.Join(src, "lent"))
	os.Symlink(filepath.Join(src, "open"), filepath.Join(src, "linked"))
	os.Mkdir(filepath.Join(src, "open", "in"), 0o755)
	os.WriteFile(filepath.Join(index, "open", "notes"), nil, 0o644)
	// An index folder under a default list hands it on to what is made in it.
	facl(t, "-d", "-m", "u:54399:rwx", filepath.Join(index, "open"))
	facl(t, "-m", "u:54399:rwx", filepath.Join(index, "closed"))
	gid := uint32(os.Getgid())
	const lent, other = 54321, 54399

	m := &Mirror{Src: src, Dry: true}
	dry, err := m.Tree(context.Background(), "", index, false, true)
	if err != nil || dry.Folders != 11 || dry.Open < 6 || modeAt(t, index) != 0o777 {
		t.Fatalf("dry: %+v %v, the top is %o", dry, err, modeAt(t, index))
	}
	m.Dry = false
	rep, err := m.Tree(context.Background(), "", index, false, true)
	if err != nil || rep.Open != dry.Open || rep.Closed != 4 || rep.Narrowed != 0 {
		t.Fatalf("%+v, dry %+v: %v", rep, dry, err)
	}
	// The temporary folder above is this account's alone or not, so the
	// top follows it; below, each follows its own.
	if w := allows(t, index, other) & 2; w != 0 {
		t.Error("others write in the top")
	}
	for _, c := range []struct {
		rel        string
		who        uint32
		in         []uint32
		folder, db uint16
	}{
		{"open", other, nil, 5, 4}, {"closed", other, []uint32{gid}, 0, 0}, {"lent", lent, nil, 5, 4}, {"lent", other, []uint32{gid}, 0, 0},
		{"pass", other, nil, 1, 0}, {"pass/in", other, nil, 5, 4}, {"team", 54322, []uint32{gid}, 5, 4}, {"team", other, nil, 0, 0},
		{"gone", other, []uint32{gid}, 0, 0}, {"gone/in", other, nil, 0, 0}, {"linked", other, nil, 0, 0}, {"linked/in", other, nil, 0, 0},
	} {
		d := filepath.Join(index, c.rel)
		if f, b := allows(t, d, c.who, c.in...), allows(t, filepath.Join(d, "db.db"), c.who, c.in...); f != c.folder || b != c.db {
			t.Errorf("%s: %d in %v has %d on the folder and %d on db.db, not %d and %d", c.rel, c.who, c.in, f, b, c.folder, c.db)
		}
	}
	if allows(t, filepath.Join(index, "open", "notes"), other) != 0 {
		t.Error("a file beside db.db is open")
	}
	if listed(filepath.Join(index, "open")) {
		t.Error("a folder open to all carries a list")
	}
	if _, err := getxattr(filepath.Join(index, "open"), aclDefault); err == nil {
		t.Error("the default list is still there")
	}

	// A second pass changes nothing.
	ctime := func(rel string) unix.Timespec {
		var st unix.Stat_t
		if err := unix.Lstat(filepath.Join(index, rel), &st); err != nil {
			t.Fatal(err)
		}
		return st.Ctim
	}
	was := map[string]unix.Timespec{}
	all := []string{"", "open", "lent", "lent/db.db", "closed", "pass", "pass/db.db", "gone"}
	for _, r := range all {
		was[r] = ctime(r)
	}
	if rep, err = m.Tree(context.Background(), "", index, false, true); err != nil || rep.Open != 0 {
		t.Errorf("again: %+v %v", rep, err)
	}
	for _, r := range all {
		if ctime(r) != was[r] {
			t.Errorf("%q was changed again", r)
		}
	}

	// Taken back, it closes; closed, it opens.
	facl(t, "-x", "u:54321", filepath.Join(src, "lent"))
	os.Chmod(filepath.Join(src, "closed"), 0o755)
	if rep, err = m.Tree(context.Background(), "", index, false, true); err != nil || rep.Open != 1 {
		t.Errorf("after a change: %+v %v", rep, err)
	}
	if allows(t, filepath.Join(index, "lent"), lent) != 0 || allows(t, filepath.Join(index, "closed"), other) != 5 {
		t.Error("the change did not reach the index")
	}
	// A folder above made private shuts the top.
	os.Chmod(base, 0o700)
	m.Tree(context.Background(), "", index, true, true)
	if allows(t, index, other) != 0 {
		t.Error("the top is open below a closed folder")
	}
}

// A database in use is closed further by a pass, and opens only when it is
// a new one: what it holds was chosen for those who could open it then.
func TestADatabaseInUseIsNotOpened(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	base := t.TempDir()
	src, index := filepath.Join(base, "lib"), filepath.Join(base, "index")
	modes := map[string]os.FileMode{"": 0o755, "a": 0o700, "b": 0o750, "c": 0o755}
	tree(t, src, modes, false)
	tree(t, index, modes, true)
	const other = 54399
	gid := uint32(os.Getgid())
	db := func(rel string, who uint32, gs ...uint32) uint16 {
		return allows(t, filepath.Join(index, rel, "db.db"), who, gs...)
	}
	for _, noLists := range []bool{false, true} {
		for rel, m := range modes {
			os.Chmod(filepath.Join(src, rel), m)
		}
		m := &Mirror{Src: src, noLists: noLists}
		pass := func(fresh bool) []string {
			t.Helper()
			rep, err := m.Tree(context.Background(), "", index, false, fresh)
			if err != nil {
				t.Fatal(err)
			}
			return rep.Stale
		}
		pass(true)
		if got := pass(false); len(got) != 0 {
			t.Errorf("lists %v: nothing changed, and to read again: %v", !noLists, got)
		}
		// a opens to everyone, b to others than its group alone, c closes.
		os.Chmod(filepath.Join(src, "a"), 0o755)
		os.Chmod(filepath.Join(src, "b"), 0o705)
		os.Chmod(filepath.Join(src, "c"), 0o700)
		for i := range 2 {
			got := pass(false)
			slices.Sort(got)
			want := "a b"
			if noLists && i > 0 {
				want = "a" // b is as closed as a mode has to leave it
			}
			if strings.Join(got, " ") != want {
				t.Errorf("lists %v: to read again: %v", !noLists, got)
			}
			if allows(t, filepath.Join(index, "a"), other) != 5 || db("a", other) != 0 || db("a", 54322, gid) != 0 || db("b", other) != 0 || db("b", 54322, gid) != 0 || db("c", other) != 0 {
				t.Errorf("lists %v: a database in use was opened: a %d, b %d %d, c %d", !noLists, db("a", other), db("b", other), db("b", 54322, gid), db("c", other))
			}
		}
		if pass(true); db("a", other) != 4 || db("b", 54322, gid) != 0 || len(pass(false)) != 0 {
			t.Errorf("lists %v: read again: a %d, b %d", !noLists, db("a", other), db("b", 54322, gid))
		}
		// One opened after its text was chosen opens to those it was for.
		was, _, _ := Of(filepath.Join(src, "c"))
		m.Judged(filepath.Join(src, "c"), was)
		os.Chmod(filepath.Join(src, "c"), 0o755)
		if got := pass(true); db("c", other) != 0 || len(got) != 1 {
			t.Errorf("lists %v: opened while it was read: %d, %v", !noLists, db("c", other), got)
		}
	}
}

func TestAFileSystemWithoutLists(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	base := t.TempDir()
	src, index := filepath.Join(base, "lib"), filepath.Join(base, "index")
	modes := map[string]os.FileMode{"": 0o755, "open": 0o755, "closed": 0o700, "team": 0o750, "lent": 0o700}
	tree(t, src, modes, false)
	tree(t, index, modes, true)
	facl(t, "-m", "u:54321:rx", filepath.Join(src, "lent"))
	m := &Mirror{Src: src, noLists: true}
	rep, err := m.Tree(context.Background(), "", index, false, true)
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]os.FileMode{"open": 0o755, "closed": 0o700, "team": 0o750, "lent": 0o700} {
		if got := modeAt(t, filepath.Join(index, rel)); got != want {
			t.Errorf("%s: %o, not %o", rel, got, want)
		}
	}
	if got := modeAt(t, filepath.Join(index, "team", "db.db")); got != 0o640 {
		t.Errorf("team's db.db: %o", got)
	}
	// Who it was lent to cannot be said here, and the report says so.
	if rep.Narrowed < 1 || !strings.Contains(strings.Join(rep.Examples, " "), "lent") {
		t.Errorf("%+v", rep)
	}
	// A source in a group this account is not in: closed, not left to its own.
	if st, err := os.Stat("/etc/shadow"); err == nil && st.Mode().Perm() == 0o640 {
		a, _, _ := Of("/etc/shadow")
		p := filepath.Join(index, "open")
		lst, _ := os.Lstat(p)
		if _, narrowed, err := (putter{noLists: true}).put(p, lst, a.each(func(p uint16) uint16 { return p | p>>2 }).folder(), 7); err != nil || !narrowed || modeAt(t, p) != 0o700 {
			t.Errorf("another group's: narrowed %v, %v, %o", narrowed, err, modeAt(t, p))
		}
	}
}

// The check names the folders closed to some people nearest the top first,
// the same ones each time, and counts them all: the walk reaches them in
// no set order.
func TestTheCheckNamesTheSameClosedFoldersNearestTheTopFirst(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	base := t.TempDir()
	src, index := filepath.Join(base, "lib"), filepath.Join(base, "index")
	// The top closed too, so it is first.
	modes := map[string]os.FileMode{"": 0o750, "a": 0o755, "a/b": 0o755}
	for _, rel := range []string{"zeta", "alpha", "a/deep", "a/b/deeper", "a/b/deepest", "mid", "beta", "a/shut", "omega"} {
		modes[rel] = 0o750
	}
	tree(t, src, modes, false)
	tree(t, index, modes, true)
	want := []string{"", "alpha", "beta", "mid", "omega"}
	for i := 0; i < 6; i++ {
		rep, err := (&Mirror{Src: src, Dry: true}).Tree(context.Background(), "", index, false, true)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range rep.Shut {
			got = append(got, s.Path)
		}
		if rep.Restricted != 10 || !slices.Equal(got, want) {
			t.Fatalf("check %d: %d closed, named %q, not 10 and %q", i, rep.Restricted, got, want)
		}
	}
}
