package posixaccess

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var gufiBin = cmp.Or(os.Getenv("STUDIO_GUFI_BIN"), "/opt/gufi/bin")

// GUFI where every account can run it, and where one thing on the way to
// it, or one library it loads, is closed to others.
func TestRunnableByAll(t *testing.T) {
	if _, err := os.Stat(filepath.Join(gufiBin, "gufi_query")); err != nil {
		t.Skip("no GUFI")
	}
	if why := RunnableByAll(gufiBin); why != "" {
		t.Skipf("this host's GUFI is not runnable by all: %s", why)
	}
	libs, err := Loads(filepath.Join(gufiBin, "gufi_query"))
	if err != nil || len(libs) == 0 || !strings.Contains(libs[0].Path, "ld-") {
		t.Fatalf("%v %v", libs, err)
	}

	// Linked from a folder others cannot pass.
	shut := t.TempDir()
	os.Chmod(shut, 0o700)
	bin := filepath.Join(shut, "bin")
	os.Mkdir(bin, 0o755)
	for _, p := range GufiPrograms {
		os.Symlink(filepath.Join(gufiBin, p), filepath.Join(bin, p))
	}
	if why := RunnableByAll(bin); !strings.Contains(why, "may pass "+shut) {
		t.Errorf("shut: %q", why)
	}
	os.Chmod(shut, 0o755)
	passedTo(shut)
	if why := RunnableByAll(bin); why != "" {
		t.Errorf("open: %q", why)
	}

	// A copy that cannot be run by others, and one whose library is
	// closed.
	own := filepath.Join(shut, "own")
	os.MkdirAll(filepath.Join(own, "bin"), 0o755)
	os.MkdirAll(filepath.Join(own, "lib"), 0o755)
	q := filepath.Join(own, "bin", "gufi_query")
	b, _ := os.ReadFile(filepath.Join(gufiBin, "gufi_query"))
	os.WriteFile(q, b, 0o700)
	if why := RunnableByAll(filepath.Join(own, "bin")); !strings.Contains(why, "may run "+q) {
		t.Errorf("own program: %q", why)
	}
	os.Chmod(q, 0o755)
	if why := RunnableByAll(filepath.Join(own, "bin")); why != "" {
		t.Errorf("own program, open: %q", why)
	}
	for _, l := range libs[1:] {
		if strings.HasPrefix(l.Path, filepath.Dir(gufiBin)+"/") {
			b, _ := os.ReadFile(l.Path)
			lib := filepath.Join(own, "lib", filepath.Base(l.Path))
			os.WriteFile(lib, b, 0o600)
			if why := RunnableByAll(filepath.Join(own, "bin")); !strings.Contains(why, "may read "+lib) {
				t.Errorf("own library: %q", why)
			}
			break
		}
	}
	if why := RunnableByAll(t.TempDir()); !strings.Contains(why, "gufi_query") {
		t.Errorf("none: %q", why)
	}
}

func passedTo(dir string) {
	for d := filepath.Dir(dir); strings.HasPrefix(d, filepath.Clean(os.TempDir())+"/"); d = filepath.Dir(d) {
		if os.Chmod(d, 0o755) != nil {
			break
		}
	}
}

