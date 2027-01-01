//go:build unix

package reach

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A folder this account may list and not enter, or may not open, is listed
// by name with the rest, and one it may list is listed.
func TestAFolderNotToBeEnteredIsListed(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root enters every folder")
	}
	b := newBed(t)
	for name, mode := range map[string]os.FileMode{"look": 0o444, "shut": 0} {
		b.put(b.at(name+"/f.md"), "x")
		if err := os.Chmod(b.at(name), mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(b.at(name), 0o755) })
	}
	for _, name := range []string{"look", "shut"} {
		if st, err := Stat(b.root, b.at(name)); err != nil || !st.IsDir() {
			t.Errorf("Stat(%s): %v", name, err)
		}
		if err := Check(b.root, b.at(name)); err != nil {
			t.Errorf("Check(%s): %v", name, err)
		}
	}
	d, err := OpenDir(b.root, b.root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if st, err := d.StatIn("shut"); err != nil || !st.IsDir() {
		t.Errorf("StatIn(shut): %v", err)
	}
	list, err := ReadDir(b.root, b.at("look"))
	if err != nil || len(list) != 1 || list[0].Name() != "f.md" {
		t.Errorf("ReadDir(look): %v %v", list, err)
	}
	if _, err := ReadDir(b.root, b.at("shut")); !os.IsPermission(err) {
		t.Errorf("ReadDir(shut): %v", err)
	}
	var seen []string
	WalkDir(b.root, b.root, func(p string, e fs.DirEntry, err error) error {
		seen = append(seen, strings.TrimPrefix(strings.TrimPrefix(p, b.root), "/"))
		return nil
	})
	for _, want := range []string{"look", "look/f.md", "shut"} {
		if !slices.Contains(seen, want) {
			t.Errorf("WalkDir did not name %s: %q", want, seen)
		}
	}
}

// A named pipe in the library is refused at once, read or written, by name
// or through a link, whether or not a program has its other end open.
func TestANamedPipeIsRefused(t *testing.T) {
	b := newBed(t)
	if err := syscall.Mkfifo(b.at("pipe"), 0o666); err != nil {
		t.Skip(err)
	}
	b.link("pipe", "to-pipe")
	try := func(what string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- fn() }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: no error", what)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("%s waits", what)
			// Let it go.
			if f, err := os.OpenFile(b.at("pipe"), os.O_RDWR, 0); err == nil {
				defer f.Close()
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	all := func(when string) {
		for _, name := range []string{"pipe", "to-pipe"} {
			try(when+": WriteFile "+name, func() error { return WriteFile(b.root, b.at(name), []byte("x"), 0o644) })
			try(when+": ReadFile "+name, func() error { _, err := ReadFile(b.root, b.at(name)); return err })
		}
	}
	all("nothing at the other end")
	f, err := os.OpenFile(b.at("pipe"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	all("a program at the other end")
}
