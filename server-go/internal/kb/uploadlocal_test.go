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

// startLocal starts a large file in the folder dir of ext-rw and sends its
// first part.
func (b *localBed) startLocal(dir string) string {
	b.t.Helper()
	id := b.started("", "library=ext-rw&dir="+dir, "big.bin", over200MB)
	if c, o := b.part("", id, 0, randomBytes(UploadPart)); c != 200 {
		b.t.Fatalf("part: %d %v", c, o)
	}
	if s := b.parts(dir); len(s) != 1 {
		b.t.Fatalf("staged: %v", s)
	}
	return id
}

// parts is the parts folders in the folder dir of ext-rw, through a link
// the library follows there.
func (b *localBed) parts(dir string) []string {
	got, _ := filepath.Glob(filepath.Join(b.folder, dir, partsPrefix+"*"))
	return got
}

// linked makes the folder data of ext-rw a link to a folder elsewhere, as
// a library on a cluster often has (data -> /scratch/data), and gives that
// folder.
func (b *localBed) linked() string {
	b.t.Helper()
	scratch := filepath.Join(b.t.TempDir(), "scratch", "data")
	os.MkdirAll(scratch, 0o755)
	if err := os.Symlink(scratch, filepath.Join(b.folder, "data")); err != nil {
		b.t.Fatal(err)
	}
	return scratch
}

// The Studio's stop takes away what an upload cut off left in a library
// of a folder on this computer, as it does in the main library, and so
// for one switched to Read only while the file was going up; the next
// start finds nothing to do. Before, the parts and the record stayed
// until another large file went into the same library.
func TestAStopTakesAwayAFolderLibrarysUpload(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		b := newLocalBed(t)
		b.startLocal("in")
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

// An upload into a folder of the library that is a link the library
// follows has its parts in the folder the link names; the stop removes
// them there.
func TestAStopTakesAwayAnUploadThroughALinkedFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a link needs a privilege on Windows")
	}
	b := newLocalBed(t)
	scratch := b.linked()
	b.startLocal("data")
	if got, _ := filepath.Glob(filepath.Join(scratch, partsPrefix+"*")); len(got) != 1 {
		t.Fatalf("the parts are not in the linked folder: %v", got)
	}
	b.m.stopUploads()
	if got, _ := filepath.Glob(filepath.Join(scratch, partsPrefix+"*")); len(got) > 0 {
		t.Errorf("the stop left %v", got)
	}
	if r := records(b.ix); len(r) > 0 {
		t.Errorf("the stop left the record %v", r)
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
	if len(parts) != 4 {
		t.Fatalf("dirs: %q", dirs)
	}
	root, ix, folder, in := parts[0], parts[1], parts[2], parts[3]
	b := &partsBed{t: t, root: root, ix: ix, mux: http.NewServeMux()}
	b.m = b.module()
	b.m.Routes(b.mux)
	JobOwner = func(r *http.Request) string { return r.Header.Get("X-Test-Person") }
	setLocalHooks(nil, &atomic.Bool{})
	l := &localBed{partsBed: b, folder: folder}
	id := l.startLocal(in)
	fmt.Println("started", id)
	time.Sleep(time.Minute)
}

// The Studio killed (SIGKILL) while a large file went up into a library of
// a folder on this computer: the next start removes the parts its record
// names, also where the library was switched to Read only since, and
// through a folder of the library that is a link it follows, where that
// link still names the same place. Where the library is gone or now
// another folder, nothing is removed and the record goes. Where the
// library's folder, a linked folder or the parts' folder now names another
// place, nothing is removed and the record stays for the next start.
func TestAKillLeavesAFolderLibrarysUploadToTheNextStart(t *testing.T) {
	for _, c := range []string{"read and write", "read only since", "through a linked folder", "a linked folder repointed",
		"a link in its place", "a link for the parts", "library removed", "another folder"} {
		t.Run(c, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(c, "link") {
				t.Skip("a link needs a privilege on Windows")
			}
			b := newLocalBed(t)
			in, at := "in", filepath.Join(b.folder, "in")
			if strings.Contains(c, "linked folder") {
				in, at = "data", b.linked()
			}
			b.killed(t, in)
			left, _ := filepath.Glob(filepath.Join(at, partsPrefix+"*"))
			if len(left) != 1 || len(records(b.ix)) != 1 {
				t.Fatalf("the kill left %v and %v", left, records(b.ix))
			}
			stays, record := false, false
			switch c {
			case "read only since":
				b.readOnly.Store(true)
			case "a linked folder repointed":
				// The link now names another folder: the parts where it
				// pointed stay, and so does the record.
				os.Remove(filepath.Join(b.folder, "data"))
				other := filepath.Join(t.TempDir(), "other")
				os.MkdirAll(filepath.Join(other, filepath.Base(left[0])), 0o755)
				os.Symlink(other, filepath.Join(b.folder, "data"))
				left = append(left, filepath.Join(other, filepath.Base(left[0])))
				stays, record = true, true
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
				left, _ = filepath.Glob(filepath.Join(moved, "in", partsPrefix+"*"))
				stays, record = true, true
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
				stays, record = true, true
			case "library removed":
				os.WriteFile(filepath.Join(b.ix, "libraries.json"), []byte("[]"), 0o644)
				stays = true
			case "another folder":
				writeLocalDefs(t, b.ix, t.TempDir())
				stays = true
			}
			b.module().clearUploads()
			b.after(t, left, stays, record)
		})
	}
}

