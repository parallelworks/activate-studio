package chat

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// sharedText is in every file of the shared library in the tool canary.
const sharedText = "ZQSHAREDTEXT"

// folderSnapshot is every entry under root: its kind, mode, size, time
// and content.
func folderSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
		if err != nil {
			out[p] = "error " + err.Error()
			return nil
		}
		line := fmt.Sprintf("%v %d %d", st.Mode(), st.Size(), st.ModTime().UnixNano())
		if st.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			line += fmt.Sprintf(" %x", sha256.Sum256(b))
		}
		out[p] = line
		return nil
	})
	return out
}

// TestToolCanaryWithFolderPermissions: a Studio with sign-in, the shared
// library and a library of the deployment's (Desktop, with files of its
// own), and in half the runs a library of the person's own. With the
// setting on and where it is not known, a person who administers nothing
// calls every tool that reaches a library, and prepares every one that
// asks first, with the chat's scope on Desktop, on nothing, or on no
// library at all (a closed chat's, leftout.go), the library named every
// way review 3 lists or not at all, and a path that names Desktop or no
// library. For each, a file of the shared library and a name
// that is not there are asked in turn: the answers are the same, none
// holds the shared library's text, and the shared folder is as it was,
// by content and times.
func TestToolCanaryWithFolderPermissions(t *testing.T) {
	for _, own := range []bool{false, true} {
		t.Run(map[bool]string{false: "no library of their own", true: "a library of their own"}[own], func(t *testing.T) {
			toolCanary(t, own)
		})
	}
}

