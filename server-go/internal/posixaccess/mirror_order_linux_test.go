package posixaccess

import (
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

// passed is a folder of the test's own that everyone may pass to.
func passed(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for d := base; strings.HasPrefix(d, filepath.Clean(os.TempDir())+"/"); d = filepath.Dir(d) {
		if err := os.Chmod(d, 0o755); err != nil {
			break
		}
	}
	if at, err := Blocked(filepath.Join(base, "x")); err != nil || at != "" {
		t.Skipf("others cannot pass %s: %v", at, err)
	}
	return base
}

// reaches is what an account has on the index folder rel of index, and on
// its db.db, with the folders above it in the index passed on the way.
func reaches(t *testing.T, index, rel string, who uint32, gs ...uint32) (folder, db uint16) {
	t.Helper()
	for d := rel; d != "."; {
		d = filepath.Dir(d)
		if allows(t, filepath.Join(index, d), who, gs...)&permX == 0 {
			return 0, 0
		}
	}
	p := filepath.Join(index, rel)
	if folder = allows(t, p, who, gs...) & permRX; folder&permX != 0 {
		db = allows(t, filepath.Join(p, "db.db"), who, gs...)
	}
	return folder, db
}

// A folder closed as the one it is in opens is never reached between the
// two, nor after a pass stopped there.
func TestAFolderClosedAsItsParentOpens(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	const other = 54399
	for _, noLists := range []bool{false, true} {
		for _, stop := range []bool{false, true} {
			base := passed(t)
			src, index := filepath.Join(base, "lib"), filepath.Join(base, "index")
			was := map[string]os.FileMode{"": 0o755, "a": 0o700, "a/secret": 0o755, "a/secret/in": 0o755, "a/open": 0o755}
			tree(t, src, was, false)
			tree(t, index, was, true)
			m := &Mirror{Src: src, noLists: noLists}
			if _, err := m.Tree(context.Background(), "", index, false, true); err != nil {
				t.Fatal(err)
			}
			os.Chmod(filepath.Join(src, "a", "secret"), 0o700)
			os.Chmod(filepath.Join(src, "a"), 0o755)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var mu sync.Mutex
			held := 0
			m.between = func(rel string) {
				mu.Lock()
				defer mu.Unlock()
				held++
				for _, r := range []string{"a/secret", "a/secret/in"} {
					if f, db := reaches(t, index, r, other); f != 0 || db != 0 {
						t.Errorf("lists %v: held at %q, %s gives %d on the folder and %d on db.db", !noLists, rel, r, f, db)
					}
				}
				if stop && rel == "a" {
					cancel()
				}
			}
			_, err := m.Tree(ctx, "", index, false, false)
			if held == 0 || stop != (err != nil) {
				t.Fatalf("held %d times, %v", held, err)
			}
			if f, db := reaches(t, index, "a/secret", other); f != 0 || db != 0 {
				t.Errorf("lists %v, stopped %v: after the pass a/secret gives %d and %d", !noLists, stop, f, db)
			}
			if f := allows(t, filepath.Join(index, "a"), other); !stop && f != 5 {
				t.Errorf("lists %v: a gives %d after a whole pass", !noLists, f)
			}
		}
	}
}

// What two accesses both allow gives nobody more than either does.
func TestBothGivesNobodyMoreThanEither(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	given := 0
	for range 60000 {
		a, b := random(r), random(r)
		me := 1 + r.Uint32N(accounts+1)
		es, _ := ofEntries(a.uid, a.gid, a.es).both(ofEntries(b.uid, b.gid, b.es), nil).list(me, 7)
		gid := 100 + r.Uint32N(teams)
		for who := uint32(1); who <= accounts; who++ {
			var gs []uint32
			for g := uint32(100); g < 100+teams; g++ {
				if r.IntN(2) == 0 {
					gs = append(gs, g)
				}
			}
			for _, want := range []uint16{1, 2, 4, 5} {
				if who == me || !kernel(me, gid, es, who, gs, want) {
					continue
				}
				if !kernel(a.uid, a.gid, a.es, who, gs, want) || !kernel(b.uid, b.gid, b.es, who, gs, want) {
					t.Fatalf("account %d in %v has %d\n%+v\n%+v\n%+v", who, gs, want, es, a, b)
				}
				given++
			}
		}
	}
	if given < 1000 {
		t.Errorf("given %d times", given)
	}
}

// full is an access list with as many accounts as its file system holds.
func full(t *testing.T, p string) int {
	t.Helper()
	n := 0
	for step := 256; step > 0; step /= 2 {
		for {
			es := []entry{{tagUserObj, 7, noID}, {tagGroupObj, 0, noID}, {tagMask, 5, noID}, {tagOther, 0, noID}}
			for i := range n + step {
				es = append(es, entry{tagUser, 5, uint32(60000 + i)})
			}
			if n+step > 4000 || unix.Lsetxattr(p, aclAccess, encode(es), 0) != nil {
				break
			}
			n += step
		}
	}
	if n == 0 || n > 3000 {
		t.Skipf("this file system has no limit to test with: %d", n)
	}
	return n
}

// A source folder whose list is as long as the file system takes: the index
// folder needs two entries more, stays closed, and the pass goes on.
func TestAListThatDoesNotFit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	base := passed(t)
	src, index := filepath.Join(base, "lib"), filepath.Join(base, "index")
	modes := map[string]os.FileMode{"": 0o755, "a": 0o755, "a/full": 0o700, "a/full/in": 0o755, "a/shut": 0o700, "b": 0o755}
	tree(t, src, modes, false)
	full(t, filepath.Join(src, "a", "full"))
	modes["a/shut"], modes["a/full"] = 0o755, 0o755
	for _, fresh := range []bool{true, false} {
		os.RemoveAll(index)
		tree(t, index, modes, true)
		m := &Mirror{Src: src}
		rep, err := m.Tree(context.Background(), "", index, false, fresh)
		if err != nil {
			t.Fatalf("fresh %v: the pass stopped: %v", fresh, err)
		}
		if rep.Folders != 6 || rep.Closed != 1 || strings.Join(rep.Examples, " ") != "a/full" {
			t.Errorf("fresh %v: %+v", fresh, rep)
		}
		if len(rep.Stale) != 0 {
			t.Errorf("fresh %v: read again at every sync: %v", fresh, rep.Stale)
		}
		for _, who := range []uint32{60000, 54399} {
			for _, p := range []string{"a/full", "a/full/db.db", "a/shut", "a/shut/db.db"} {
				if got := allows(t, filepath.Join(index, p), who, uint32(os.Getgid())); got != 0 {
					t.Errorf("fresh %v: %s gives %d %d", fresh, p, who, got)
				}
			}
			for _, p := range []string{"", "a", "b"} {
				if f, db := reaches(t, index, p, who); f != 5 || db != 4 {
					t.Errorf("fresh %v: %q gives %d %d and %d", fresh, p, who, f, db)
				}
			}
		}
		if again, err := m.Tree(context.Background(), "", index, false, false); err != nil || again.Closed != 1 || len(again.Stale) != 0 {
			t.Errorf("fresh %v, again: %+v %v", fresh, again, err)
		}
	}
}

