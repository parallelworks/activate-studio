package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// sharedSnapshot is every entry under root: kind, mode, size, time and
// content.
func sharedSnapshot(root string) map[string]string {
	out := map[string]string{}
	filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
		if err != nil {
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

func snapshotChanges(a, b map[string]string) string {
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

var (
	digits = regexp.MustCompile(`[0-9]+`)
	uuids  = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
)

// TestCanaryChangesWithFolderPermissions: the canary bed, with a library
// of the deployment's beside the shared one. With the setting on and where
// it is not known, a person who administers nothing sends every POST, PUT,
// PATCH and DELETE route bodies naming the shared library every way review
// 3 lists, the other library, both, or none, with paths and lists of paths
// in it, and the same in the query. For each, a file of the shared library
// and a name not there are asked in turn: no answer holds the mark beyond
// what the request said, the two answers are the same, and the shared
// folder is as it was, by content and times, after every request.
func TestCanaryChangesWithFolderPermissions(t *testing.T) {
	s, a, _ := newCanaryBed(t)
	kbRoot := a.Cfg.KBRoot
	old := time.Now().Add(-48 * time.Hour)
	filepath.Walk(kbRoot, func(p string, _ os.FileInfo, _ error) error { os.Chtimes(p, old, old); return nil })
	before := sharedSnapshot(kbRoot)
	libs := []any{nil, "kb", "KB", " kb", "kb ", "\u00a0kb", "\ufeffkb", "kb/", "", "docs", []any{}, []any{"docs"}, []any{"docs", "kb"}, []any{"kb"}, "docs,kb", 7}
	ask := func(method, u string, body []byte) (int, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r := httptest.NewRequest(method, u, strings.NewReader(string(body))).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r = auth.WithUser(r, &auth.User{ID: "eve", Username: "eve"})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	var patterns []string
	for _, p := range muxPatterns(t, s.ported) {
		m, _, _ := strings.Cut(p, " ")
		if m == "POST" || m == "PUT" || m == "PATCH" || m == "DELETE" {
			patterns = append(patterns, p)
		}
	}
	sort.Strings(patterns)
	shows, tells, changes := map[string]int{}, map[string]int{}, map[string]int{}
	report := func(m map[string]int, key, format string, args ...any) {
		if m[key]++; m[key] <= 2 {
			t.Errorf(format, args...)
		}
	}
	asked := 0
	// Settings let everyone who signs in add to and edit the shared
	// library: while the folders decide, only administrators change it all
	// the same (mainlib.RuleOf).
	if err := a.Settings.Update(map[string]any{"mainLibraryAdders": "everyone", "mainLibraryEditors": "everyone"}); err != nil {
		t.Fatal(err)
	}
	for _, st := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		a.SetFolderState(st)
		for _, p := range patterns {
			for _, blank := range []bool{false, true} {
				method, path, _ := strings.Cut(p, " ")
				was, listed := foldergate.Routes[p]
				if blank {
					// The second line: with the route's entry blanked the first
					// line lets everything through, and what the route reaches
					// refuses the shared library itself.
					switch was.Target {
					case foldergate.LibParam, foldergate.Scope, foldergate.IDPath, foldergate.Location:
					default:
						continue
					}
					foldergate.Routes[p] = foldergate.Entry{}
				}
				restore := func() {
					if blank && listed {
						foldergate.Routes[p] = was
					}
				}
				for _, lib := range libs {
					for _, objects := range []bool{false, true} {
						var answers [2]string
						for i, leaf := range []string{"inner.md", "zqnothere.md"} {
							rel := canaryMark + "-dir/" + leaf
							u := strings.Replace(path, "{id}", "kb", 1)
							if s, ok := lib.(string); ok {
								u = strings.Replace(path, "{id}", url.PathEscape(s), 1)
							}
							u = samplePath(u)
							if s, ok := lib.(string); ok {
								u += "?library=" + url.QueryEscape(s) + "&path=" + url.QueryEscape(rel)
							} else {
								u += "?path=" + url.QueryEscape(rel)
							}
							var ps any = []any{rel}
							if objects {
								ps = []any{map[string]any{"path": rel}}
							}
							body := map[string]any{"path": rel, "paths": ps, "rel": rel, "file": rel, "dir": canaryMark + "-dir", "dest": "open",
								"source": "library:kb/" + rel, "destination": "library:docs", "location": "library:kb/" + rel, "name": "renamed.md",
								"content": "written", "text": "written", "add": []any{"seen"}, "remove": []any{"seen"}, "q": canaryMark, "query": canaryMark}
							if lib != nil {
								body["library"] = lib
								if !objects {
									body["libraries"] = lib
								}
							}
							raw, _ := json.Marshal(body)
							code, out := ask(method, u, raw)
							asked++
							label := fmt.Sprintf("%v %s%s library %s", st, p, map[bool]string{true: " (entry blanked)"}[blank], string(must(json.Marshal(lib))))
							// What the request said is not a leak when it comes back.
							echo := strings.NewReplacer(rel, "", url.QueryEscape(rel), "", canaryMark+"-dir", "", "library:kb/"+rel, "", url.PathEscape(rel), "", `"q":"`+canaryMark+`"`, "", `"query":"`+canaryMark+`"`, "")
							if b := echo.Replace(out); strings.Contains(b, canaryMark) {
								j := strings.Index(b, canaryMark)
								report(shows, p, "%s shows the mark: ...%s (%d)", label, b[max(0, j-100):min(len(b), j+40)], code)
							}
							answers[i] = fmt.Sprintf("%d %s", code, digits.ReplaceAllString(uuids.ReplaceAllString(strings.ReplaceAll(out, leaf, "LEAF"), "ID"), "0"))
							if now := sharedSnapshot(kbRoot); len(now) != len(before) || snapshotChanges(before, now) != "" {
								report(changes, p, "%s changed the shared folder: %s", label, snapshotChanges(before, now))
								before = now
							}
						}
						if answers[0] != answers[1] {
							report(tells, p, "%v %s%s library %s tells a file of the shared library from a name not there: %.200s | %.200s", st, p, map[bool]string{true: " (entry blanked)"}[blank], string(must(json.Marshal(lib))), answers[0], answers[1])
						}
					}
				}
				restore()
			}
		}
	}
	for _, m := range []map[string]int{shows, changes, tells} {
		for k, n := range m {
			if n > 2 {
				t.Errorf("%s: %d more", k, n-2)
			}
		}
	}
	if asked < 5000 {
		t.Errorf("only %d requests", asked)
	}
	t.Logf("%d requests over %d routes", asked, len(patterns))
}

func must(b []byte, _ error) []byte { return b }
