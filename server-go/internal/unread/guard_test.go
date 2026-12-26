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