// A GUFI others cannot run is copied where they can: made apart, checked,
// put in place whole; left as it is when it is the same; made again when
// the GUFI changes; never put in place when it fails the check.
func TestCopyGufi(t *testing.T) {
	if _, err := os.Stat(filepath.Join(gufiBin, "gufi_query")); err != nil {
		t.Skip("no GUFI")
	}
	ctx := context.Background()
	shut := t.TempDir()
	passedTo(shut)
	os.Chmod(shut, 0o700)
	if out, err := exec.Command("cp", "-a", filepath.Dir(gufiBin), filepath.Join(shut, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	from := filepath.Join(shut, "gufi", "bin")
	if why := RunnableByAll(from); !strings.Contains(why, "may pass "+shut) {
		t.Fatalf("the GUFI to copy: %q", why)
	}
	place := filepath.Join(t.TempDir(), "place")
	os.Mkdir(place, 0o755)
	to := filepath.Join(place, GufiCopyName)
	if why := GufiCopied(to); !strings.Contains(why, "no copy") {
		t.Errorf("before: %q", why)
	}

	changed, err := CopyGufi(ctx, from, to)
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	if why := GufiCopied(to); why != "" {
		t.Fatalf("copied: %q", why)
	}
	libs, err := Loads(filepath.Join(to, "bin", "gufi_query"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range libs {
		if strings.HasPrefix(l.Path, shut) {
			t.Errorf("the copy still loads %s", l.Path)
		}
	}
	if out, _ := exec.Command(filepath.Join(to, "bin", "gufi_query"), "-h").CombinedOutput(); strings.Contains(string(out), "error while loading") {
		t.Errorf("the copy does not run: %s", out)
	}
	ino := func() uint64 { st, _ := os.Stat(to); return st.Sys().(*syscall.Stat_t).Ino }
	first := ino()

	// The same: left as it is.
	if changed, err := CopyGufi(ctx, from, to); err != nil || changed || ino() != first {
		t.Errorf("same: %v %v", changed, err)
	}

	// Left part made: removed; a copy with no stamp is not used, and made
	// again.
	os.Mkdir(to+".new-123", 0o700)
	os.Remove(filepath.Join(to, gufiStampName))
	if why := GufiCopied(to); !strings.Contains(why, "no copy") {
		t.Errorf("no stamp: %q", why)
	}
	if changed, err := CopyGufi(ctx, from, to); err != nil || !changed {
		t.Errorf("no stamp: %v %v", changed, err)
	}
	if left := halfMade(to); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	// The copy it took the place of is kept beside it, as a reading may
	// have started from it.
	if kept, _ := filepath.Glob(to + ".was-*"); len(kept) != 1 {
		t.Errorf("kept: %v", kept)
	}
	// Folders 0755, programs 0755 and libraries 0644, all this account's.
	filepath.WalkDir(to, func(p string, d fs.DirEntry, err error) error {
		st, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0o644)
		if d.IsDir() || strings.HasPrefix(p, filepath.Join(to, "bin")+"/") {
			want = 0o755
		}
		if st.Mode().Perm() != want || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			t.Errorf("%s: %o, owner %d", p, st.Mode().Perm(), st.Sys().(*syscall.Stat_t).Uid)
		}
		return nil
	})
	if !GufiCopyCurrent(from, to) {
		t.Error("made now, the copy is not found in step")
	}

	// GUFI changed: made again, and swapped.
	second := ino()
	f, _ := os.OpenFile(filepath.Join(from, "gufi_query"), os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte{0})
	f.Close()
	if GufiCopyCurrent(from, to) {
		t.Error("GUFI changed, the copy is found in step")
	}
	if changed, err := CopyGufi(ctx, from, to); err != nil || !changed || ino() == second {
		t.Errorf("changed: %v %v", changed, err)
	}
	b, _ := os.ReadFile(filepath.Join(to, "bin", "gufi_query"))
	if b[len(b)-1] != 0 {
		t.Error("the copy is not of the changed GUFI")
	}

	// A copy that fails the check is never put in place.
	third := ino()
	f, _ = os.OpenFile(filepath.Join(from, "gufi_query"), os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte{1})
	f.Close()
	verifyCopy = func(string) string { return "no" }
	t.Cleanup(func() { verifyCopy = RunnableByAll })
	if changed, err := CopyGufi(ctx, from, to); err == nil || changed || ino() != third {
		t.Errorf("failed check: %v %v", changed, err)
	}
	if left := halfMade(to); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	verifyCopy = RunnableByAll

	// The same files, touched: the quick look finds them changed, and
	// CopyGufi, reading them, leaves the copy and notes them. Here the
	// byte the failed check's copy had is taken off, so the GUFI is the
	// copy's again.
	f, _ = os.OpenFile(filepath.Join(from, "gufi_query"), os.O_RDWR, 0)
	st, _ := f.Stat()
	f.Truncate(st.Size() - 1)
	f.Close()
	if GufiCopyCurrent(from, to) {
		t.Error("changed and back, the copy is found in step by its time")
	}
	if changed, err := CopyGufi(ctx, from, to); err != nil || changed || ino() != third || !GufiCopyCurrent(from, to) {
		t.Errorf("back as it was: %v %v", changed, err)
	}
	os.Chtimes(filepath.Join(from, "gufi_query"), time.Now(), time.Now())
	if GufiCopyCurrent(from, to) {
		t.Error("touched, the copy is found in step")
	}
	fourth := ino()
	if changed, err := CopyGufi(ctx, from, to); err != nil || changed || ino() != fourth || !GufiCopyCurrent(from, to) {
		t.Errorf("touched: %v %v %v", changed, err, GufiCopyCurrent(from, to))
	}

	// Kept copies older than gufiKeepOld go at the next copy; those newer
	// stay.
	kept, _ := filepath.Glob(to + ".was-*")
	if len(kept) < 2 {
		t.Fatalf("kept: %v", kept)
	}
	removeOld(to, time.Hour)
	if now, _ := filepath.Glob(to + ".was-*"); len(now) != len(kept) {
		t.Errorf("new ones removed: %v", now)
	}
	removeOld(to, 0)
	if now, _ := filepath.Glob(to + ".was-*"); len(now) != 0 {
		t.Errorf("old ones left: %v", now)
	}

	// Opened to others' writing: not used, and not made there.
	os.Chmod(to, 0o777)
	if why := GufiCopied(to); !strings.Contains(why, "cannot be trusted") {
		t.Errorf("loose: %q", why)
	}
	os.Chmod(to, 0o755)
	os.Chmod(place, 0o777)
	if _, err := CopyGufi(ctx, from, to); err == nil {
		t.Error("made in a folder others may write in")
	}
	if GufiCopyCurrent(from, to) {
		t.Error("in a folder others may write in, the copy is found in step")
	}
	os.Chmod(place, 0o755)

	// Removed whole, with what is beside it.
	os.Mkdir(to+".new-9", 0o700)
	os.Mkdir(to+".was-9", 0o700)
	if err := RemoveGufiCopy(to); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(to + "*"); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

// halfMade is what a CopyGufi stopped part way leaves beside to.
func halfMade(to string) []string {
	a, _ := filepath.Glob(to + ".new-*")
	b, _ := filepath.Glob(to + ".old-*")
	return append(a, b...)
}

// A GUFI whose own library others cannot read: the copy carries it, and
// loads it from the copy.
func TestCopyGufiWithItsOwnLibrary(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	shut := t.TempDir()
	passedTo(shut)
	os.Chmod(shut, 0o700)
	bin, lib := filepath.Join(shut, "gufi", "bin"), filepath.Join(shut, "gufi", "lib")
	os.MkdirAll(bin, 0o755)
	os.MkdirAll(lib, 0o755)
	src := filepath.Join(shut, "src")
	os.Mkdir(src, 0o700)
	os.WriteFile(filepath.Join(src, "own.c"), []byte("int own(void) { return 7; }\n"), 0o600)
	os.WriteFile(filepath.Join(src, "q.c"), []byte("int own(void);\nint main(void) { return own() == 7 ? 0 : 1; }\n"), 0o600)
	for _, args := range [][]string{
		{"-shared", "-fPIC", "-Wl,-soname,libown.so.1", "-o", filepath.Join(lib, "libown.so.1"), filepath.Join(src, "own.c")},
		{"-o", filepath.Join(bin, "gufi_query"), filepath.Join(src, "q.c"), "-L" + lib, "-l:libown.so.1", "-Wl,--enable-new-dtags,-rpath,$ORIGIN/../lib"},
	} {
		if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
			t.Skipf("cc: %v %s", err, out)
		}
	}
	os.Chmod(filepath.Join(lib, "libown.so.1"), 0o600)
	if why := RunnableByAll(bin); why == "" {
		t.Fatal("the GUFI to copy is runnable by all")
	}
	place := filepath.Join(t.TempDir(), "place")
	os.Mkdir(place, 0o755)
	to := filepath.Join(place, GufiCopyName)
	if _, err := CopyGufi(context.Background(), bin, to); err != nil {
		t.Fatal(err)
	}
	if why := GufiCopied(to); why != "" {
		t.Fatal(why)
	}
	libs, _ := Loads(filepath.Join(to, "bin", "gufi_query"))
	found := false
	for _, l := range libs {
		found = found || filepath.Clean(l.Path) == filepath.Join(to, "lib", "libown.so.1")
		if strings.HasPrefix(l.Path, shut) {
			t.Errorf("loads %s", l.Path)
		}
	}
	if !found {
		t.Errorf("libown not loaded from the copy: %v", libs)
	}
	if st, _ := os.Stat(filepath.Join(to, "lib", "libown.so.1")); st.Mode().Perm() != 0o644 {
		t.Errorf("%v", st.Mode())
	}
	if err := exec.Command(filepath.Join(to, "bin", "gufi_query")).Run(); err != nil {
		t.Errorf("the copy does not run: %v", err)
	}
}
