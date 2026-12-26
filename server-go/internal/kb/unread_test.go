package kb

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

func refusedKB(t *testing.T, err error, file, name, held string) {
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

// A library's labels and the label overlay are never written over a file
// the Studio could not read; one that is not JSON, or not the labels this
// Studio writes, is left where it is by a listing and set aside when a
// change is saved.
func TestLabelFilesNotReadAreNotWrittenOver(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	ix := t.TempDir()
	kbRoot := t.TempDir()
	os.WriteFile(filepath.Join(kbRoot, "a.txt"), []byte("a"), 0o644)
	roots := Roots{IndexBase: ix, KBRoot: kbRoot}

	l := &LibraryLabels{Roots: roots}
	lib := Library{ID: "lab", IndexRoot: "/data/lab"}
	file := l.LabelsFile("lab")
	os.MkdirAll(filepath.Dir(file), 0o755)
	held := `{"version":1,"indexRoot":"/data/lab","entries":{"x.txt":{"tags":["keep"],"at":"t"}}}`
	os.WriteFile(file, []byte(held), 0)
	_, err := l.Set(lib, "y.txt", []string{"new"})
	refusedKB(t, err, file, "labels.json", held)
	if _, err := l.Set(lib, "y.txt", []string{"new"}); err != nil {
		t.Fatal(err)
	}
	if m := l.Map("lab"); len(m["x.txt"]) != 1 || len(m["y.txt"]) != 1 {
		t.Errorf("after the save: %v", m)
	}
	os.WriteFile(file, []byte(`{"version":2,"entries":{}}`), 0o644)
	// A read that only lists leaves the file where it is.
	if m := l.Map("lab"); len(m) != 0 {
		t.Errorf("listed: %v", m)
	}
	if got, _ := filepath.Glob(filepath.Join(ix, "unread", "*")); len(got) != 0 {
		t.Errorf("set aside by a listing: %v", got)
	}
	if _, err := l.Set(lib, "z.txt", []string{"n"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.Glob(filepath.Join(ix, "unread", "libraries-lab-labels.json.*")); len(got) != 1 {
		t.Errorf("not set aside: %v", got)
	}

	o := &Overlay{Roots: roots}
	of := o.file()
	heldO := `{"version":2,"entries":{"1.2":{"tags":["keep"],"path":"x","dir":false,"btime":"0","at":"t"}}}`
	os.WriteFile(of, []byte(heldO), 0)
	refusedKB(t, o.Set("a.txt", []string{"new"}), of, "tags-overlay.json", heldO)
	if err := o.Set("a.txt", []string{"new"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(of); !strings.Contains(string(b), "keep") || !strings.Contains(string(b), "new") {
		t.Errorf("after the save: %s", b)
	}
	os.WriteFile(of, []byte("not json"), 0o644)
	o.Get("a.txt")
	if got, _ := filepath.Glob(filepath.Join(ix, "unread", "tags-overlay.json.*")); len(got) != 0 {
		t.Errorf("set aside by a listing: %v", got)
	}
	if err := o.Set("a.txt", []string{"newer"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.Glob(filepath.Join(ix, "unread", "tags-overlay.json.*")); len(got) != 1 {
		t.Errorf("not set aside: %v", got)
	}
}
