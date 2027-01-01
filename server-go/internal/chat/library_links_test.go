package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// No tool of the assistant reads, lists, writes or deletes by way of a link
// out of the library, whatever argument names it.
func TestNoToolGoesThroughALinkOutOfTheLibrary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("makes symbolic links")
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	kb, out, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "outside"), filepath.Join(dir, "ix")
	put := func(p, s string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(out, "far.md"), "marlinquartz far\n")
	put(filepath.Join(out, "sub", "deepname.md"), "marlinquartz deep\n")
	put(filepath.Join(out, "far.csv"), "a,b\nmarlinquartz,1\n")
	put(filepath.Join(ix, "user-credentials.json"), `{"k":"heronvault"}`)
	// Some of the tools change the library: it is made anew for each call.
	fresh := func() {
		t.Helper()
		os.RemoveAll(kb)
		put(filepath.Join(kb, "docs", "own.md"), "plainotter\n")
		for name, to := range map[string]string{"far.md": filepath.Join(out, "far.md"), "far.csv": filepath.Join(out, "far.csv"), "away": out, "vault.json": filepath.Join(ix, "user-credentials.json"), "state": ix} {
			if err := os.Symlink(to, filepath.Join(kb, "docs", name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	fresh()
	env := map[string]string{"INDEX_BASE": ix, "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "GUFI_BIN": filepath.Join(dir, "no-gufi"),
		"AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "PW_USER": "boss", "HOME": filepath.Join(dir, "home"), "PW_CLI": filepath.Join(dir, "no-pw"), "PATH": "/usr/bin:/bin"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	t.Cleanup(reach.Reset)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	seen := func() string {
		var b strings.Builder
		filepath.Walk(out, func(p string, st os.FileInfo, err error) error {
			if err == nil {
				c, _ := os.ReadFile(p)
				fmt.Fprintln(&b, p, st.Mode(), st.Size(), string(c))
			}
			return nil
		})
		return b.String()
	}
	before := seen()
	var names []string
	for n := range goExecutors {
		names = append(names, n)
	}
	slices.Sort(names)
	var opened []string
	for _, n := range names {
		for _, p := range []string{"docs/far.md", "docs/far.csv", "docs/away", "docs/away/far.md", "docs/away/sub", "docs/away/new.md", "docs/vault.json", "docs/state/user-credentials.json", "docs/own.md", "docs", "docs/"} {
			fresh()
			q := "marlinquartz"
			if p == "docs/own.md" || p == "docs" {
				q = "plainotter"
			}
			args := map[string]any{"path": p, "paths": []any{p}, "folder": p, "subtree": p, "file": p, "doc": p, "command": "pwd", "dest": "docs/away", "query": q, "text": "marlinquartz",
				"match": "marlinquartz", "content": "written", "edits": []any{map[string]any{"find": "a", "replace": "b"}}, "tags": []any{"seen"}, "also": []any{}, "limit": 20.0}
			if n == "search_kb" {
				args = map[string]any{"query": q}
			}
			if n == "rename_kb_file" || n == "move_kb_files" {
				args["name"] = "renamed.md"
			}
			if strings.HasPrefix(p, "docs/own") || p == "docs" {
				args["dest"] = "docs/away"
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			r := auth.WithUser(httptest.NewRequest("POST", "/", nil).WithContext(ctx), &auth.User{ID: "boss", Username: "boss"})
			res, err := goExecutors[n](Default, r, args, ToolCtx{})
			cancel()
			b, _ := json.Marshal(res)
			said := string(b)
			if err != nil {
				said += err.Error()
			}
			// The question itself is given back by some.
			said = strings.ReplaceAll(strings.ReplaceAll(said, `"marlinquartz"`, ""), `\"marlinquartz\"`, "")
			for _, s := range []string{"marlinquartz far", "marlinquartz deep", "marlinquartz,1", "marlinquartz | 1", "heronvault", "deepname"} {
				if strings.Contains(said, s) {
					t.Errorf("%s of %s gave %q: %.300s", n, p, s, said)
				}
			}
			if strings.Contains(said, "plainotter") || n == "search_kb" && strings.Contains(said, "docs/own.md") {
				opened = append(opened, n+" "+p)
			}
			if n == "search_kb" && q == "marlinquartz" && !strings.Contains(said, "0 hits") {
				t.Errorf("search_kb in %s found a file outside: %.300s", p, said)
			}
			if now := seen(); now != before {
				t.Errorf("%s of %s changed the folder outside: %.300s\n%s", n, p, said, now)
				before = now
			}
		}
	}
	for _, want := range []string{"read_kb_file docs/own.md", "read_original docs/own.md", "search_kb docs"} {
		if !slices.Contains(opened, want) {
			t.Errorf("%s did not open the library's own file: %v", want, opened)
		}
	}
}
