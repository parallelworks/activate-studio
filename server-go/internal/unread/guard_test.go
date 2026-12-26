package unread

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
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

// A file that cannot be read refuses the write with a sentence naming it,
// and is read again at the next try.
func TestAFileNotReadRefusesTheWrite(t *testing.T) {
	noRoot(t)
	ix := t.TempDir()
	file := filepath.Join(ix, "settings.json")
	os.WriteFile(file, []byte(`{"a":1}`), 0)
	var said []string
	g := &Guard{IndexBase: ix, File: file, Log: func(m string) { said = append(said, m) }}
	if _, err := g.Read(); err == nil {
		t.Fatal("read a file of mode 000")
	}
	var ae *apierr.Error
	if err := g.Bad(); !errors.As(err, &ae) || ae.Status != 409 || !strings.Contains(ae.Message, "settings.json") || strings.Contains(ae.Message, ix) {
		t.Errorf("the refusal: %v", err)
	}
	if len(said) != 1 || !strings.Contains(said[0], file) {
		t.Errorf("the log: %q", said)
	}
	g.Read()
	if len(said) != 1 {
		t.Errorf("said again: %q", said)
	}
	os.Chmod(file, 0o600)
	b, err := g.Read()
	if err == nil {
		g.Good()
	}
	if err != nil || string(b) != `{"a":1}` || g.Bad() != nil {
		t.Errorf("once its mode is put right: %q %v %v", b, err, g.Bad())
	}
}

// Not JSON: moved into the folder of files set aside, the Studio account's
// alone, named for where it was, never over an earlier one; with Refuse it
// stays and the write is refused.
func TestAFileNotJSONIsSetAside(t *testing.T) {
	ix := t.TempDir()
	file := filepath.Join(ix, "users", "u1", "libraries.json")
	os.MkdirAll(filepath.Dir(file), 0o755)
	for i, body := range []string{"one", "two"} {
		os.WriteFile(file, []byte(body), 0o644)
		g := &Guard{IndexBase: ix, File: file}
		if err := g.NotJSON(errors.New("bad")); err != nil || g.Bad() != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	got, _ := filepath.Glob(filepath.Join(ix, Dir, "users-u1-libraries.json.*"))
	if len(got) != 2 {
		t.Fatalf("set aside: %v", got)
	}
	for _, f := range got {
		st, _ := os.Stat(f)
		if st.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is open to others: %v", f, st.Mode())
		}
	}
	if st, _ := os.Stat(filepath.Join(ix, Dir)); st.Mode().Perm() != 0o700 {
		t.Errorf("the folder: %v", st.Mode())
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
	for _, f := range (state.Dir{Base: ix}).Files() {
		if strings.HasPrefix(f, Dir) {
			t.Errorf("a snapshot would take %s", f)
		}
	}

	os.WriteFile(file, []byte("three"), 0o644)
	g := &Guard{IndexBase: ix, File: file, Refuse: true}
	if err := g.NotJSON(errors.New("bad")); err == nil || g.Bad() == nil {
		t.Error("Refuse let it go")
	}
	if b, _ := os.ReadFile(file); string(b) != "three" {
		t.Errorf("moved with Refuse: %q", b)
	}
}

// Read, for a store that reads its file afresh at each use: none where
// there is none; the refusal, said once, for a file that cannot be read,
// and its content once it can; a file not of its kind set aside, or kept
// and refused where the store refuses; an empty one none, or refused.
func TestRead(t *testing.T) {
	ix := t.TempDir()
	file := filepath.Join(ix, "users", "abc", "libraries.json")
	os.MkdirAll(filepath.Dir(file), 0o700)
	var said []string
	Log = func(m string) { said = append(said, m) }
	defer func() { Log = nil }()
	if b, err := Read(ix, file, false, Array); b != nil || err != nil {
		t.Errorf("none: %q %v", b, err)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		os.WriteFile(file, []byte(`[1]`), 0)
		for range 2 {
			_, err := Read(ix, file, false, Array)
			if ae, ok := err.(*apierr.Error); !ok || ae.Status != 409 || !strings.Contains(ae.Message, "users/abc/libraries.json in the Studio's data folder") {
				t.Errorf("not refused: %v", err)
			}
		}
		if len(said) != 1 {
			t.Errorf("said %v", said)
		}
		os.Chmod(file, 0o600)
		if b, err := Read(ix, file, false, Array); string(b) != "[1]" || err != nil {
			t.Errorf("read again: %q %v", b, err)
		}
		if len(said) != 2 || !strings.Contains(said[1], "reads again") {
			t.Errorf("said %v", said)
		}
	}
	os.WriteFile(file, []byte(`{"a":1}`), 0o644)
	if _, err := Read(ix, file, true, Array); err == nil {
		t.Error("refused store: not refused")
	}
	// A read that lists leaves it, for the person repairing it.
	var nk *NotKind
	if b, err := Read(ix, file, false, Array); b != nil || !errors.As(err, &nk) {
		t.Errorf("listed: %q %v", b, err)
	}
	if b, _ := os.ReadFile(file); string(b) != `{"a":1}` {
		t.Error("moved by a read")
	}
	// A change sets it aside, right before it writes.
	if b, err := ForChange(ix, file, Array); b != nil || err != nil {
		t.Errorf("set aside: %q %v", b, err)
	}
	got, _ := filepath.Glob(filepath.Join(ix, Dir, "users-abc-libraries.json.*"))
	if len(got) != 1 {
		t.Fatalf("set aside as %v", got)
	}
	if st, _ := os.Stat(got[0]); runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		t.Errorf("open to others: %v", st.Mode())
	}
	os.WriteFile(file, nil, 0o600)
	if b, err := Read(ix, file, false, Array); b != nil || err != nil {
		t.Errorf("empty: %q %v", b, err)
	}
	if _, err := Read(ix, file, true, Array); err == nil {
		t.Error("empty, refused store: not refused")
	}
	if !strings.Contains(Refusal("/etc/studio.env", "x"), "Nothing was saved: /etc/studio.env could not be read") {
		t.Error(Refusal("/etc/studio.env", "x"))
	}
}

// MakeWay, right before a write that a read with fault went before: the
// file is looked at again. Gone or empty, the write goes on; not of its
// kind, it is set aside and the write goes on; readable now, or still not,
// the refusal, since the change was made without it.
func TestMakeWay(t *testing.T) {
	ix := t.TempDir()
	file := filepath.Join(ix, "libraries.json")
	_, fault := Read(ix, file, false, Array)
	if fault != nil || MakeWay(ix, file, Array, nil) != nil {
		t.Fatal("no fault")
	}
	os.WriteFile(file, []byte(`[`), 0o644)
	_, fault = Read(ix, file, false, Array)
	os.WriteFile(file, []byte(`[1]`), 0o644)
	err := MakeWay(ix, file, Array, fault)
	if ae, ok := err.(*apierr.Error); !ok || ae.Status != 409 || !strings.Contains(ae.Message, "reads again") {
		t.Errorf("readable now: %v", err)
	}
	os.WriteFile(file, []byte(`[`), 0o644)
	if err := MakeWay(ix, file, Array, fault); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("not set aside")
	}
	if MakeWay(ix, file, Array, fault) != nil {
		t.Error("gone: refused")
	}
}
