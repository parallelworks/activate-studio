package kb

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// localBed is a partsBed with a library of a folder on this computer,
// ext-rw, that the Studio writes as its own account (Read and write) until
// readOnly says otherwise.
type localBed struct {
	*partsBed
	folder   string
	readOnly *atomic.Bool
}

func newLocalBed(t *testing.T) *localBed {
	t.Helper()
	b := newPartsBed(t)
	folder := filepath.Join(t.TempDir(), "ext-rw")
	os.MkdirAll(filepath.Join(folder, "in"), 0o755)
	os.WriteFile(filepath.Join(folder, "kept.md"), []byte("# Kept\n"), 0o644)
	writeLocalDefs(t, b.ix, folder)
	l := &localBed{partsBed: b, folder: folder, readOnly: &atomic.Bool{}}
	setLocalHooks(t, l.readOnly)
	return l
}

func writeLocalDefs(t *testing.T, ix, folder string) {
	t.Helper()
	os.MkdirAll(filepath.Join(ix, "rw-index"), 0o755)
	defs, _ := json.Marshal([]map[string]any{{"id": "ext-rw", "label": "ext-rw", "indexRoot": filepath.Join(ix, "rw-index"), "sourceRoot": folder, "build": map[string]any{}}})
	if err := os.WriteFile(filepath.Join(ix, "libraries.json"), defs, 0o644); err != nil {
		t.Fatal(err)
	}
}

func setLocalHooks(t *testing.T, readOnly *atomic.Bool) {
	prev := localHooks.Load()
	SetLocalHooks(&LocalHooks{Allowed: func() bool { return true }, Writable: func(id string) bool { return id == "ext-rw" && !readOnly.Load() }})
	if t != nil {
		t.Cleanup(func() { localHooks.Store(prev) })
	}
}

// stagedIn is every name starting with a dot under folder.
func stagedIn(folder string) []string {
	var out []string
	filepath.WalkDir(folder, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), ".") && p != folder {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func records(ix string) []string {
	e, _ := os.ReadDir(filepath.Join(ix, "uploads"))
	var out []string
	for _, x := range e {
		out = append(out, x.Name())
	}
	return out
}

// startLocal starts a large file in ext-rw and sends its first part.
func (b *localBed) startLocal() string {
	b.t.Helper()
	id := b.started("", "library=ext-rw&dir=in", "big.bin", over200MB)
	if c, o := b.part("", id, 0, randomBytes(UploadPart)); c != 200 {
		b.t.Fatalf("part: %d %v", c, o)
	}
	if s := stagedIn(b.folder); len(s) != 1 || !strings.HasPrefix(filepath.Base(s[0]), partsPrefix) || filepath.Dir(s[0]) != filepath.Join(b.folder, "in") {
		b.t.Fatalf("staged: %v", s)
	}
	return id
}

// The Studio's stop takes away what an upload cut off left in a library
// of a folder on this computer, as it does in the main library, and so
// for one switched to Read only while the file was going up; the next
// start finds nothing to do. Before, the parts and the record stayed
// until another large file went into the same library.
func TestAStopTakesAwayAFolderLibrarysUpload(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		b := newLocalBed(t)
		b.startLocal()
		b.readOnly.Store(readOnly)
		b.m.stopUploads()
		if s := stagedIn(b.folder); len(s) > 0 {
			t.Errorf("read only %v: the stop left %v", readOnly, s)
		}
		if r := records(b.ix); len(r) > 0 {
			t.Errorf("read only %v: the stop left the record %v", readOnly, r)
		}
		b.module().clearUploads()
		if _, err := os.Stat(filepath.Join(b.folder, "kept.md")); err != nil {
			t.Errorf("read only %v: the library's own file went: %v", readOnly, err)
		}
	}
}

// A person's own space is left as it was at a stop: on record, its parts
// to be removed as them when they next add a large file.
func TestAStopLeavesAPersonsSpaceUploadOnRecord(t *testing.T) {
	b := newPartsBed(t)
	stub := &spaceStub{files: map[string]string{}}
	oldR, oldS := LibraryResolver, SpaceFiles
	LibraryResolver, SpaceFiles = stub, stub
	defer func() { LibraryResolver, SpaceFiles = oldR, oldS }()
	b.started("ada", "library=mine&dir=", "c.bin", over200MB)
	b.m.stopUploads()
	if strings.Contains(strings.Join(stub.noted(), "|"), "drop") {
		t.Errorf("the stop dropped a space's upload: %v", stub.noted())
	}
	if r := records(b.ix); len(r) != 1 {
		t.Errorf("records: %v", r)
	}
}