func TestWhichFolderAnIndexFolderIsOf(t *testing.T) {
	read := Folder{Dev: 1, Ino: 2, Born: 3}
	for _, c := range []struct {
		now         Folder
		fresh, live bool
	}{
		{read, true, true},
		{Folder{1, 9, 3}, false, false}, // another put in its place
		{Folder{1, 2, 8}, false, false}, // deleted, and its inode used again
		{Folder{7, 2, 3}, false, true},  // its file system mounted again
		{Folder{1, 2, 0}, true, true},   // no times of making here
	} {
		if f, l := c.now.is(read, true), c.now.is(read, false); f != c.fresh || l != c.live {
			t.Errorf("%+v: %v as it is built, %v in use", c.now, f, l)
		}
	}
	// A link is no folder, and what is known of one is of the folder opened.
	base := t.TempDir()
	os.Mkdir(filepath.Join(base, "a"), 0o710)
	os.Symlink("a", filepath.Join(base, "link"))
	if _, _, err := ofFolder(filepath.Join(base, "link")); err == nil {
		t.Error("a link was followed")
	}
	a, f, err := ofFolder(filepath.Join(base, "a"))
	st, _ := os.Stat(filepath.Join(base, "a"))
	if b, _ := OfStat(filepath.Join(base, "a"), st); err != nil || f.Ino == 0 || f.Dev == 0 || a.Other != b.Other || a.wider(b, 0) || b.wider(a, 0) {
		t.Errorf("%+v %+v %v", a, f, err)
	}
}
