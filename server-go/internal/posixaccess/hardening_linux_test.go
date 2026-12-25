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

// Links are followed one part of the path at a time, so a folder a chain
// of links passes through is checked though neither the path as named nor
// its final target is in it: z/prog is closed to others; y, which everyone
// may write in, holds link2 -> z; x holds link1 -> y/link2.
func TestAFolderALinkPassesThroughIsChecked(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may change everything")
	}
	if !rootMapped() {
		t.Skip("this user namespace does not map root, so who owns the system's folders is not known")
	}
	dir := t.TempDir()
	x, y, z := filepath.Join(dir, "x"), filepath.Join(dir, "y"), filepath.Join(dir, "z")
	for _, d := range []string{x, y, z} {
		os.Mkdir(d, 0o755)
	}
	prog := filepath.Join(z, "prog")
	os.WriteFile(prog, []byte("x"), 0o755)
	os.Chmod(prog, 0o755)
	os.Symlink(z, filepath.Join(y, "link2"))
	os.Symlink(filepath.Join(y, "link2"), filepath.Join(x, "link1"))
	os.Symlink(filepath.Join(y, "link2", "prog"), filepath.Join(x, "p1"))
	// Relative, from its own folder.
	os.Symlink("../y/link2", filepath.Join(x, "rel"))
	os.Symlink("../z/prog", filepath.Join(x, "relz"))
	// ".." after link1, so in the folder link1 leads to (z's parent): the
	// path passes through y on the way.
	os.Symlink("link1/../z/prog", filepath.Join(x, "up"))
	os.Chmod(y, 0o777)
	t.Cleanup(func() { os.Chmod(y, 0o755) })
	for _, c := range []struct{ path, why string }{
		{prog, ""},
		{filepath.Join(x, "relz"), ""},
		{filepath.Join(y, "link2", "prog"), y},
		{filepath.Join(x, "link1", "prog"), y},
		{filepath.Join(x, "p1"), y},
		{filepath.Join(x, "rel", "prog"), y},
		{filepath.Join(x, "up"), y},
	} {
		got := othersMayChange(c.path)
		switch {
		case c.why == "" && got != "":
			t.Errorf("%s: refused: %s", c.path, got)
		case c.why != "" && got != "other accounts can change "+c.why:
			t.Errorf("%s: %q, not that other accounts can change %s", c.path, got, c.why)
		}
	}
	// A loop of links ends.
	os.Symlink("loop", filepath.Join(x, "loop"))
	if got := othersMayChange(filepath.Join(x, "loop")); !strings.Contains(got, "more than 40 links") {
		t.Errorf("a loop of links: %q", got)
	}
	// The sticky bit keeps what is in a folder to who owns it; on a file
	// it does nothing.
	sticky := filepath.Join(dir, "sticky")
	os.Mkdir(sticky, 0o755)
	own := filepath.Join(sticky, "prog")
	os.WriteFile(own, []byte("x"), 0o755)
	os.Chmod(own, os.ModeSticky|0o757)
	if got := othersMayChange(own); got != "other accounts can change "+own {
		t.Errorf("a sticky file everyone may write: %q", got)
	}
	os.Chmod(own, 0o755)
	os.Chmod(sticky, os.ModeSticky|0o777)
	t.Cleanup(func() { os.Chmod(sticky, 0o755) })
	if got := othersMayChange(own); got != "" {
		t.Errorf("the Studio's own file in a sticky folder everyone may write in: %q", got)
	}
}

// Where the user namespace does not map root, a file of an account it does
// not map shows as the overflow account, and the reason says its owner is
// not known here; elsewhere that it belongs to another account.
func TestAnOwnerNotKnownHereIsSaid(t *testing.T) {
	if got := ownerWhy("/bin/ls", 65534, 65534, false); got != "the account that owns /bin/ls is not known here, as in a container with accounts of its own" {
		t.Errorf("root not mapped: %q", got)
	}
	if got := ownerWhy("/bin/ls", 65534, 65534, true); got != "/bin/ls belongs to another account" {
		t.Errorf("root mapped: %q", got)
	}
	if got := ownerWhy("/bin/ls", 1001, 65534, false); got != "/bin/ls belongs to another account" {
		t.Errorf("an account of its own: %q", got)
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
