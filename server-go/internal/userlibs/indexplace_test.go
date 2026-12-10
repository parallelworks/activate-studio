//go:build !windows

package userlibs

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

func accountHere(t *testing.T) string {
	t.Helper()
	b, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// placed is the place an index of source goes, on this computer, where its
// /shared is top, its home home, and GUFI is in bin.
func placed(top, bin, home, source string) string {
	was := sharedTop
	sharedTop = top
	defer func() { sharedTop = was }()
	return placesFor(func(argv []string, _ time.Duration) remote.Result {
		out, err := exec.Command(argv[0], argv[1:]...).Output()
		if err != nil {
			return remote.Result{Code: 1}
		}
		return remote.Result{Stdout: string(out)}
	}, bin, home, source).Dir
}

func TestDefaultsGoInSharedWhereThereIsOne(t *testing.T) {
	dir := t.TempDir()
	home, top, me := filepath.Join(dir, "home"), filepath.Join(dir, "shared"), accountHere(t)
	mine := filepath.Join(top, me)
	old, leaves := filepath.Join(dir, "old"), filepath.Join(dir, "new")
	exe(t, filepath.Join(old, "gufi_dir2index"), "#!/bin/sh\necho usage\n")
	exe(t, filepath.Join(leaves, "gufi_dir2index"), "#!/bin/sh\necho '--skip-file <f>'\n")
	src := filepath.Join(top, "data")

	if got := placed(top, leaves, home, src); got != home {
		t.Errorf("no /shared: %s", got)
	}
	os.MkdirAll(top, 0o755)
	if got := placed(top, leaves, home, src); got != mine {
		t.Errorf("their folder, to be made: %s", got)
	}
	if left, _ := os.ReadDir(top); len(left) > 0 {
		t.Errorf("a check makes nothing: %v", left)
	}
	os.MkdirAll(mine, 0o755)
	for what, s := range map[string]string{"on it": src, "in it": filepath.Join(mine, "papers"), "elsewhere": "/data/x", "home": filepath.Join(home, "x")} {
		if got := placed(top, leaves, home, s); got != mine {
			t.Errorf("%s: %s", what, got)
		}
	}
	// Their folder itself: the index in it is left out of its own index,
	// with a GUFI that can.
	for _, s := range []string{mine, top} {
		if got := placed(top, leaves, home, s); got != mine {
			t.Errorf("around it: %s", got)
		}
		if got := placed(top, old, home, s); got != home {
			t.Errorf("around it, with a GUFI that cannot leave it out: %s", got)
		}
		if got := placed(top, filepath.Join(dir, "none-yet"), home, s); got != mine {
			t.Errorf("around it, with the Studio's GUFI to come: %s", got)
		}
	}
	if left, _ := os.ReadDir(mine); len(left) > 0 {
		t.Errorf("what was tried is left: %v", left)
	}
	// The Studio's own folder there, as a link, is not used.
	os.Symlink(dir, filepath.Join(mine, ownDir))
	if got := placed(top, leaves, home, src); got != home {
		t.Errorf("a link: %s", got)
	}
	os.Remove(filepath.Join(mine, ownDir))
	if os.Getuid() != 0 {
		os.Chmod(mine, 0o500)
		if got := placed(top, leaves, home, src); got != home {
			t.Errorf("not theirs to write: %s", got)
		}
		os.Chmod(mine, 0o755)
		os.Remove(mine)
		os.Chmod(top, 0o555)
		if got := placed(top, leaves, home, src); got != home {
			t.Errorf("cannot be made: %s", got)
		}
		os.Chmod(top, 0o755)
	}
}

func TestIndexDeleteInShared(t *testing.T) {
	home, shared := t.TempDir(), t.TempDir()
	src := filepath.Join(shared, "ann")
	idx := filepath.Join(src, ownDir, "indexes", "ann-1234")
	// Inside the folder indexed, in the Studio's own folder there.
	builtIndex(t, idx, src)
	if got := runDelete(t, home, idx, src); got != "deleted" {
		t.Fatalf("got %q", got)
	}
	if _, err := os.Stat(filepath.Join(src, ownDir)); !os.IsNotExist(err) {
		t.Error("the Studio's folder is left there, empty")
	}
	if _, err := os.Stat(filepath.Join(src, "paper.pdf")); err != nil {
		t.Error("the folder indexed was touched")
	}
	// One whose first build never finished has the build's mark.
	touch(t, filepath.Join(idx, ".studio-index-of"))
	touch(t, filepath.Join(idx, ".build", "ann", "db.db"))
	if got := runDelete(t, home, idx, src); got != "deleted" {
		t.Errorf("unfinished: %q", got)
	}
	// No mark: not the Studio's, wherever it is.
	touch(t, filepath.Join(idx, "tree", "db.db"))
	if got := runDelete(t, home, idx, src); got != "foreign" {
		t.Errorf("no mark: %q", got)
	}
	if _, err := os.Stat(filepath.Join(idx, "tree", "db.db")); err != nil {
		t.Error("what the Studio did not make was deleted")
	}
	for p, want := range map[string]string{filepath.Join(src, ownDir): "refused", filepath.Join(src, ownDir, "indexes"): "foreign"} {
		if got := runDelete(t, home, p, src); got != want {
			t.Errorf("%s: %q", p, got)
		}
	}
}

// cloudAs has the platform say of cluster-a that it is a cloud cluster
// with its home at home.
func cloudAs(t *testing.T, home string, homeShared bool) {
	t.Helper()
	cloudMu.Lock()
	for _, k := range []string{"", "cli-key"} {
		for _, site := range []string{"cluster-a"} {
			cloudCache[remote.KeyID(k)+"|"+site] = cloudSeen{time.Now(), jsonv.NewObject("cluster", "cluster-a", "cloud", true, "home", home, "homeShared", homeShared, "storage", []any{})}
		}
	}
	cloudMu.Unlock()
	t.Cleanup(func() { cloudMu.Lock(); clear(cloudCache); cloudMu.Unlock() })
}

// A folder that is the person's own in /shared is indexed in itself, the
// index left out of it; the rebuild and the delete work there; and what
// is there is the person's alone.
func TestAnIndexInShared(t *testing.T) {
	h, homes := buildHarness(t)
	mine := filepath.Join(sharedTop, accountHere(t))
	write(t, filepath.Join(mine, "notes.txt"), "wind tunnel notes\n")
	write(t, filepath.Join(mine, "runs", "a.md"), "# Run\n")
	write(t, filepath.Join(mine, ownDir, "indexes", "other-1", "other", "secret.txt"), "not indexed\n")

	ask := map[string]any{"cluster": "cluster-a", "sourceRoot": mine, "depth": "text", "gufiBin": gufiBinDir()}
	test := h.post("/api/user-libraries/space/test", ask)
	if test.Body["ok"] != true {
		t.Fatalf("%v", test.Body)
	}
	at := test.Body["indexDir"].(string)
	match(t, at, `^`+regexp.QuoteMeta(mine)+`/\.activate-studio/indexes/`+accountHere(t)+`-[0-9a-f]{8}$`, "index dir")
	match(t, firstFailed(h.post("/api/user-libraries/space/test", map[string]any{"cluster": "cluster-a", "sourceRoot": mine, "indexRoot": mine + "/idx"})), `inside the folder being indexed`, "one they chose inside it")

	b := h.post("/api/user-libraries/pw/build", ask)
	if b.Status != 200 {
		t.Fatalf("%v", b.Body)
	}
	id := b.Body["id"].(string)
	got := h.waitFor(id)
	eq(t, []any{got["state"], got["error"], got["files"], got["indexFolder"]}, []any{"ready", nil, 2, at}, "built, without its own files")
	eq(t, perm(t, filepath.Join(mine, ownDir)), os.FileMode(0o700), "the person's alone")
	if _, err := os.Stat(filepath.Join(at, ".studio-index-of")); err == nil {
		t.Error("a finished build's mark is left")
	}
	if _, err := os.Stat(filepath.Join(homes["cluster-a"], ownDir, "indexes")); err == nil {
		t.Error("an index folder under home")
	}

	// Home is wiped: the index is there, and a rebuild works.
	os.RemoveAll(filepath.Join(homes["cluster-a"], ownDir))
	write(t, filepath.Join(mine, "later.md"), "# later\n")
	if r := h.post("/api/user-libraries/"+id+"/refresh", nil); r.Status != 200 {
		t.Fatalf("%v", r.Body)
	}
	got = h.waitFor(id, "ready", "failed")
	eq(t, []any{got["error"], got["files"], got["indexFolder"]}, []any{nil, 3, at}, "rebuilt")

	if d := h.do(http.MethodDelete, "/api/user-libraries/"+id+"?index=1", nil); d.Status != 200 {
		t.Fatalf("%v", d.Body)
	}
	if _, err := os.Stat(at); !os.IsNotExist(err) {
		t.Error("the index is left")
	}
	for _, p := range []string{"notes.txt", filepath.Join(ownDir, "indexes", "other-1", "other", "secret.txt")} {
		if _, err := os.Stat(filepath.Join(mine, p)); err != nil {
			t.Errorf("%s was deleted", p)
		}
	}
}
