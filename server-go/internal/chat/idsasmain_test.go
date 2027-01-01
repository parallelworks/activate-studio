package chat

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/workflows"
)

// This file builds on the Studio as it was before the shared library could
// follow its folders' permissions, so the tools' answers are recorded there,
// at the commit in testdata/ids-as-main/BASE, with the routes' by one
// command:
//
//	sh scripts/record-ids-as-main.sh
//
// STUDIO_IDS_AS_MAIN=dump writes every answer to answers-full.txt.

var toolIDsAsMain = []any{nil, "desktop", "space-ada", "Shared library", "main", "kb", "KB", " kb ", "\u200bkb", "\ufeff", "kb\x00", "other\u200b", "DESKTOP", "", "nosuch"}
var toolScopesAsMain = [][]string{nil, {"desktop"}, {"kb"}, {"KB"}, {" kb"}, {""}, {"\u200b"}, {"kb\x00"}, {"kb", "desktop"}, {"nosuch"}}

var toolIDsStamp = regexp.MustCompile(`/tmp/[A-Za-z0-9_./-]*?ids-as-main[0-9]+|[0-9a-f]{8}-[0-9a-f-]{27}|20[0-9-]{8}[T ][0-9:.]+Z?|\b[0-9]+(\.[0-9]+)? ?(ms|s)\b|\(ref [a-z0-9]+\)`)

