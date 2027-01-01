//go:build !windows

package userlibs

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The index tree is the person's alone in an index folder they opened
// themselves, whatever the mode of the folder indexed, and stays so when it
// is built again.
func TestAnIndexTreeIsThePersonsAlone(t *testing.T) {
	needGufi(t)
	if os.Geteuid() == 0 {
		t.Skip("run by root, an index keeps the owners and modes of its source")
	}
	h, homes := buildHarness(t)
	home := homes["cluster-a"]
	work, idx := filepath.Join(home, "open-work"), filepath.Join(h.dir, "open-index")
	write(t, filepath.Join(work, "sub", "a.txt"), "x\n")
	for _, d := range []string{work, filepath.Join(work, "sub")} {
		os.Chmod(d, 0o755)
	}
	os.Mkdir(idx, 0o755)
	os.Chmod(idx, 0o755)
	id := h.addBuilt(map[string]any{"sourceRoot": work, "depth": "names", "indexRoot": idx})
	closed := func(when string) {
		t.Helper()
		eq(t, perm(t, filepath.Join(idx, "open-work")), os.FileMode(0o700), "the tree, "+when)
		eq(t, perm(t, filepath.Join(idx, "open-work", "sub", "db.db")), os.FileMode(0o600), "a database, "+when)
	}
	closed("built")
	write(t, filepath.Join(work, "sub", "b.txt"), "y\n")
	if r := h.do(http.MethodPost, "/api/user-libraries/"+id+"/refresh", map[string]any{}); r.Status != 200 {
		t.Fatalf("%v", r.Body)
	}
	if l := h.waitFor(id, "ready", "failed"); l["error"] != nil {
		t.Fatalf("%v", l)
	}
	closed("built again")
}

// Where the file system takes no chmod, the index is built all the same,
// and the build's log says that its top kept its mode.
func TestAnIndexIsBuiltWhereChmodIsRefused(t *testing.T) {
	needGufi(t)
	if os.Geteuid() == 0 {
		t.Skip("run by root, an index keeps the owners and modes of its source")
	}
	h, homes := buildHarness(t)
	home := homes["cluster-a"]
	real, err := exec.LookPath("chmod")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(h.dir, "nochmod")
	write(t, filepath.Join(bin, "chmod"), "#!/bin/sh\ncase \"$1 $2\" in \"go-rwx \"*/.build/*) echo 'chmod: Operation not permitted' >&2; exit 1 ;; esac\nexec "+real+" \"$@\"\n")
	os.Chmod(filepath.Join(bin, "chmod"), 0o755)
	h.path["cluster-a"] = bin
	work, idx := filepath.Join(home, "open-work"), filepath.Join(h.dir, "open-index")
	write(t, filepath.Join(work, "a.txt"), "x\n")
	os.Chmod(work, 0o755)
	os.Mkdir(idx, 0o755)
	h.addBuilt(map[string]any{"sourceRoot": work, "depth": "names", "indexRoot": idx})
	eq(t, perm(t, filepath.Join(idx, "open-work")), os.FileMode(0o755), "chmod was refused")
	logs, _ := filepath.Glob(filepath.Join(home, ownDir, "builds", "*", "log"))
	said := ""
	for _, l := range logs {
		b, _ := os.ReadFile(l)
		said += string(b)
	}
	if !strings.Contains(said, "could not be closed to other accounts") {
		t.Errorf("the log does not say so: %q", said)
	}
}
