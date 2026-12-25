package posixaccess

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The loader a GUFI program names is run as the Studio's account to list
// what it loads, so neither the program nor the loader may be one another
// account could change: written by everyone, or in a folder everyone may
// write in. The same program closed to others' writing is read as before.
func TestAGufiProgramAnotherAccountCouldChangeIsNotRun(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may change everything")
	}
	src, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no program to copy")
	}
	if libs, err := Loads(src); err != nil || len(libs) == 0 {
		t.Skipf("%s is not a program that loads libraries here: %v", src, err)
	}
	dir := filepath.Join(t.TempDir(), "bin")
	os.Mkdir(dir, 0o755)
	p := filepath.Join(dir, "gufi_query")
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(p, 0o755)
	if _, err := Loads(p); err != nil {
		t.Fatalf("a program closed to others' writing: %v", err)
	}

	os.Chmod(dir, 0o777)
	_, err = Loads(p)
	os.Chmod(dir, 0o755)
	if err == nil || !strings.Contains(err.Error(), "other accounts can change "+dir) {
		t.Errorf("a program in a folder everyone may write in was run: %v", err)
	}

	os.Chmod(p, 0o757)
	_, err = Loads(p)
	os.Chmod(p, 0o755)
	if err == nil || !strings.Contains(err.Error(), "other accounts can change "+p) {
		t.Errorf("a program everyone may write was run: %v", err)
	}

	// A link to it from a folder everyone may write in: the link could be
	// put elsewhere.
	open := filepath.Join(t.TempDir(), "open")
	os.Mkdir(open, 0o755)
	link := filepath.Join(open, "gufi_query")
	os.Symlink(p, link)
	os.Chmod(open, 0o777)
	_, err = Loads(link)
	os.Chmod(open, 0o755)
	if err == nil || !strings.Contains(err.Error(), "other accounts can change "+open) {
		t.Errorf("a program reached by a link in a folder everyone may write in was run: %v", err)
	}
}

// An access list with an entry of a kind the Studio does not know is not
// read: who it lets in is not known, so what it is on stays closed, as for
// any list that cannot be read.
func TestAnAccessListWithAnEntryOfAKindNotKnownIsNotRead(t *testing.T) {
	known := []entry{{tagUserObj, 7, noID}, {tagGroupObj, 5, noID}, {tagOther, 5, noID}}
	if _, err := decode(encode(append([]entry(nil), known...))); err != nil {
		t.Fatalf("a list of known entries: %v", err)
	}
	odd := append(append([]entry(nil), known...), entry{0x40, 7, 1234})
	if es, err := decode(encode(odd)); err == nil {
		t.Errorf("a list with an entry of a kind not known was read: %v", es)
	}
	f := filepath.Join(t.TempDir(), "f")
	os.WriteFile(f, nil, 0o644)
	st, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := ofStat(st, func(name string) ([]byte, error) { return encode(append([]entry(nil), odd...)), nil }); err == nil {
		t.Errorf("a file with such a list was taken as read: %+v", a)
	}
}
