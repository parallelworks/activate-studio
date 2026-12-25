package posixaccess

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// The permission pass changes the mode of the index path itself and never
// what a link in its place points at: a file or a folder read before a link
// took its place is refused, and what the link points at, outside the index,
// keeps its mode, with access lists or without, opened or closed.
func TestAModeIsNeverChangedThroughALink(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	me := uint32(os.Geteuid())
	for _, folder := range []bool{false, true} {
		for _, c := range []struct {
			name    string
			noLists bool
			a       Access
		}{
			{"closed", false, Access{}},
			{"listed", false, Access{Users: map[uint32]uint16{me + 54321: 5}}},
			{"without lists", true, Access{Other: 5}},
		} {
			base := t.TempDir()
			outside, index := filepath.Join(base, "outside"), filepath.Join(base, "index")
			os.Mkdir(index, 0o755)
			p := filepath.Join(index, "x")
			want := os.FileMode(0o644)
			if folder {
				want = 0o755
				if err := os.Mkdir(outside, want); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(p, 0o751); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(outside, nil, want); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, nil, 0o640); err != nil {
					t.Fatal(err)
				}
			}
			os.Chmod(outside, want)
			st, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, p); err != nil {
				t.Fatal(err)
			}
			own := uint16(6)
			if folder {
				own = 7
			}
			changed, _, err := (putter{noLists: c.noLists}).put(p, st, c.a, own)
			if got := modeAt(t, outside); got != want {
				t.Errorf("folder %v, %s: what the link points at went from %o to %o", folder, c.name, want, got)
			}
			if changed && err == nil {
				t.Errorf("folder %v, %s: the link was taken as changed", folder, c.name)
			}
		}
	}
}

// A link in the index folder that points outside it is passed by: what it
// points at keeps its mode after the whole pass.
func TestALinkInTheIndexIsPassedBy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	base := t.TempDir()
	src, index, outside := filepath.Join(base, "lib"), filepath.Join(base, "index"), filepath.Join(base, "outside")
	for _, d := range []string{src, filepath.Join(src, "open"), index, filepath.Join(index, "open"), outside} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(outside, "f"), nil, 0o644)
	os.Chmod(filepath.Join(src, "open"), 0o700)
	for _, l := range [][2]string{{outside, "out"}, {filepath.Join(outside, "f"), "f"}, {outside, "open/out"}} {
		if err := os.Symlink(l[0], filepath.Join(index, l[1])); err != nil {
			t.Fatal(err)
		}
	}
	m := &Mirror{Src: src}
	if _, err := m.Tree(context.Background(), "", index, false, true); err != nil {
		t.Fatal(err)
	}
	if got := modeAt(t, outside); got != 0o755 {
		t.Errorf("the folder a link points at: %o", got)
	}
	if got := modeAt(t, filepath.Join(outside, "f")); got != 0o644 {
		t.Errorf("the file a link points at: %o", got)
	}
	if got := modeAt(t, filepath.Join(index, "open")); got != 0o700 {
		t.Errorf("the index folder itself: %o", got)
	}
}

// elfNaming is a program of this machine's kind whose loader is interp: an
// ELF header and the one program header that names it, which is all
// interpOf reads. It is never run.
func elfNaming(interp string) []byte {
	b := make([]byte, 64+56)
	copy(b, "\x7fELF")
	b[4], b[5], b[6] = 2, 1, 1 // 64 bits, little endian, version 1
	le := binary.LittleEndian
	le.PutUint16(b[16:], 2)  // a program
	le.PutUint16(b[18:], 62) // x86-64; what it is does not matter here
	le.PutUint32(b[20:], 1)  // version
	le.PutUint64(b[32:], 64) // program headers right after this one
	le.PutUint16(b[52:], 64) // this header's size
	le.PutUint16(b[54:], 56) // a program header's
	le.PutUint16(b[56:], 1)  // one of them
	le.PutUint16(b[58:], 64) // a section header's size; there are none
	ph := b[64:]
	le.PutUint32(ph[0:], 3)   // PT_INTERP
	le.PutUint32(ph[4:], 4)   // readable
	le.PutUint64(ph[8:], 120) // where the name is
	le.PutUint64(ph[32:], uint64(len(interp)+1))
	le.PutUint64(ph[40:], uint64(len(interp)+1))
	le.PutUint64(ph[48:], 1)
	return append(append(b, interp...), 0)
}