// killedChild is the env that makes the test binary the Studio that is
// killed: it starts a large file in ext-rw, sends a part, says so and
// waits to be killed.
const killedChild = "KB_TEST_UPLOAD_KILLED"

func TestUploadKilledChild(t *testing.T) {
	dirs := os.Getenv(killedChild)
	if dirs == "" {
		t.Skip("run by TestAKillLeavesAFolderLibrarysUploadToTheNextStart")
	}
	parts := strings.Split(dirs, "\n")
	if len(parts) != 3 {
		t.Fatalf("dirs: %q", dirs)
	}
	root, ix, folder := parts[0], parts[1], parts[2]
	b := &partsBed{t: t, root: root, ix: ix, mux: http.NewServeMux()}
	b.m = b.module()
	b.m.Routes(b.mux)
	JobOwner = func(r *http.Request) string { return r.Header.Get("X-Test-Person") }
	setLocalHooks(nil, &atomic.Bool{})
	l := &localBed{partsBed: b, folder: folder}
	id := l.startLocal()
	fmt.Println("started", id)
	time.Sleep(time.Minute)
}

// The Studio killed (SIGKILL) while a large file went up into a library of
// a folder on this computer: the next start removes the parts its record
// names, also where the library was switched to Read only since. It
// removes nothing where the folder was replaced by a link, or the library
// is gone or now another folder, and drops that record.
func TestAKillLeavesAFolderLibrarysUploadToTheNextStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGKILL")
	}
	for _, c := range []string{"read and write", "read only since", "a link in its place", "a link for the parts", "library removed", "another folder"} {
		t.Run(c, func(t *testing.T) {
			b := newLocalBed(t)
			cmd := exec.Command(os.Args[0], "-test.run", "^TestUploadKilledChild$", "-test.v")
			cmd.Env = append(os.Environ(), killedChild+"="+b.root+"\n"+b.ix+"\n"+b.folder)
			out, _ := cmd.StdoutPipe()
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			sc := bufio.NewScanner(out)
			started := false
			for sc.Scan() {
				if strings.HasPrefix(sc.Text(), "started ") {
					started = true
					break
				}
			}
			syscall.Kill(cmd.Process.Pid, syscall.SIGKILL)
			cmd.Wait()
			if !started {
				t.Fatal("the child did not start the upload")
			}
			left := stagedIn(b.folder)
			if len(left) != 1 || len(records(b.ix)) != 1 {
				t.Fatalf("the kill left %v and %v", left, records(b.ix))
			}
			stays := false
			switch c {
			case "read only since":
				b.readOnly.Store(true)
			case "a link in its place":
				// The library's folder moved away and a link to it put at
				// its path: nothing is reached through it.
				moved := b.folder + "-moved"
				if err := os.Rename(b.folder, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(moved, b.folder); err != nil {
					t.Fatal(err)
				}
				left = stagedIn(moved)
				stays = true
			case "a link for the parts":
				// The parts folder replaced by a link to a folder outside:
				// neither the link's target nor what it holds is removed.
				outside := filepath.Join(t.TempDir(), "outside")
				os.MkdirAll(outside, 0o755)
				os.WriteFile(filepath.Join(outside, "data"), []byte("not the Studio's"), 0o644)
				os.RemoveAll(left[0])
				if err := os.Symlink(outside, left[0]); err != nil {
					t.Fatal(err)
				}
				left = []string{filepath.Join(outside, "data")}
				stays = true
			case "library removed":
				os.WriteFile(filepath.Join(b.ix, "libraries.json"), []byte("[]"), 0o644)
				stays = true
			case "another folder":
				writeLocalDefs(t, b.ix, t.TempDir())
				stays = true
			}
			b.module().clearUploads()
			for _, p := range left {
				_, err := os.Stat(p)
				if stays && err != nil {
					t.Errorf("removed %s", p)
				}
				if !stays && err == nil {
					t.Errorf("left %s", p)
				}
			}
			if r := records(b.ix); len(r) > 0 {
				t.Errorf("the record stayed: %v", r)
			}
			if !stays {
				if _, err := os.Stat(filepath.Join(b.folder, "kept.md")); err != nil {
					t.Errorf("the library's own file went: %v", err)
				}
			}
		})
	}
}
