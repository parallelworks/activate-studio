package index

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// A source folder others can open and the Studio's account cannot: what is
// in it cannot be read again, so its index is closed, and says why.
func TestAFolderTheStudioCannotList(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	for name, change := range map[string]func(alpha string){
		"another in its place": func(alpha string) {
			os.Chmod(alpha, 0o700)
			os.Rename(alpha, alpha+".away")
			os.MkdirAll(filepath.Join(alpha, "in"), 0o755)
			// With a file of its own: another folder found empty is kept
			// as the last pass indexed it (HeldFolders), which is not
			// what this test is about.
			os.WriteFile(filepath.Join(alpha, "in", "other.md"), []byte("another folder's note\n"), 0o644)
			os.Chmod(alpha, 0o055)
		},
		"the Studio shut out": func(alpha string) {
			os.Chmod(filepath.Join(alpha, "note.md"), 0o600)
			os.Chmod(alpha, 0o055)
		},
		"listed and not entered": func(alpha string) {
			os.Chmod(filepath.Join(alpha, "note.md"), 0o600)
			os.Chmod(alpha, 0o455)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755, "alpha/in": 0o755})
			alpha := filepath.Join(f.kb, "alpha")
			t.Cleanup(func() { os.Chmod(alpha, 0o755) })
			change(alpha)
			for i := range 3 {
				f.ix.Sweep(context.Background(), func(string) {})
				for _, p := range []string{"alpha", "alpha/db.db", "alpha/in", "alpha/in/db.db"} {
					if got := access(t, filepath.Join(f.ix.P.GufiIndex, p)); got != closed {
						t.Errorf("after sync %d, %s is %s", i+1, p, got)
					}
				}
			}
			rep := f.ix.accessAnswer().Report
			if rep == nil || rep.Closed < 1 || rep.Unlisted != 1 || !strings.Contains(strings.Join(rep.Examples, " "), "alpha") {
				t.Errorf("the report: %+v", rep)
			}
			// Let in again, it opens with what is there now.
			os.Chmod(alpha, 0o755)
			f.ix.Sweep(context.Background(), func(string) {})
			db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
			if got := access(t, db); got != "group::r-- other::r--" || raw(t, db, "wombatfish") {
				t.Errorf("let in again: %s", got)
			}
			f.ix.Sweep(context.Background(), func(string) {})
			if rep := f.ix.accessAnswer().Report; rep.Closed != 0 || rep.Unlisted != 0 {
				t.Errorf("let in again, the report: %+v", rep)
			}
		})
	}
}

// An account named on a folder above the library, and let in to the library
// by its group: what the top's database has says the same as what it is to
// have, and is not read again at every sync.
func TestTheTopBelowAFolderThatNamesAMember(t *testing.T) {
	eveIn(t)
	f := newSignedIn(t)
	dir := filepath.Dir(f.kb)
	passed(dir)
	os.Chmod(f.kb, 0o750)
	if b, err := exec.Command("setfacl", "-m", "u:54321:rx", dir).CombinedOutput(); err != nil {
		t.Skipf("%s", b)
	}
	passed(filepath.Dir(f.ix.P.GufiIndex))
	f.build()
	f.setAccess(true, "")
	db := filepath.Join(f.ix.P.GufiIndex, "db.db")
	inode := func() uint64 { st, _ := os.Stat(db); return inodeOf(db, st) }
	reads := func(when string) {
		t.Helper()
		if got := access(t, db); !strings.Contains(got, "user:54321:r--") || !strings.Contains(got, fmt.Sprintf("group:%d:r--", os.Getgid())) {
			t.Errorf("%s the top's database is %s", when, got)
		}
	}
	reads("built,")
	f.ix.Sweep(context.Background(), func(string) {})
	was := inode()
	for i := range 4 {
		if st := f.ix.mirrorAll(context.Background(), func(string) {}); len(st) != 0 {
			t.Errorf("pass %d, nothing changed, and to read again: %v", i+1, st)
		}
		f.ix.Sweep(context.Background(), func(string) {})
		reads(fmt.Sprintf("after sync %d,", i+2))
	}
	if inode() != was {
		t.Error("read again at every sync")
	}
	// Named with less above, it loses that and the others keep what they had.
	exec.Command("setfacl", "-m", "u:54321:-", dir).Run()
	f.ix.mirrorAll(context.Background(), func(string) {})
	if got := access(t, db); strings.Contains(got, "user:54321:r") || !strings.Contains(got, fmt.Sprintf("group:%d:r--", os.Getgid())) {
		t.Errorf("shut out above, the top's database is %s", got)
	}
}