// Before the setting is turned on, the GUFI programs, the folders on the
// way to them and the loader each names are ones only the Studio's account
// or root can change; otherwise GufiChangeable names which one is not.
func TestAGufiAnotherAccountCouldChangeIsNamed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may change everything")
	}
	if !rootMapped() {
		t.Skip("this user namespace does not map root, so who owns the system's folders is not known")
	}
	base := t.TempDir()
	bin, libs := filepath.Join(base, "bin"), filepath.Join(base, "lib")
	os.Mkdir(bin, 0o755)
	os.Mkdir(libs, 0o755)
	ld := filepath.Join(libs, "ld.so")
	os.WriteFile(ld, []byte("x"), 0o755)
	os.Chmod(ld, 0o755)
	query, sqlite := filepath.Join(bin, "gufi_query"), filepath.Join(bin, "gufi_sqlite3")
	for _, p := range []string{query, sqlite} {
		os.WriteFile(p, elfNaming(ld), 0o755)
		os.Chmod(p, 0o755)
	}
	if got := GufiChangeable(bin); got != "" {
		t.Fatalf("a GUFI closed to others' writing: %q", got)
	}
	for _, c := range []struct {
		p    string
		mode os.FileMode
	}{
		{bin, 0o777}, {query, 0o757}, {sqlite, 0o757}, {libs, 0o777}, {ld, 0o757},
	} {
		os.Chmod(c.p, c.mode)
		got := GufiChangeable(bin)
		os.Chmod(c.p, 0o755)
		if got != "other accounts can change "+c.p {
			t.Errorf("%s at %o: %q", c.p, c.mode, got)
		}
	}
	// gufi_sqlite3 is not every GUFI's: none is as good as a closed one.
	os.Remove(sqlite)
	if got := GufiChangeable(bin); got != "" {
		t.Errorf("without gufi_sqlite3: %q", got)
	}
	// A script in its place names no loader: it is checked, with its
	// folder, and that is all.
	os.WriteFile(sqlite, []byte("#!/bin/sh\n"), 0o755)
	os.Chmod(sqlite, 0o755)
	if got := GufiChangeable(bin); got != "" {
		t.Errorf("a script: %q", got)
	}
	os.Chmod(sqlite, 0o757)
	if got := GufiChangeable(bin); got != "other accounts can change "+sqlite {
		t.Errorf("a script everyone may write: %q", got)
	}
}

// A source folder whose access list holds an entry of a kind the Studio
// does not know is not read: the check counts its index folder as closed
// and names it, and the pass leaves that folder to the Studio's account.
// The kernel keeps no such list, so the list is given as it is read.
func TestTheCheckNamesAFolderWithAnEntryOfAKindNotKnown(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as an ordinary account")
	}
	base := t.TempDir()
	src, index := filepath.Join(base, "lib"), filepath.Join(base, "index")
	modes := map[string]os.FileMode{"": 0o755, "open": 0o755, "odd": 0o755}
	tree(t, src, modes, false)
	tree(t, index, modes, true)
	odd := filepath.Join(src, "odd")
	unknown := encode([]entry{{tagUserObj, 7, noID}, {tagGroupObj, 5, noID}, {tagOther, 5, noID}})
	unknown = binary.LittleEndian.AppendUint16(unknown, 0x40)
	unknown = binary.LittleEndian.AppendUint16(unknown, 5)
	unknown = binary.LittleEndian.AppendUint32(unknown, 54321)
	was := listAt
	t.Cleanup(func() { listAt = was })
	listAt = func(at, name string) ([]byte, error) {
		if to, _ := os.Readlink(at); to == odd && name == aclAccess {
			return unknown, nil
		}
		return was(at, name)
	}
	rep, err := (&Mirror{Src: src, Dry: true}).Tree(context.Background(), "", index, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Closed != 1 || !slices.Equal(rep.Examples, []string{"odd"}) {
		t.Errorf("the check: closed %d, examples %q", rep.Closed, rep.Examples)
	}
	if _, err := (&Mirror{Src: src}).Tree(context.Background(), "", index, false, true); err != nil {
		t.Fatal(err)
	}
	if got := modeAt(t, filepath.Join(index, "odd")); got != 0o700 {
		t.Errorf("the folder: %o", got)
	}
	if got := modeAt(t, filepath.Join(index, "open")); got != 0o755 {
		t.Errorf("the folder beside it: %o", got)
	}
}
