package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// onLabIndex is vtEngine with a GUFI index over ssh on another computer
// (me@lab-index, port 2222, a name of ~/.ssh/config that ssh reaches as
// me@192.0.2.7), connected as it is, whose ssh runs here; refuse
// is the shared connection ended, and the next sign-in refused as ssh
// refuses it with no key loaded, an agent gone or a ticket run out.
func onLabIndex(t *testing.T) (e *Engine, idx string, refuse func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("folder modes do not hold for root")
	}
	e = vtEngine(t)
	dir := filepath.Dir(e.IndexBase)
	src := filepath.Join(dir, "lab", "src")
	for _, f := range []string{"open/lynx-open.md", "shut/lynx-shut.md"} {
		write(t, filepath.Join(src, f), 10)
	}
	out := filepath.Join(dir, "lab", "idx")
	os.MkdirAll(out, 0o755)
	if b, err := exec.Command(filepath.Join(realGufi, "gufi_dir2index"), src, out).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	idx = filepath.Join(out, "src")
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(e.IndexBase, "users", hex.EncodeToString(h[:])[:16])
	b, _ := json.Marshal([]any{map[string]any{"id": "u-lab", "label": "Lab index", "transport": "ssh", "site": "me@lab-index", "destination": "me@lab-index", "port": 2222,
		"existing": true, "resource": "", "sourceDir": "", "sourceRoot": nil, "indexRoot": idx, "gufiBin": realGufi, "state": "ready",
		"run": nil, "error": nil, "builtAt": nil, "directories": 3, "files": 2, "scheduler": nil}})
	if err := os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	e.Reg = libraries.New(libraries.Options{KBRoot: e.KBRoot, IndexBase: e.IndexBase, GufiIndex: e.GufiIndex, GufiBin: realGufi, Getenv: e.Getenv, SSHSite: remote.SSHSite, Runner: e.Local,
		ReachedLabel: func(string) string { return "me@192.0.2.7" }})
	refused := &atomic.Bool{}
	use := func() {
		pool := remote.New(remote.Options{Getenv: e.Getenv, IndexBase: e.IndexBase, Spawn: func(site, key, command string) *exec.Cmd {
			if refused.Load() {
				return exec.Command("sh", "-c", `echo "me@lab-index: Permission denied (publickey,gssapi-with-mic)." >&2; exit 255`)
			}
			return exec.Command("bash", "-c", command)
		}})
		t.Cleanup(pool.Close)
		e.Pool, e.Remote = pool, &remote.Runners{Pool: pool}
	}
	use()
	e.SearchEngine = func() string { return "parallel" }
	return e, idx, func() { refused.Store(true); use() }
}

func labSearch(t *testing.T, e *Engine, q string) ([]string, []libraries.Omission) {
	t.Helper()
	libs, _, err := e.Reg.Scope(context.Background(), []string{"u-lab"}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 1 {
		t.Fatalf("scope %v %v", libs, err)
	}
	om := &libraries.Omissions{}
	var got []string
	for _, h := range e.SearchScope(context.Background(), libs, q, 10, ScopeOpts{Omitted: om}) {
		got = append(got, h.Path)
	}
	slices.Sort(got)
	return got, om.Items()
}

// A library on another computer: what was refused there is said of that
// computer, never of this one (macOS's Files and Folders, say). A folder
// of its index that the account there may not open is left out, the rest
// searched, and the library named as searched in part; ssh refusing the
// sign-in names the host and how to see why.
func TestALibraryOverSSHSaysWhatItsHostRefused(t *testing.T) {
	e, idx, refuse := onLabIndex(t)

	got, om := labSearch(t, e, "lynx")
	if !slices.Equal(got, []string{"open/lynx-open.md", "shut/lynx-shut.md"}) || len(om) != 0 {
		t.Fatalf("all readable: %q %+v", got, om)
	}

	shut := filepath.Join(idx, "shut")
	os.Chmod(shut, 0)
	t.Cleanup(func() { os.Chmod(shut, 0o755) })
	got, om = labSearch(t, e, "lynx")
	if !slices.Equal(got, []string{"open/lynx-open.md"}) {
		t.Fatalf("a folder shut: %q", got)
	}
	if len(om) != 1 || !om[0].Partial || om[0].Reason != "the account on me@lab-index:2222 may not open a folder of its index, such as shut; the rest was searched" {
		t.Fatalf("a folder shut: %+v", om)
	}

	os.Chmod(shut, 0o755)
	os.Chmod(idx, 0)
	t.Cleanup(func() { os.Chmod(idx, 0o755) })
	got, om = labSearch(t, e, "lynx")
	if len(got) != 0 || len(om) != 1 || om[0].Partial || om[0].Reason != "the account on me@lab-index:2222 may not open its index" {
		t.Fatalf("the index shut: %q %+v", got, om)
	}
	os.Chmod(idx, 0o755)

	refuse()
	got, om = labSearch(t, e, "lynx")
	want := "me@lab-index:2222 refused the sign-in over ssh: press Check on Lab index's card in Settings, Indexing, Libraries, or run ssh -p 2222 me@lab-index in a terminal to see why"
	if len(got) != 0 || len(om) != 1 || om[0].Reason != want {
		t.Fatalf("sign-in refused: %q %+v", got, om)
	}
	for _, o := range om {
		if strings.Contains(o.Reason, "macOS") || strings.Contains(o.Reason, "permission denied reading") {
			t.Fatalf("said of this computer: %q", o.Reason)
		}
	}
}
