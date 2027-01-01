package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libapi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A library whose computer refused the sign-in over ssh: each tool that
// goes there says so as search_kb does, with the library named and what
// to do, not with ssh's bare line.
func TestARefusedSignInIsSaidAsTheSearchSaysIt(t *testing.T) {
	m, _ := listingStudio(t)
	dir := t.TempDir()
	h := sha256.Sum256([]byte("single"))
	ix := filepath.Join(dir, "ix")
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	b, _ := json.Marshal([]any{map[string]any{"id": "u-lab", "label": "Lab quotes", "transport": "ssh", "site": "ada@storage-lab1", "destination": "ada@storage-lab1", "existing": true,
		"resource": "", "sourceDir": "", "sourceRoot": nil, "indexRoot": "/home/ada/.gufi/lab", "gufiBin": "/opt/gufi/bin", "state": "ready", "run": nil, "error": nil, "builtAt": nil, "directories": 3, "files": 1, "scheduler": nil}})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	getenv := func(string) string { return "" }
	refuse := `echo "ada@storage-lab1: Permission denied (publickey)." >&2; exit 255`
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: ix, Spawn: func(_, _, _ string) *exec.Cmd { return exec.Command("bash", "-c", refuse) }})
	t.Cleanup(pool.Close)
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"), GufiBin: filepath.Join(dir, "no-gufi"), Getenv: getenv, SSHSite: remote.SSHSite})
	m.Corpus = &Corpus{Reg: reg, Search: &search.Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, IndexBase: ix, KBRoot: filepath.Join(dir, "kb"), GufiBin: filepath.Join(dir, "no-gufi"), Getenv: getenv,
		Pool: pool, Remote: &remote.Runners{Pool: pool}}}
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	for _, c := range []struct{ tool, args string }{
		{"list_kb_dir", `{"path":"","library":"u-lab"}`},
		{"list_kb_dir", `{"path":"reports","library":"Lab quotes"}`},
		{"read_kb_file", `{"path":"reports/seals.md","library":"u-lab"}`},
		{"show_in_viewer", `{"target":"reports/seals.md","library":"u-lab"}`},
	} {
		o, ok := m.executeInGo(r, c.tool, c.args, ToolCtx{})
		if !ok || o == nil {
			t.Fatalf("%s: not run", c.tool)
		}
		t.Logf("%s: %s", c.tool, o.Result)
		for _, want := range []string{"Lab quotes", "refused the sign-in over ssh", "press Check on Lab quotes' card"} {
			if !strings.Contains(o.Result, want) {
				t.Errorf("%s %s: %q does not say %q", c.tool, c.args, o.Result, want)
			}
		}
		if strings.Contains(o.Result, "ada@storage-lab1: Permission denied") {
			t.Errorf("%s: ssh's bare line: %q", c.tool, o.Result)
		}
	}
}

// An original that could not be opened on its library's computer, which
// refused the sign-in, is said the same way (read_original, and
// read_kb_file once the index has no text); a file that is not there, or a
// library on this computer, is said as before.
func TestAnOriginalOnARefusedComputerIsSaidAsTheSearchSaysIt(t *testing.T) {
	lab := libraries.Library{ID: "u-lab", Label: "Lab quotes", Site: "ada@storage-lab1"}
	refused := &libapi.OriginalUnreachable{Err: apierr.New(502, "reports/seals.md could not be opened. Tried only ada@storage-lab1: Permission denied (publickey)."),
		Attempts: []libapi.Attempt{{Where: "ada@storage-lab1", Error: "Permission denied (publickey)"}}}
	why, ok := originalReachSaid(lab, refused)
	if !ok || !strings.Contains(why, "storage-lab1 refused the sign-in over ssh") || !strings.Contains(why, "press Check on Lab quotes' card") {
		t.Errorf("refused: %q %v", why, ok)
	}
	missing := &libapi.OriginalUnreachable{Err: apierr.New(404, "x"), Attempts: []libapi.Attempt{{Where: "ada@storage-lab1", Error: "no such file", Missing: true}}}
	if why, ok := originalReachSaid(lab, missing); ok {
		t.Errorf("a file not there: %q", why)
	}
	if why, ok := reachSaid(libraries.Library{Label: "Here"}, "Permission denied (publickey)"); ok {
		t.Errorf("a library on this computer: %q", why)
	}
}
