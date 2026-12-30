package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// listingStudio is a Studio whose main library is an empty folder.
func listingStudio(t *testing.T) (*Module, string) {
	t.Helper()
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	env := map[string]string{"HOME": dir, "INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"),
		"GUFI_BIN": filepath.Join(dir, "no-gufi"), "PW_CLI": filepath.Join(dir, "no-pw"), "STUDIO_NODE": "off", "PW_API_KEY": "k", "AI_ENABLED": "1"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	prevR := kbpkg.LibraryResolver
	t.Cleanup(func() { kbpkg.LibraryResolver = prevR })
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	return m, kb
}

// list_kb_dir of a folder that is not in the library is a failed step that
// says so, as a file that is not there is; an empty folder that is there,
// and a library with nothing in it, list as empty.
func TestListingAFolderThatIsNotThereSaysSo(t *testing.T) {
	m, kb := listingStudio(t)
	os.MkdirAll(filepath.Join(kb, "reports", "empty"), 0o755)
	list := func(path string) *Outcome {
		t.Helper()
		args, _ := json.Marshal(map[string]any{"path": path})
		out, ok := m.executeInGo(httptest.NewRequest("POST", "/api/chat/stream", nil), "list_kb_dir", string(args), ToolCtx{})
		if !ok || out == nil {
			t.Fatalf("%q: not run", path)
		}
		return out
	}
	for _, p := range []string{"no/such/folder", "reports/2031", "/reports/2031/"} {
		o := list(p)
		if !o.Failed || !strings.Contains(o.Result, strings.Trim(p, "/")+" is not in ") || strings.Contains(o.Result, "(empty)") {
			t.Errorf("%q: %+v", p, o)
		}
	}
	if o := list("reports/empty"); o.Failed || o.Result != "(empty)" || o.Summary != "0 entries" {
		t.Errorf("an empty folder: %+v", o)
	}
	if o := list("reports"); o.Failed || o.Summary != "1 entries" {
		t.Errorf("a folder: %+v", o)
	}
	os.RemoveAll(filepath.Join(kb, "reports"))
	for _, p := range []string{"", "/", "."} {
		if o := list(p); o.Failed || o.Result != "(empty)" {
			t.Errorf("a library with nothing in it, %q: %+v", p, o)
		}
	}
}

// So is one in a library on another computer, in the words the Library's
// tree has for it (search.RemoteTree), by the host as it was added.
func TestListingAFolderThatIsNotThereElsewhereSaysSo(t *testing.T) {
	bin := corpusGufiBin(t)
	m, _ := listingStudio(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "lab")
	os.MkdirAll(filepath.Join(src, "reports", "empty"), 0o755)
	os.WriteFile(filepath.Join(src, "reports", "a.md"), []byte("A\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "idx"), 0o755)
	idx := indexTree(t, bin, src, filepath.Join(dir, "idx"))
	h := sha256.Sum256([]byte("single"))
	ix := filepath.Join(dir, "ix")
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	b, _ := json.Marshal([]any{map[string]any{"id": "u-lab", "label": "Lab", "transport": "ssh", "site": "ada@storage-lab1", "destination": "ada@storage-lab1", "existing": true,
		"resource": "", "sourceDir": "", "sourceRoot": nil, "indexRoot": idx, "gufiBin": bin, "state": "ready", "run": nil, "error": nil, "builtAt": nil, "directories": 3, "files": 1, "scheduler": nil}})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	getenv := func(string) string { return "" }
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: ix, Spawn: func(_, _, command string) *exec.Cmd { return exec.Command("bash", "-c", command) }})
	t.Cleanup(pool.Close)
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"), GufiBin: bin, Getenv: getenv, SSHSite: remote.SSHSite})
	m.Corpus = &Corpus{Reg: reg, Search: &search.Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, IndexBase: ix, KBRoot: filepath.Join(dir, "kb"), GufiBin: bin, Getenv: getenv,
		Pool: pool, Remote: &remote.Runners{Pool: pool}}}
	list := func(path string) *Outcome {
		args, _ := json.Marshal(map[string]any{"path": path, "library": "u-lab"})
		out, _ := m.executeInGo(httptest.NewRequest("POST", "/api/chat/stream", nil), "list_kb_dir", string(args), ToolCtx{})
		return out
	}
	if o := list("reports/2031"); !o.Failed || !strings.Contains(o.Result, "reports/2031 is not in its index on ada@storage-lab1") {
		t.Errorf("not there: %+v", o)
	}
	if o := list("reports/empty"); o.Failed || o.Result != "(empty)" {
		t.Errorf("an empty folder: %+v", o)
	}
	if o := list("reports"); o.Failed || o.Summary != "2 entries" {
		t.Errorf("a folder: %+v", o)
	}
}