func toolCanary(t *testing.T, own bool) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	for _, f := range []string{"shut/zqreal.md", "shut/workflow.yaml", "zqreal.md", "open/a.md", "desktop/zqreal.md"} {
		p := filepath.Join(kb, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("# "+sharedText+"\n"+sharedText+"\n"), 0o644)
	}
	// Times well in the past, so a write in the same second shows.
	old := time.Now().Add(-48 * time.Hour)
	filepath.Walk(kb, func(p string, _ os.FileInfo, _ error) error { os.Chtimes(p, old, old); return nil })
	src := filepath.Join(dir, "src", "desktop")
	os.MkdirAll(filepath.Join(src, "shut"), 0o755)
	os.WriteFile(filepath.Join(src, "mine.md"), []byte("mine"), 0o644)
	ix := filepath.Join(dir, "idx", "desktop")
	os.MkdirAll(ix, 0o755)
	os.WriteFile(filepath.Join(ix, "db.db"), nil, 0o644)
	defs, _ := json.Marshal([]map[string]any{{"id": "desktop", "label": "Desktop", "indexRoot": ix, "sourceRoot": src}})
	env := map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "PW_USER": "boss", "HOME": dir, "INDEX_BASE": filepath.Join(dir, "ix"),
		"KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "GUFI_BIN": filepath.Join(dir, "no-gufi"), "PW_CLI": filepath.Join(dir, "no-pw"),
		"STUDIO_LIBRARIES": string(defs), "STUDIO_NODE": "off"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	if own {
		space := &spaceFake{files: map[string]string{"space-ada:mine.md": "mine"}, dirs: map[string]bool{"space-ada:shut": true}, libs: []kbpkg.Library{
			{ID: kbpkg.PrimaryID, Label: "Shared library", Writable: true, Primary: true},
			{ID: "desktop", Label: "Desktop", SourceRoot: src, Writable: true},
			{ID: "space-ada", Label: "My library", Space: true, Writable: true},
		}}
		prevR, prevS := kbpkg.LibraryResolver, kbpkg.SpaceFiles
		kbpkg.LibraryResolver, kbpkg.SpaceFiles = space, space
		t.Cleanup(func() { kbpkg.LibraryResolver, kbpkg.SpaceFiles = prevR, prevS })
	}
	req := func() *http.Request {
		return auth.WithUser(httptest.NewRequest("POST", "/api/chat/stream", nil), &auth.User{ID: "ada", Username: "ada"})
	}
	var names []string
	for n, e := range foldergate.Tools {
		if _, ok := goExecutors[n]; ok && e.Reach != foldergate.None {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	libs := []any{nil, "desktop", "Desktop", "kb", "KB", " kb", "kb ", "\tkb", "\u00a0kb", "\ufeffkb", "", []any{}, []any{"desktop", "kb"}, []any{"kb", "desktop"}, "desktop,kb", 7}
	// The chat's scope: none named, Desktop, and a chat closed to the
	// shared library with no other library left (leftout.go).
	scopes := [][]string{nil, {"desktop"}, {noLibrary}}
	before := folderSnapshot(t, kb)
	tells, shows, changed := map[string]int{}, map[string]int{}, map[string]int{}
	report := func(m map[string]int, key, format string, args ...any) {
		if m[key]++; m[key] <= 2 {
			t.Errorf(format, args...)
		}
	}
	calls := 0
	for _, st := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		a.SetFolderState(st)
		for _, n := range names {
			for _, lib := range libs {
				for _, scope := range scopes {
					for _, pre := range []string{"", "desktop/", "Desktop/"} {
						var answers [2]string
						for i, leaf := range []string{"zqreal.md", "zqfake.md"} {
							p := pre + "shut/" + leaf
							args := map[string]any{"path": p, "paths": []any{p}, "dir": pre + "shut", "folder": pre + "shut", "source": p, "dest": "open",
								"query": sharedText, "name": "renamed.md", "content": "written", "find": "ZQ", "replace": "x", "edits": []any{map[string]any{"find": "ZQ", "replace": "x"}},
								"add": "seen", "tags": []any{"seen"}, "location": "library:desktop", "file": p}
							if lib != nil {
								args["library"] = lib
							}
							b, _ := json.Marshal(args)
							ctx := ToolCtx{Library: scope}
							o, _ := m.executeInGo(req(), n, string(b), ctx)
							said := ""
							if o != nil {
								said = o.Result
							}
							if asksFirst(n) {
								if prep, err := (goTools{m: m}).Prepare(req(), n, string(b), ""); err == nil && prep != nil {
									pb, _ := json.Marshal(prep)
									said += " | prepared: " + string(pb)
								}
							}
							calls++
							label := fmt.Sprintf("%v %s library %s scope %v path %q", st, n, strconvQuote(lib), scope, p)
							if x := strings.ReplaceAll(strings.ReplaceAll(said, `"`+sharedText+`"`, ""), `\"`+sharedText+`\"`, ""); strings.Contains(x, sharedText) {
								report(shows, n, "%s shows the shared library's text: %.300s", label, said)
							}
							answers[i] = strings.ReplaceAll(said, leaf, "LEAF")
							if now := folderSnapshot(t, kb); !sameSnapshot(before, now) {
								report(changed, n, "%s changed the shared folder: %s", label, snapshotDiff(before, now))
								// Put it back, so each call is judged alone.
								os.RemoveAll(kb)
								for _, f := range []string{"shut/zqreal.md", "shut/workflow.yaml", "zqreal.md", "open/a.md", "desktop/zqreal.md"} {
									q := filepath.Join(kb, f)
									os.MkdirAll(filepath.Dir(q), 0o755)
									os.WriteFile(q, []byte("# "+sharedText+"\n"+sharedText+"\n"), 0o644)
								}
								filepath.Walk(kb, func(p string, _ os.FileInfo, _ error) error { os.Chtimes(p, old, old); return nil })
								before = folderSnapshot(t, kb)
							}
						}
						if answers[0] != answers[1] {
							report(tells, n, "%v %s library %s scope %v pre %q tells a file of the shared library from a name not there: %.250s | %.250s",
								st, n, strconvQuote(lib), scope, pre, answers[0], answers[1])
						}
					}
				}
			}
		}
	}
	for _, m := range []map[string]int{shows, changed, tells} {
		for n, c := range m {
			if c > 2 {
				t.Errorf("%s: %d more", n, c-2)
			}
		}
	}
	if calls < 5000 {
		t.Errorf("only %d calls", calls)
	}
	t.Logf("%d calls, %d tools", calls, len(names))
}

func strconvQuote(v any) string { b, _ := json.Marshal(v); return string(b) }

func sameSnapshot(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func snapshotDiff(a, b map[string]string) string {
	var out []string
	for k, v := range a {
		if w, ok := b[k]; !ok {
			out = append(out, "gone "+k)
		} else if w != v {
			out = append(out, "changed "+k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, "new "+k)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
