package state

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// unreadableDir is a state in base with its snapshots in data, and what it
// logs.
func unreadableDir(t *testing.T) (Dir, *[]string) {
	t.Helper()
	root := t.TempDir()
	base, data := filepath.Join(root, "ix"), filepath.Join(root, "data")
	var logged []string
	clock := time.Now()
	d := Dir{Base: base, Getenv: func(k string) string {
		if k == "STUDIO_DATA_DIR" {
			return data
		}
		return ""
	}, Now: func() time.Time { clock = clock.Add(5 * time.Millisecond); return clock }, Log: func(m string) { logged = append(logged, m) }}
	return d, &logged
}

func put(t *testing.T, d Dir, rel, body string) {
	t.Helper()
	p := filepath.Join(d.Base, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func body(t *testing.T, d Dir, rel string) string {
	t.Helper()
	os.Chmod(filepath.Join(d.Base, rel), 0o644)
	b, err := os.ReadFile(filepath.Join(d.Base, rel))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func noRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
}

// snapshotsLeft is what is in the snapshots' folder, by name.
func snapshotsLeft(t *testing.T, d Dir) []string {
	t.Helper()
	es, _ := os.ReadDir(d.SnapshotsDir())
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// failingCreate has every copy whose target ends in suffix fail as a full
// disk does, after a part of it is written.
func failingCreate(t *testing.T, suffix string) {
	t.Helper()
	was := createFile
	createFile = func(name string, perm os.FileMode) (io.WriteCloser, error) {
		f, err := was(name, perm)
		if err != nil || !strings.HasSuffix(name, suffix) {
			return f, err
		}
		return fullFile{f}, nil
	}
	t.Cleanup(func() { createFile = was })
}

type fullFile struct{ io.WriteCloser }

func (f fullFile) Write(p []byte) (int, error) {
	f.WriteCloser.Write(p[:len(p)/2])
	return len(p) / 2, &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}
}

// A snapshot that cannot be written whole fails, says why, and leaves
// nothing of itself: an update then changes nothing.
func TestASnapshotThatCannotBeWrittenFailsAndLeavesNothing(t *testing.T) {
	d, _ := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	put(t, d, "conversations.json", strings.Repeat("x", 1<<20))
	put(t, d, "users/u1/data.json", `{}`)
	failingCreate(t, filepath.Join("files", "conversations.json"))
	_, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	if err == nil || !strings.Contains(err.Error(), "conversations.json could not be copied into a snapshot") || !strings.Contains(err.Error(), "no space left on device") {
		t.Fatalf("the snapshot did not fail as a full disk: %v", err)
	}
	if left := snapshotsLeft(t, d); len(left) != 0 {
		t.Fatalf("left in the snapshots' folder: %v", left)
	}
	if len(d.ListSnapshots()) != 0 {
		t.Fatal("a snapshot is listed")
	}
}

// The same, on a disk that is full: a small tmpfs mounted over the
// snapshots' folder, in a namespace of the test's own.
func TestASnapshotOnAFullDiskFailsAndLeavesNothing(t *testing.T) {
	if dir := os.Getenv("STATE_FULL_DISK_SNAPSHOTS"); dir != "" {
		base := os.Getenv("STATE_FULL_DISK_BASE")
		d := Dir{Base: base, Getenv: func(k string) string {
			if k == "STUDIO_DATA_DIR" {
				return filepath.Dir(filepath.Dir(dir))
			}
			return ""
		}}
		_, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
		es, _ := os.ReadDir(dir)
		if err == nil || !strings.Contains(err.Error(), "no space left on device") || len(es) != 0 {
			t.Fatalf("on a full disk: %v, left %d", err, len(es))
		}
		return
	}
	if _, err := exec.LookPath("unshare"); err != nil {
		t.Skip("needs unshare")
	}
	d, _ := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	put(t, d, "conversations.json", strings.Repeat("x", 256<<10))
	snaps := d.SnapshotsDir()
	if err := os.MkdirAll(snaps, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("unshare", "-r", "-m", "true").CombinedOutput(); err != nil {
		t.Skipf("no namespace of its own here: %v %s", err, out)
	}
	cmd := exec.Command("unshare", "-r", "-m", "sh", "-c", `mount -t tmpfs -o size=64k tmpfs "$1" && exec "$2" -test.run '^TestASnapshotOnAFullDiskFailsAndLeavesNothing$' -test.count=1`, "_", snaps, os.Args[0])
	cmd.Env = append(os.Environ(), "STATE_FULL_DISK_SNAPSHOTS="+snaps, "STATE_FULL_DISK_BASE="+d.Base)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	} else if !strings.Contains(string(out), "PASS") {
		t.Fatalf("the test on the full disk did not run:\n%s", out)
	}
}

// A snapshots' folder that cannot be written fails the snapshot too.
func TestASnapshotInAFolderThatCannotBeWrittenFails(t *testing.T) {
	noRoot(t)
	d, _ := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	if err := os.MkdirAll(d.SnapshotsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chmod(d.SnapshotsDir(), 0o500)
	t.Cleanup(func() { os.Chmod(d.SnapshotsDir(), 0o700) })
	_, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("%v", err)
	}
	if left := snapshotsLeft(t, d); len(left) != 0 {
		t.Fatalf("left: %v", left)
	}
}

// A file or folder of the state that cannot be read does not stop the
// snapshot: it is listed as not copied, and the log says so.
func TestWhatCannotBeReadIsListedAsNotCopied(t *testing.T) {
	noRoot(t)
	d, logged := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	put(t, d, "conversations.json", `[{"id":"c1"}]`)
	put(t, d, "users/u1/data.json", `{}`)
	put(t, d, "users/u2/data.json", `{}`)
	os.Chmod(filepath.Join(d.Base, "conversations.json"), 0)
	os.Chmod(filepath.Join(d.Base, "users", "u2"), 0)
	t.Cleanup(func() { os.Chmod(filepath.Join(d.Base, "users", "u2"), 0o755) })
	s, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(s.Files, ",") != "settings.json,users/u1/data.json" || strings.Join(s.NotCopied, ",") != "conversations.json,users/u2/" {
		t.Fatalf("files %v, not copied %v", s.Files, s.NotCopied)
	}
	var onDisk map[string]any
	b, _ := os.ReadFile(filepath.Join(d.SnapshotsDir(), s.ID, "snapshot.json"))
	json.Unmarshal(b, &onDisk)
	if nc, _ := onDisk["notCopied"].([]any); len(nc) != 2 {
		t.Fatalf("snapshot.json: %s", b)
	}
	if len(*logged) != 1 || !strings.Contains((*logged)[0], "conversations.json (permission denied)") || !strings.Contains((*logged)[0], "users/u2/ (it could not be listed)") {
		t.Fatalf("log: %q", *logged)
	}
	// One that can read everything lists none, and says so.
	os.Chmod(filepath.Join(d.Base, "conversations.json"), 0o644)
	os.Chmod(filepath.Join(d.Base, "users", "u2"), 0o755)
	s, _ = d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	b, _ = os.ReadFile(filepath.Join(d.SnapshotsDir(), s.ID, "snapshot.json"))
	if !strings.Contains(string(b), `"notCopied": []`) {
		t.Fatalf("snapshot.json: %s", b)
	}
}

// Putting a snapshot back never removes or replaces what the snapshot it
// takes first could not hold: chats that cannot be read now stay.
func TestARestoreLeavesWhatTheSnapshotBeforeItCouldNotHold(t *testing.T) {
	noRoot(t)
	d, logged := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	put(t, d, "users/u1/data.json", `{"old":true}`)
	old, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	if err != nil {
		t.Fatal(err)
	}
	// Since then: chats, and a person's data changed; both unreadable now.
	put(t, d, "conversations.json", `[{"id":"c1"}]`)
	put(t, d, "users/u1/data.json", `{"new":true}`)
	put(t, d, "settings.json", `{"a":2}`)
	os.Chmod(filepath.Join(d.Base, "conversations.json"), 0)
	os.Chmod(filepath.Join(d.Base, "users", "u1", "data.json"), 0)
	if _, err := d.RestoreSnapshot(old.ID, "v2"); err != nil {
		t.Fatal(err)
	}
	if got := body(t, d, "conversations.json"); got != `[{"id":"c1"}]` {
		t.Fatalf("the chats: %s", got)
	}
	if got := body(t, d, "users/u1/data.json"); got != `{"new":true}` {
		t.Fatalf("the person's data was replaced: %s", got)
	}
	if got := body(t, d, "settings.json"); got != `{"a":1}` {
		t.Fatalf("what could be read was not put back: %s", got)
	}
	if !strings.Contains(strings.Join(*logged, "\n"), "left as they are") {
		t.Fatalf("log: %q", *logged)
	}
}

// Nor does it remove what the snapshot itself lists as not copied: it was
// there when the snapshot was taken.
func TestARestoreKeepsWhatTheSnapshotListsAsNotCopied(t *testing.T) {
	noRoot(t)
	d, _ := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	put(t, d, "conversations.json", `[{"id":"c1"}]`)
	os.Chmod(filepath.Join(d.Base, "conversations.json"), 0)
	s, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	if err != nil || len(s.NotCopied) != 1 {
		t.Fatalf("%v %v", err, s.NotCopied)
	}
	os.Chmod(filepath.Join(d.Base, "conversations.json"), 0o644)
	put(t, d, "conversations.json", `[{"id":"c1"},{"id":"c2"}]`)
	if _, err := d.RestoreSnapshot(s.ID, "v2"); err != nil {
		t.Fatal(err)
	}
	if got := body(t, d, "conversations.json"); got != `[{"id":"c1"},{"id":"c2"}]` {
		t.Fatalf("the chats: %s", got)
	}
}

// A restore whose copy fails half way leaves the state as it was: every
// file is copied beside its place before any is renamed in or removed.
func TestARestoreThatFailsHalfWayChangesNothing(t *testing.T) {
	d, _ := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	put(t, d, "tasks/t1/task.json", `{"old":true}`)
	put(t, d, "users/u1/data.json", `{"old":true}`)
	old, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	if err != nil {
		t.Fatal(err)
	}
	put(t, d, "settings.json", `{"a":2}`)
	put(t, d, "conversations.json", `[{"id":"c1"}]`)
	os.RemoveAll(filepath.Join(d.Base, "users"))
	was := createFile
	t.Cleanup(func() { createFile = was })
	n := 0
	createFile = func(name string, perm os.FileMode) (io.WriteCloser, error) {
		// The first two copies back go through; the third, the person's
		// data in a folder not there now, fails.
		if strings.HasSuffix(name, ".restore") {
			if n++; n < 3 {
				return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
			}
		}
		f, err := was(name, perm)
		if err != nil || !strings.HasSuffix(name, ".restore") {
			return f, err
		}
		return fullFile{f}, nil
	}
	_, err = d.RestoreSnapshot(old.ID, "v2")
	if err == nil || !strings.Contains(err.Error(), "users/u1/data.json could not be copied back from the snapshot, so nothing was changed") {
		t.Fatalf("%v", err)
	}
	if body(t, d, "settings.json") != `{"a":2}` || body(t, d, "conversations.json") != `[{"id":"c1"}]` || body(t, d, "tasks/t1/task.json") != `{"old":true}` {
		t.Fatal("the state changed")
	}
	if _, err := os.Stat(filepath.Join(d.Base, "users")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a folder made for the restore is left: %v", err)
	}
	filepath.Walk(d.Base, func(p string, _ os.FileInfo, _ error) error {
		if strings.HasSuffix(p, ".restore") {
			t.Errorf("left: %s", p)
		}
		return nil
	})
}

// A snapshot from an earlier version has no notCopied: a file there now
// that it does not hold is removed, as one made since; the snapshot taken
// first holds it, is kept out of pruning, and the log names it. Putting
// that one back brings the file back. A snapshot this version took, which
// always says what it could not copy, removes a newer file the same way
// but keeps nothing out of pruning.
func TestARestoreOfAnEarlierSnapshotKeepsTheOneBeforeIt(t *testing.T) {
	for _, earlier := range []bool{true, false} {
		d, logged := unreadableDir(t)
		put(t, d, "settings.json", `{"a":1}`)
		old, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(d.SnapshotsDir(), old.ID, "snapshot.json")
		b, _ := os.ReadFile(file)
		if !strings.Contains(string(b), `"notCopied": []`) {
			t.Fatalf("this version writes notCopied, empty too: %s", b)
		}
		if earlier {
			var m map[string]any
			json.Unmarshal(b, &m)
			delete(m, "notCopied")
			b, _ = json.Marshal(m)
			os.WriteFile(file, b, 0o600)
		}
		put(t, d, "conversations.json", `[{"id":"c1"}]`)
		if _, err := d.RestoreSnapshot(old.ID, "v2"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(d.Base, "conversations.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("not removed")
		}
		var safety *Snapshot
		for _, s := range d.ListSnapshots() {
			if strings.HasPrefix(s.Reason, "replaced by") {
				s := s
				safety = &s
			}
		}
		if safety == nil {
			t.Fatal("no snapshot taken first")
		}
		said := strings.Contains(strings.Join(*logged, "\n"), "taken by an earlier version") && strings.Contains(strings.Join(*logged, "\n"), safety.ID)
		if earlier != (safety.Kept != "") || earlier != said {
			t.Fatalf("earlier %v: kept %q, log %q", earlier, safety.Kept, *logged)
		}
		for i := 0; i < 5; i++ {
			d.TakeSnapshot(SnapshotOpts{From: "v2", Reason: "before an update"})
		}
		there := false
		for _, s := range d.ListSnapshots() {
			there = there || s.ID == safety.ID
		}
		if there != earlier {
			t.Fatalf("earlier %v: after five more snapshots the one taken first is there: %v", earlier, there)
		}
		if !earlier {
			continue
		}
		if _, err := d.RestoreSnapshot(safety.ID, "v1"); err != nil {
			t.Fatal(err)
		}
		if got := body(t, d, "conversations.json"); got != `[{"id":"c1"}]` {
			t.Fatalf("not brought back: %s", got)
		}
	}
}

// A file whose reading fails half way leaves no part of itself in the
// snapshot: it is listed as not copied, and its files folder holds nothing
// of it.
func TestAReadThatFailsHalfWayLeavesNoPart(t *testing.T) {
	d, _ := unreadableDir(t)
	put(t, d, "settings.json", `{"a":1}`)
	put(t, d, "conversations.json", strings.Repeat("x", 200<<10))
	was := openSource
	openSource = func(name string) (interface {
		io.ReadCloser
		Stat() (fs.FileInfo, error)
	}, error) {
		f, err := was(name)
		if err != nil || !strings.HasSuffix(name, "conversations.json") {
			return f, err
		}
		return &halfRead{f, 0}, nil
	}
	t.Cleanup(func() { openSource = was })
	s, err := d.TakeSnapshot(SnapshotOpts{From: "v1", Reason: "before an update"})
	if err != nil || strings.Join(s.NotCopied, ",") != "conversations.json" {
		t.Fatalf("%v %v", err, s.NotCopied)
	}
	if _, err := os.Lstat(filepath.Join(d.SnapshotsDir(), s.ID, "files", "conversations.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a part is left: %v", err)
	}
}

type halfRead struct {
	f interface {
		io.ReadCloser
		Stat() (fs.FileInfo, error)
	}
	n int
}

func (h *halfRead) Read(p []byte) (int, error) {
	if h.n > 0 {
		return 0, &os.PathError{Op: "read", Path: "x", Err: syscall.EIO}
	}
	h.n++
	return h.f.Read(p)
}
func (h *halfRead) Close() error               { return h.f.Close() }
func (h *halfRead) Stat() (fs.FileInfo, error) { return h.f.Stat() }
