package libraries

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

func noRoot(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("modes")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 000")
	}
}

// refusedOver checks that err is the refusal naming name, and that file
// holds held once it reads again.
func refusedOver(t *testing.T, err error, file, name, held string) {
	t.Helper()
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 409 || !strings.Contains(ae.Message, name) {
		t.Errorf("not refused: %v", err)
	}
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != held {
		t.Errorf("written over: %s", b)
	}
}

func asideIn(t *testing.T, ix, held string) {
	t.Helper()
	got, _ := filepath.Glob(filepath.Join(ix, "unread", "*"))
	if len(got) != 1 {
		t.Fatalf("set aside: %v", got)
	}
	if b, _ := os.ReadFile(got[0]); string(b) != held {
		t.Errorf("kept as %q", b)
	}
}

const heldLibs = `[{"id":"lab","label":"Lab","indexRoot":"/data/lab"}]`

// The libraries added in Settings, a person's libraries and bucket
// libraries, and the names given to libraries are never written over a
// file the Studio could not read; one that is not JSON is set aside, and
// the change is written.
func TestLibraryListsNotReadAreNotWrittenOver(t *testing.T) {
	noRoot(t)
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	os.MkdirAll(ix, 0o755)
	r := New(Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, Getenv: func(string) string { return "" }})
	file := filepath.Join(ix, "libraries.json")
	add := func() error {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.saveAddedLocked(append(append([]Def{}, r.loadAddedLocked()...), Def{ID: "new", IndexRoot: "/data/new"}))
	}
	os.WriteFile(file, []byte(heldLibs), 0)
	refusedOver(t, add(), file, "libraries.json", heldLibs)
	if err := add(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), `"lab"`) || !strings.Contains(string(b), `"new"`) {
		t.Errorf("after the save: %s", b)
	}
	// Readable again between the read and the save: the change was made
	// without what is in it, so it is refused, to be made again.
	os.Chmod(file, 0)
	r.mu.Lock()
	defs := r.loadAddedLocked()
	os.Chmod(file, 0o644)
	err := r.saveAddedLocked(append(append([]Def{}, defs...), Def{ID: "late", IndexRoot: "/data/late"}))
	r.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "reads again") {
		t.Errorf("made without the file: %v", err)
	}
	if b, _ := os.ReadFile(file); strings.Contains(string(b), "late") {
		t.Errorf("written: %s", b)
	}
	// Not JSON: a listing leaves it, for the person repairing it; a change
	// sets it aside right before it writes.
	os.WriteFile(file, []byte(`[{"id":`), 0o644)
	r.List("", Deployment)
	if b, _ := os.ReadFile(file); string(b) != `[{"id":` {
		t.Errorf("moved by a listing: %q", b)
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	asideIn(t, ix, `[{"id":`)

	u := &Users{IndexBase: ix}
	mine := u.fileFor("ann")
	os.MkdirAll(filepath.Dir(mine), 0o700)
	held := `[{"id":"home","label":"Home"}]`
	os.WriteFile(mine, []byte(held), 0)
	refusedOver(t, u.Modify("ann", func(d []UserDef) ([]UserDef, error) { return append(d, UserDef{ID: "x"}), nil }), mine, "libraries.json", held)
	os.Chmod(mine, 0)
	if u.Update("ann", "home", func(d *UserDef) { d.Label = "Changed" }) != nil {
		t.Error("an update over a file not read")
	}
	refusedOver(t, u.Modify("ann", func(d []UserDef) ([]UserDef, error) { return d, errors.New("x") }), mine, "", held)
	os.WriteFile(mine, []byte(`[{"id":`), 0o600)
	if len(u.Load("ann")) != 0 {
		t.Error("listed")
	}
	if b, _ := os.ReadFile(mine); string(b) != `[{"id":` {
		t.Errorf("moved by a listing: %q", b)
	}
	// Nothing to write: an update of a library the list does not name (what
	// a build's state is, with the list counted as none), and a change fn
	// refuses, leave it where it is.
	if u.Update("ann", "home", func(d *UserDef) { d.Label = "Changed" }) != nil {
		t.Error("an update of a library not listed")
	}
	if err := u.Modify("ann", func(d []UserDef) ([]UserDef, error) { return nil, errors.New("no such library") }); err == nil || err.Error() != "no such library" {
		t.Errorf("modify: %v", err)
	}
	if b, _ := os.ReadFile(mine); string(b) != `[{"id":` {
		t.Errorf("moved with nothing written: %q", b)
	}
	if got, _ := filepath.Glob(filepath.Join(ix, "unread", "users-*")); len(got) != 0 {
		t.Errorf("set aside with nothing written: %v", got)
	}
	if err := u.Modify("ann", func(d []UserDef) ([]UserDef, error) { return append(d, UserDef{ID: "x"}), nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.Glob(filepath.Join(ix, "unread", "users-*-libraries.json.*")); len(got) != 1 {
		t.Errorf("not set aside: %v", got)
	}

	hash := ownerHash("ann")
	buckets := r.ownedFile(hash)
	heldB := `[{"id":"pwb-0123456789abcdef","indexRoot":"/x","bucket":{"name":"b"}}]`
	os.WriteFile(buckets, []byte(heldB), 0)
	r.mu.Lock()
	err = r.saveOwnedLocked(hash, append(append([]Def{}, r.ownedLocked(hash).defs...), Def{ID: "pwb-fedcba9876543210", IndexRoot: "/y"}))
	r.mu.Unlock()
	refusedOver(t, err, buckets, "buckets.json", heldB)

	names := r.deploymentNamesFile()
	heldN := `{"lab":"The lab"}`
	os.WriteFile(names, []byte(heldN), 0)
	refusedOver(t, r.writeName(names, "other", "Other", false), names, "library-names.json", heldN)
	if err := r.writeName(names, "other", "Other", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(names); !strings.Contains(string(b), "The lab") {
		t.Errorf("after the save: %s", b)
	}
}

// Naming a library of one's own while one's list cannot be read is refused
// as the other changes are, naming the file, not answered "no library".
func TestNamingALibraryWhileTheListIsNotReadIsRefused(t *testing.T) {
	noRoot(t)
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	os.MkdirAll(ix, 0o755)
	r := New(Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, AuthEnabled: true, Getenv: func(string) string { return "" }})
	mine := r.o.Users.fileFor("ann")
	os.MkdirAll(filepath.Dir(mine), 0o700)
	held := `[{"id":"u-home","label":"Home"}]`
	os.WriteFile(mine, []byte(held), 0)
	ann := "ann"
	_, err := r.NameTargetOf(t.Context(), "u-home", "", &ann, false)
	refusedOver(t, err, mine, "libraries.json", held)
	// Readable, an id that is not there is still not there.
	if _, err := r.NameTargetOf(t.Context(), "u-other", "", &ann, false); err == nil || !strings.Contains(err.Error(), "no library named") {
		t.Errorf("an id not there: %v", err)
	}
}
