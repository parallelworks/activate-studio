package reach

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

type bed struct {
	t                    *testing.T
	root, out, own, data string
}

func newBed(t *testing.T) *bed {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("makes symbolic links")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &bed{t, filepath.Join(dir, "kb"), filepath.Join(dir, "out"), filepath.Join(dir, "own"), filepath.Join(dir, "data")}
	for p, s := range map[string]string{filepath.Join(b.root, "d", "in.md"): "in", filepath.Join(b.out, "in.md"): "OUT", filepath.Join(b.own, "in.md"): "OWN", filepath.Join(b.data, "in.md"): "data"} {
		b.put(p, s)
	}
	b.put(filepath.Join(b.out, "only-outside.md"), "OUT")
	b.link(b.out, "away")
	b.link(b.own, "studio")
	b.link(b.data, "data")
	b.link(filepath.Join(b.root, "d"), "near")
	b.link("d/none.md", "dangling")
	Set(Policy{Own: []string{b.own}, Hold: true, Allow: []string{b.data}})
	t.Cleanup(Reset)
	return b
}

func (b *bed) put(p, s string) {
	b.t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bed) link(to, name string) {
	b.t.Helper()
	if err := os.Symlink(to, filepath.Join(b.root, name)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bed) at(p string) string { return filepath.Join(b.root, p) }

func TestWhatALibraryOpens(t *testing.T) {
	b := newBed(t)
	for p, want := range map[string]error{"d/in.md": nil, "near/in.md": nil, "data/in.md": nil, "away/in.md": ErrOutside, "studio/in.md": ErrOwn, "away": ErrOutside, "studio": ErrOwn, "dangling": fs.ErrNotExist} {
		_, err := Stat(b.root, b.at(p))
		if !errors.Is(err, want) || want == nil && err != nil {
			t.Errorf("stat %s: %v", p, err)
		}
		if filepath.Ext(p) == ".md" {
			if _, err := ReadFile(b.root, b.at(p)); !errors.Is(err, want) || want == nil && err != nil {
				t.Errorf("read %s: %v", p, err)
			}
		}
	}
	// A file not there yet is judged by the folder it would be in.
	if err := Check(b.root, b.at("away/new.md")); !errors.Is(err, ErrOutside) {
		t.Errorf("new file outside: %v", err)
	}
	if err := WriteFile(b.root, b.at("away/new.md"), []byte("x"), 0o644); !errors.Is(err, ErrOutside) {
		t.Errorf("written outside: %v", err)
	}
	if err := MkdirAll(b.root, b.at("away/a/b"), 0o755); !errors.Is(err, ErrOutside) {
		t.Errorf("made outside: %v", err)
	}
	if err := WriteFile(b.root, b.at("data/new.md"), []byte("x"), 0o644); err != nil {
		t.Errorf("an allowed folder: %v", err)
	}
	// Links followed, the Studio's own files apart.
	p, _ := Current()
	p.Hold = false
	Set(p)
	if got, err := ReadFile(b.root, b.at("away/in.md")); err != nil || string(got) != "OUT" {
		t.Errorf("single user: %q %v", got, err)
	}
	if _, err := ReadFile(b.root, b.at("studio/in.md")); !errors.Is(err, ErrOwn) {
		t.Errorf("single user, the Studio's own: %v", err)
	}
}

// The Studio's own file under another name in the library is still its own.
func TestAHardLinkToTheStudiosFile(t *testing.T) {
	b := newBed(t)
	key := filepath.Join(b.own, "key")
	b.put(key, "OWN")
	if err := os.Link(key, b.at("d/key")); err != nil {
		t.Skip(err)
	}
	p, _ := Current()
	p.Own = append(p.Own, key)
	Set(p)
	if _, err := ReadFile(b.root, b.at("d/key")); !errors.Is(err, ErrOwn) {
		t.Errorf("%v", err)
	}
}

func TestAChildHasItsParentsPolicy(t *testing.T) {
	b := newBed(t)
	k, v, _ := strings.Cut(Env(), "=")
	Reset()
	t.Setenv(k, v)
	if err := FromEnv(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(b.root, b.at("away/in.md")); !errors.Is(err, ErrOutside) {
		t.Errorf("%v", err)
	}
	t.Setenv(k, "not json")
	if FromEnv() == nil {
		t.Error("a policy that cannot be read was passed over")
	}
}

// swapping turns name between a folder of the library and a link out of it
// for as long as the test runs.
func (b *bed) swapping(name string) (stop func()) {
	real, link := b.at(name+".real"), b.at(name+".link")
	os.MkdirAll(real, 0o755)
	b.put(filepath.Join(real, "in.md"), "in")
	b.link(b.out, filepath.Base(link))
	var end atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		at := b.at(name)
		for !end.Load() {
			os.Rename(real, at)
			runtime.Gosched()
			os.Rename(at, real)
			os.Rename(link, at)
			runtime.Gosched()
			os.Rename(at, link)
		}
	}()
	return func() { end.Store(true); <-done }
}

func TestAFolderSwappedForALinkWhileItIsRead(t *testing.T) {
	b := newBed(t)
	defer b.swapping("turn")()
	ok := 0
	for range 20000 {
		f, err := Open(b.root, b.at("turn/in.md"))
		if err != nil {
			continue
		}
		got, _ := io.ReadAll(f)
		again, aerr := os.ReadFile(f.Path())
		f.Close()
		if string(got) != "in" || runtime.GOOS == "linux" && (aerr != nil || string(again) != "in") {
			t.Fatalf("read %q, by its path %q %v", got, again, aerr)
		}
		ok++
		WalkDir(b.root, b.at("turn"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Name() == "only-outside.md" {
				t.Fatal("listed the folder outside")
			}
			return nil
		})
	}
	if ok == 0 {
		t.Error("never read: the test shows nothing")
	}
}

func TestAFolderSwappedForALinkWhileItIsWritten(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("writes go by the place found on this system")
	}
	b := newBed(t)
	stop := b.swapping("turn")
	ok := 0
	for range 20000 {
		if WriteFile(b.root, b.at("turn/new.md"), []byte("x"), 0o644) == nil {
			ok++
		}
		MkdirAll(b.root, b.at("turn/made/more"), 0o755)
		Change(b.root, b.at("turn/in.md"), func(p string) error { return os.Chmod(p, 0o600) })
	}
	stop()
	if ok == 0 {
		t.Error("never written: the test shows nothing")
	}
	entries, _ := os.ReadDir(b.out)
	if st, err := os.Stat(filepath.Join(b.out, "in.md")); len(entries) != 2 || err != nil || st.Mode().Perm() != 0o644 {
		t.Errorf("the folder outside was changed: %v %v", entries, st)
	}
}