// hangs has the system's name service not answer.
func hangs(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	write(t, filepath.Join(bin, "getent"), "#!/bin/sh\nsleep 30\n")
	os.Chmod(filepath.Join(bin, "getent"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

// With a name service that hangs, what must close closes first, all the
// accounts together wait once, and a pass that is stopped stops.
func TestAPassWithANameServiceThatHangs(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	used := map[uint32][]uint32{}
	for id := uint32(54321); id < 54325; id++ {
		used[id] = []uint32{uint32(os.Getgid())}
	}
	if err := f.ix.keepRelied(used, nil); err != nil {
		t.Fatal(err)
	}
	hangs(t)
	alpha := filepath.Join(f.ix.P.GufiIndex, "alpha")
	os.Chmod(filepath.Join(f.kb, "alpha"), 0o700)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan time.Duration, 1)
	t0 := time.Now()
	go func() { f.ix.mirrorAll(ctx, func(string) {}); done <- time.Since(t0) }()
	for access(t, alpha) != closed && time.Since(t0) < 3*time.Second {
		time.Sleep(20 * time.Millisecond)
	}
	if access(t, alpha) != closed {
		t.Error("alpha is open while the accounts are looked up")
	}
	cancel()
	if took := <-done; took > 4*time.Second {
		t.Errorf("a stopped pass took %s", took)
	}
	t0 = time.Now()
	f.ix.mirrorAll(context.Background(), func(string) {})
	if took := time.Since(t0); took > 9*time.Second {
		t.Errorf("four accounts took %s", took)
	}
	if got := access(t, alpha); got != closed {
		t.Errorf("alpha is %s", got)
	}
}

// A job that waits for a pass stops when it is cancelled.
func TestAJobWaitingForAPassStops(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	in, out := make(chan struct{}), make(chan struct{})
	f.ix.passing = func() { close(in); <-out }
	passDone := make(chan struct{})
	go func() { f.ix.mirrorAll(context.Background(), func(string) {}); close(passDone) }()
	<-in
	rec, err := f.ix.enqueue("folder", "", "test", func(c *jobCtx) error {
		time.AfterFunc(100*time.Millisecond, func() { f.do("POST", fmt.Sprintf("/api/index/job/%d/cancel", c.rec.pub.ID), nil) })
		return c.placing(func() error { return nil })
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-rec.done:
	case <-time.After(3 * time.Second):
		t.Error("it waits for the pass though it is cancelled")
	}
	close(out)
	<-passDone
	<-rec.done
	f.ix.passing = nil
}

// readByGroup is a Studio whose index holds the text of alpha/note.md, read
// by eve only by a group.
func readByGroup(t *testing.T) (f *fixture, member, db string) {
	t.Helper()
	member = eveIn(t)
	f = newSignedIn(t)
	passed(filepath.Dir(f.kb))
	alpha := filepath.Join(f.kb, "alpha")
	os.Chmod(f.kb, 0o755)
	os.Chmod(filepath.Join(alpha, "note.md"), 0o640)
	os.Chmod(alpha, 0o750)
	if b, err := exec.Command("setfacl", "-m", "u:54321:rx", alpha).CombinedOutput(); err != nil {
		t.Skipf("%s", b)
	}
	f.build()
	if _, err := os.Stat(filepath.Join(f.base, "index-access-groups.json")); err == nil {
		t.Fatal("a record of groups with the setting off")
	}
	f.setAccess(true, "")
	db = filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	if !raw(t, db, "wombatfish") {
		t.Fatal("eve is in the group, and the text is not in the index")
	}
	return f, member, db
}

// The record of the groups the text rests on, damaged or gone: the text is
// read again, with the groups as they are now, and Settings says so.
func TestTheGroupsRecordDamagedOrGone(t *testing.T) {
	for name, harm := range map[string]func(file string){
		"damaged":                      func(file string) { os.WriteFile(file, []byte(`{"in":{"543`), 0o600) },
		"emptied":                      func(file string) { os.WriteFile(file, nil, 0o600) },
		"not ours":                     func(file string) { os.WriteFile(file, []byte("{}"), 0o600) },
		"gone":                         func(file string) { os.Remove(file) },
		"gone, and a label kept since": func(file string) { os.Remove(file) },
	} {
		t.Run(name, func(t *testing.T) {
			f, member, db := readByGroup(t)
			file := filepath.Join(f.base, "index-access-groups.json")
			harm(file)
			write(t, member, "54321\n")
			if strings.Contains(name, "label") {
				if err := f.ix.keepRelied(map[uint32][]uint32{54399: {7}}, nil); err != nil {
					t.Fatal(err)
				}
			}
			f = f.again()
			var said []string
			var mu sync.Mutex
			st := f.ix.mirrorAll(context.Background(), func(s string) { mu.Lock(); said = append(said, s); mu.Unlock() })
			if !st["alpha"] || access(t, db) != closed {
				t.Errorf("before it is read again: %v, %s", st, access(t, db))
			}
			if v := f.ix.accessAnswer(); v.Rereading < 1 || !strings.Contains(strings.Join(said, "\n"), "record") {
				t.Errorf("Settings is told %d, the log %q", v.Rereading, said)
			}
			f.ix.Sweep(context.Background(), func(string) {})
			if raw(t, db, "wombatfish") || !strings.Contains(access(t, db), "user:54321:r--") {
				t.Errorf("read again: %s", access(t, db))
			}
			st0, _ := os.Stat(db)
			f.ix.Sweep(context.Background(), func(string) {})
			if st1, _ := os.Stat(db); inodeOf(db, st0) != inodeOf(db, st1) || f.ix.accessAnswer().Rereading != 0 {
				t.Error("read again at every sync")
			}
		})
	}
}

// A first build with permissions has no record yet, and is not read again.
func TestTheFirstBuildHasNoGroupsRecord(t *testing.T) {
	f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": 0o755})
	if _, err := config.ReadIndexGroups(f.base); err != nil {
		t.Errorf("turned on, with no account in the record: %v", err)
	}
	if st := f.ix.mirrorAll(context.Background(), func(string) {}); len(st) != 0 || f.ix.accessAnswer().Rereading != 0 {
		t.Errorf("to read again: %v, %+v", st, f.ix.accessAnswer())
	}
	f.setAccess(false, "")
	if st := f.ix.mirrorAll(context.Background(), func(string) {}); len(st) != 0 {
		t.Errorf("turned off: %v", st)
	}
}

// A name service that says "no such account" while it is away: the text goes,
// and comes back with the account, though no file changed.
func TestAnAccountTheSystemDoesNotKnowForAWhile(t *testing.T) {
	f, member, db := readByGroup(t)
	sync := func() { f.ix.Sweep(context.Background(), func(string) {}) }
	getent := filepath.Join(filepath.Dir(member), "getent")
	script, _ := os.ReadFile(getent)
	os.WriteFile(getent, []byte("#!/bin/sh\nexit 2\n"), 0o755)
	sync()
	if raw(t, db, "wombatfish") {
		t.Error("an account that is gone, and the text is there")
	}
	// The index built whole meanwhile leaves it out too.
	f.build()
	if sync(); raw(t, db, "wombatfish") {
		t.Error("built whole, and the text is there")
	}
	os.WriteFile(getent, script, 0o755)
	sync()
	if !raw(t, db, "wombatfish") || !strings.Contains(access(t, db), "user:54321:r--") {
		t.Errorf("known again, and the text is not back: %s", access(t, db))
	}
	st0, _ := os.Stat(db)
	sync()
	if st1, _ := os.Stat(db); inodeOf(db, st0) != inodeOf(db, st1) {
		t.Error("read again at every sync")
	}
}