// TestToolLibraryIDsAnswerAsBefore: with the setting off, each of the
// assistant's tools that reads or changes a library (testdata/ids-as-main/
// tools.txt), called with each spelling above as its library, in the
// chat's scope, and before its paths, answers as the Studio before the
// setting did, and leaves the folders as it did.
func TestToolLibraryIDsAnswerAsBefore(t *testing.T) {
	if testing.Short() {
		t.Skip("long")
	}
	mode := os.Getenv("STUDIO_IDS_AS_MAIN")
	list, _ := os.ReadFile("testdata/ids-as-main/tools.txt")
	tools := strings.Fields(string(list))
	var full io.Writer = io.Discard
	if mode == "dump" {
		f, _ := os.Create("testdata/ids-as-main/answers-full.txt")
		defer f.Close()
		full = f
	}
	got := map[string]string{}
	var order []string
	note := func(key, line string) {
		fmt.Fprintln(full, line)
		if _, ok := got[key]; !ok {
			order = append(order, key)
		}
		h := sha256.Sum256([]byte(got[key] + "\n" + line))
		got[key] = hex.EncodeToString(h[:])
	}
	for _, who := range []string{"none", "ada", "boss"} {
		for _, own := range []bool{false, true} {
			dir, _ := os.MkdirTemp("", "ids-as-main")
			t.Cleanup(func() { os.RemoveAll(dir) })
			root := filepath.Join(dir, "kb")
			var defs []map[string]any
			for _, l := range []struct{ id, label string }{{"desktop", "Desktop"}, {"projects", "Projects"}} {
				ix := filepath.Join(dir, "idx", l.id)
				os.MkdirAll(ix, 0o755)
				os.WriteFile(filepath.Join(ix, "db.db"), nil, 0o644)
				defs = append(defs, map[string]any{"id": l.id, "label": l.label, "indexRoot": ix, "sourceRoot": filepath.Join(dir, "src", l.id)})
			}
			b, _ := json.Marshal(defs)
			env := map[string]string{"PW_GATEWAY_URL": "http://127.0.0.1:9/api/openai/v1", "PWSTAND_PLATFORM_URL": "http://127.0.0.1:9", "PW_USER": "boss", "HOME": dir,
				"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": root, "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "STUDIO_LIBRARIES": string(b), "PW_CLI": filepath.Join(dir, "no-pw")}
			if who != "none" {
				env["AUTH_JWKS_URL"] = "http://127.0.0.1:9/keys"
			}
			for k, v := range env {
				t.Setenv(k, v)
			}
			t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
			t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
			cfg, _ := config.Load(func(k string) string { return env[k] })
			a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
			mux := http.NewServeMux()
			kbpkg.Register(mux, a)
			Register(mux, a)
			// The workflow tools' schema, set here so no earlier test's
			// leaves the answers otherwise.
			workflows.Register(http.NewServeMux(), a, platform.Of(a))
			m := Default
			put := func() {
				for _, f := range []string{"shut/zqreal.md", "shut/workflow.yaml", "zqreal.md", "open/a.md", "desktop/shut/zqreal.md"} {
					p := filepath.Join(root, f)
					os.MkdirAll(filepath.Dir(p), 0o755)
					os.WriteFile(p, []byte("name: hello\nhello: 1\n"), 0o644)
				}
			}
			put()
			if _, err := os.Stat("/opt/gufi/bin/gufi_dir2index"); err == nil {
				os.MkdirAll(filepath.Dir(cfg.GufiIndex), 0o755)
				exec.Command("/opt/gufi/bin/gufi_dir2index", "-n", "1", root, filepath.Dir(cfg.GufiIndex)).Run()
			}
			pr, ps := kbpkg.LibraryResolver, kbpkg.SpaceFiles
			if own {
				space := &spaceFake{files: map[string]string{"space-ada:mine.md": "mine", "shared-bob:theirs.md": "theirs"}, dirs: map[string]bool{"space-ada:shut": true},
					libs: []kbpkg.Library{{ID: kbpkg.PrimaryID, Label: "Shared library", Writable: true, Primary: true}, {ID: "desktop", Label: "Desktop"},
						{ID: "space-ada", Label: "My library", Space: true, Writable: true}, {ID: "shared-bob", Label: "Bob's folder", Space: true, SharedFrom: "bob"}}}
				kbpkg.LibraryResolver, kbpkg.SpaceFiles = space, space
			}
			tree := func() string {
				var s []string
				filepath.WalkDir(root, func(p string, e os.DirEntry, _ error) error {
					if i, _ := os.Stat(p); i != nil {
						s = append(s, fmt.Sprint(strings.TrimPrefix(p, dir), i.Size()))
					}
					return nil
				})
				sort.Strings(s)
				return strings.Join(s, "\n")
			}
			before := tree()
			for _, name := range tools {
				key := fmt.Sprintf("%s own=%v %s", who, own, name)
				for _, lib := range toolIDsAsMain {
					for _, scope := range toolScopesAsMain {
						for _, pre := range []string{"", "KB/"} {
							p := pre + "shut/zqreal.md"
							args := map[string]any{"path": p, "paths": []any{p}, "dir": pre + "shut", "folder": pre + "shut", "source": p, "dest": pre + "open", "query": "hello",
								"target": p, "kind": "file", "name": "n.md", "find": "a", "replace": "b", "content": "x", "add": "l", "location": "library:desktop",
								"sql": "select name from entries", "canned": "largest", "workflow": "", "file": p, "ref": p}
							if lib != nil {
								args["library"] = lib
							}
							if name == "apply_labels" {
								args["paths"] = p
							}
							b, _ := json.Marshal(args)
							r := httptest.NewRequest("POST", "/", nil)
							if who != "none" {
								r = auth.WithUser(r, &auth.User{ID: who, Username: who})
							}
							s := toolCallAsMain(m, r, name, string(b), scope)
							if name == "query_corpus" {
								// Rows of equal size come in either order from
								// GUFI's parallel walk.
								i := strings.LastIndex(s, "|")
								rows := strings.Split(s[:i], "\n")
								sort.Strings(rows)
								s = strings.Join(rows, "\n") + s[i:]
							}
							ch := ""
							if x := tree(); x != before {
								ch = " CHANGED " + x
								os.RemoveAll(root)
								put()
								before = tree()
							}
							line := fmt.Sprintf("%s lib=%q scope=%q pre=%q ||%s %q", key, fmt.Sprint(lib), scope, pre, ch, toolIDsStamp.ReplaceAllString(strings.ReplaceAll(s, dir, "DIR"), "#"))
							note(key, line)
						}
					}
				}
			}
			kbpkg.LibraryResolver, kbpkg.SpaceFiles = pr, ps
		}
	}
	if mode == "record" {
		var b strings.Builder
		for _, k := range order {
			fmt.Fprintf(&b, "%s\t%s\n", k, got[k])
		}
		os.WriteFile("testdata/ids-as-main/answers.txt", []byte(b.String()), 0o644)
		t.Logf("recorded %d", len(order))
		return
	}
	f, err := os.Open("testdata/ids-as-main/answers.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "\t")
		want[k] = v
	}
	for _, k := range order {
		if want[k] == "" {
			t.Errorf("%s: no answer recorded before the setting; record them again with scripts/record-ids-as-main.sh", k)
		} else if want[k] != got[k] {
			t.Errorf("%s answers otherwise than the Studio before the setting: with the setting off, a tool given a library's id must find what it found there "+
				"(STUDIO_IDS_AS_MAIN=dump here and in the tree scripts/record-ids-as-main.sh makes shows how; that script records the answers again, at the commit in testdata/ids-as-main/BASE)", k)
		}
	}
	if len(want) != len(order) {
		t.Errorf("%d recorded, %d asked", len(want), len(order))
	}
}

func toolCallAsMain(m *Module, r *http.Request, name, args string, scope []string) (s string) {
	defer func() {
		if x := recover(); x != nil {
			s = fmt.Sprint("PANIC ", x)
		}
	}()
	o, _ := m.executeInGo(r, name, args, ToolCtx{Library: scope})
	if o == nil {
		return "nil"
	}
	j, _ := json.Marshal([]any{o.Files, o.Hits})
	return o.Summary + "|" + o.Result + "|" + string(j)
}