// killed runs the test binary as a Studio that starts a large file in the
// folder in of ext-rw, sends a part, and is killed with SIGKILL.
func (b *localBed) killed(t *testing.T, in string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestUploadKilledChild$", "-test.v")
	cmd.Env = append(os.Environ(), killedChild+"="+b.root+"\n"+b.ix+"\n"+b.folder+"\n"+in)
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
	// SIGKILL on Linux and macOS; on Windows the process is ended.
	cmd.Process.Kill()
	cmd.Wait()
	if !started {
		t.Fatal("the child did not start the upload")
	}
}

// after fails where a start removed what stays or left what goes, and
// where the record is not as record says.
func (b *localBed) after(t *testing.T, left []string, stays, record bool) {
	t.Helper()
	for _, p := range left {
		_, err := os.Stat(p)
		if stays && err != nil {
			t.Errorf("removed %s", p)
		}
		if !stays && err == nil {
			t.Errorf("left %s", p)
		}
	}
	if r := records(b.ix); record != (len(r) > 0) {
		t.Errorf("the record: %v, want kept %v", r, record)
	}
	if !stays {
		if _, err := os.Stat(filepath.Join(b.folder, "kept.md")); err != nil {
			t.Errorf("the library's own file went: %v", err)
		}
	}
}

// A record as v1.237.11 and v1.237.12 write it for an upload into a folder
// library here (a space's, with no local mark) is cleared at one start, as
// a record with the mark is: before, it stayed until another large file
// went into the same library. One of a person's own space is left as it
// is, to be removed as them.
func TestARecordFromBeforeTheMarkIsClearedAtTheStart(t *testing.T) {
	b := newLocalBed(t)
	parts := filepath.Join(b.folder, "in", partsPrefix+"2928619417")
	os.MkdirAll(parts, 0o755)
	os.WriteFile(filepath.Join(parts, "data"), randomBytes(1000), 0o644)
	os.MkdirAll(filepath.Join(b.ix, "uploads"), 0o700)
	os.WriteFile(filepath.Join(b.ix, "uploads", "old.json"), fmt.Appendf(nil, `{"id":"old","owner":"","library":"ext-rw","space":true,"dir":%q}`, parts), 0o600)
	b.module().clearUploads()
	b.after(t, []string{parts}, false, false)

	stub := &spaceStub{files: map[string]string{}}
	oldR, oldS := LibraryResolver, SpaceFiles
	LibraryResolver, SpaceFiles = stub, stub
	defer func() { LibraryResolver, SpaceFiles = oldR, oldS }()
	os.WriteFile(filepath.Join(b.ix, "uploads", "hers.json"), []byte(`{"id":"hers","owner":"ada","library":"mine","space":true,"dir":"`+partsPrefix+`1"}`), 0o600)
	again := b.module()
	again.clearUploads()
	if r := records(b.ix); len(r) != 1 {
		t.Errorf("a space's record: %v", r)
	}
	if strings.Contains(strings.Join(stub.noted(), "|"), "drop") {
		t.Errorf("a space's upload was dropped at the start: %v", stub.noted())
	}
	if len(again.up.lefts["ada"]) != 1 {
		t.Errorf("a space's upload is not kept for her next one: %v", again.up.lefts)
	}
}
