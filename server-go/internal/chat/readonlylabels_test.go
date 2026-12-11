package chat

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// Labels on a library whose files the Studio does not write: kept by the
// Studio per library, inherited from its folders, shown in the tree,
// compiled into Query's SQL for that library alone, and dropped when the
// file is gone. With All libraries, a path reaches its own library.
func TestLabelsOnAReadOnlyLibrary(t *testing.T) {
	dir, srv, _ := labelTestServer(t)
	other := filepath.Join(dir, "other")
	jsonOf := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	tagsOf := func(lib, rel string) map[string]any {
		return get(t, srv.URL+"/api/kb/tags?library="+lib+"&path="+url.QueryEscape(rel))
	}

	before, _ := os.Stat(filepath.Join(other, "sub", "beta.md"))
	code, out, _ := send(t, "POST", srv.URL+"/api/kb/tags?library=other", `{"paths":["sub/beta.md"],"add":["Review"]}`)
	if code != 200 || jsonOf(out["updated"]) != `{"sub/beta.md":["review"]}` || out["stored"] != "studio" {
		t.Fatalf("label a file: %d %v", code, out)
	}
	if after, _ := os.Stat(filepath.Join(other, "sub", "beta.md")); !after.ModTime().Equal(before.ModTime()) {
		t.Error("the file was touched")
	}
	if _, err := os.Stat(filepath.Join(dir, "ix", "libraries", "other", "labels.json")); err != nil {
		t.Errorf("not kept by the Studio: %v", err)
	}
	// A folder's label is inherited below it.
	if code, _, _ := send(t, "POST", srv.URL+"/api/kb/tags?library=other", `{"paths":["sub"],"add":["finance"]}`); code != 200 {
		t.Fatalf("label a folder: %d", code)
	}
	if got := tagsOf("other", "sub/beta.md"); jsonOf(got) != `{"inherited":["finance"],"own":["review"],"stored":"studio"}` {
		t.Errorf("tags %s", jsonOf(got))
	}
	// Removing one leaves the rest.
	send(t, "POST", srv.URL+"/api/kb/tags?library=other", `{"paths":["sub/beta.md"],"remove":["review"]}`)
	if got := tagsOf("other", "sub/beta.md"); jsonOf(got["own"]) != `[]` || jsonOf(got["inherited"]) != `["finance"]` {
		t.Errorf("after removing: %s", jsonOf(got))
	}
	send(t, "POST", srv.URL+"/api/kb/tags?library=other", `{"paths":["sub/beta.md"],"add":["review"]}`)

	// A path that is not in the library is refused, and none with a dot segment.
	if code, _, _ := send(t, "POST", srv.URL+"/api/kb/tags?library=other", `{"paths":["nope.md"],"add":["x"]}`); code != 404 {
		t.Errorf("a path not in the library: %d", code)
	}
	if code, _, _ := send(t, "POST", srv.URL+"/api/kb/tags?library=other", `{"paths":["../escape"],"add":["x"]}`); code != 400 {
		t.Errorf("a dot segment: %d", code)
	}

	// With All libraries the combined paths reach their own library, and one
	// request may span two.
	code, out, _ = send(t, "POST", srv.URL+"/api/kb/tags?library=all", `{"paths":["other/alpha.md"],"add":["start-here"]}`)
	if code != 200 || jsonOf(out["updated"]) != `{"other/alpha.md":["start-here"]}` {
		t.Errorf("all: %d %v", code, out)
	}
	if got := tagsOf("all", "other/alpha.md"); jsonOf(got["own"]) != `["start-here"]` {
		t.Errorf("all, read back: %s", jsonOf(got))
	}
	code, out, _ = send(t, "POST", srv.URL+"/api/kb/tags?library=all", `{"paths":["other/sub/beta.md","kb/main.md"],"add":["shared"]}`)
	var keys []string
	for k := range out["updated"].(map[string]any) {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if code != 200 || !slices.Equal(keys, []string{"kb/main.md", "other/sub/beta.md"}) || out["stored"] != "studio" {
		t.Errorf("two libraries: %d %v", code, out)
	}

	// The tree shows the kept labels.
	tree := get(t, srv.URL+"/api/kb/tree?library=other&path=sub")
	found := false
	for _, e := range tree["entries"].([]any) {
		if m := e.(map[string]any); m["path"] == "sub/beta.md" {
			found = true
			if tags := jsonOf(m["tags"]); !strings.Contains(tags, `"review"`) {
				t.Errorf("tree tags %s", tags)
			}
		}
	}
	if !found {
		t.Errorf("tree %v", tree)
	}

	// Query compiles the kept labels into its SQL for that library, and not the main library's.
	otherIndex, _ := filepath.Abs(filepath.Join(dir, "other-index"))
	// The index root as the planner names it, whichever way a symlinked
	// temporary folder resolves.
	const indexed = "other-index/sub/"
	sqlE := func(body string) string {
		t.Helper()
		code, out, _ := send(t, "POST", srv.URL+"/api/query/sql", body)
		if code != 200 {
			t.Fatalf("%s: %d %v", body, code, out)
		}
		for _, s := range out["stages"].([]any) {
			if m := s.(map[string]any); m["flag"] == "-E" {
				return m["sql"].(string)
			}
		}
		return ""
	}
	const label = `{"source":"files","filters":[{"field":"label","op":"eq","value":"%s"}],"groupBy":"none","sort":"size","dir":"desc","limit":10}`
	builder := func(v string) string { return strings.Replace(label, "%s", v, 1) }
	if e := sqlE(`{"builder":` + builder("review") + `,"library":"other"}`); !strings.Contains(e, indexed+"beta.md')") {
		t.Errorf("a file label: %s", e)
	}
	if e := sqlE(`{"builder":` + builder("finance") + `,"library":"other"}`); !strings.Contains(e, indexed+"%'") {
		t.Errorf("a folder label: %s", e)
	}
	if e := sqlE(`{"builder":` + builder("review") + `}`); strings.Contains(e, "other-index") {
		t.Errorf("the main library's query names the other's labels: %s", e)
	}
	// Under match "any" the label condition is one group of its own, OR'd with the others.
	anyOf := `{"builder":{"source":"files","match":"any","groupBy":"none","sort":"size","dir":"desc","limit":10,"filters":[{"field":"label","op":"eq","value":"review"},{"field":"name","op":"eq","value":"alpha.md"}]},"library":"other"}`
	e := sqlE(anyOf)
	where := e[strings.Index(e, "WHERE ")+len("WHERE "):]
	groups := strings.SplitN(where, ") OR (vrpentries.name", 2)
	if len(groups) != 2 || !strings.HasPrefix(groups[0], "((EXISTS") || !strings.Contains(groups[0], indexed+"beta.md')") || !strings.HasPrefix(groups[1], " = 'alpha.md')") {
		t.Errorf("match any: %s", where)
	}

	// Labels of files that are gone are dropped, but not when the whole folder is missing.
	labels := &kbpkg.LibraryLabels{Roots: kbpkg.Roots{IndexBase: filepath.Join(dir, "ix")}}
	lib := kbpkg.Library{ID: "other", IndexRoot: otherIndex, SourceRoot: other}
	os.Remove(filepath.Join(other, "alpha.md"))
	if n := labels.Prune(lib, true); n != 1 {
		t.Errorf("pruned %d, want 1", n)
	}
	if got := labels.Of("other", "alpha.md"); len(got) != 0 {
		t.Errorf("a gone file keeps %v", got)
	}
	away := other + "-away"
	os.Rename(other, away)
	if n := labels.Prune(lib, true); n != 0 {
		t.Errorf("an unmounted folder pruned %d", n)
	}
	os.Rename(away, other)
	if got := labels.Of("other", "sub/beta.md"); !slices.Contains(got, "review") {
		t.Errorf("sub/beta.md keeps %v", got)
	}

	// With All libraries, Delete reaches the file in its own library; a read-only one is refused.
	os.WriteFile(filepath.Join(dir, "kb", "gone.md"), []byte("x\n"), 0o644)
	if code, out, _ := send(t, "DELETE", srv.URL+"/api/kb/file?library=all&path=kb/gone.md", ""); code >= 300 {
		t.Errorf("delete in the main library: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "kb", "gone.md")); err == nil {
		t.Error("kb/gone.md is still there")
	}
	code, out, _ = send(t, "DELETE", srv.URL+"/api/kb/file?library=all&path=other/sub/beta.md", "")
	if msg, _ := out["error"].(string); code != 403 || !strings.Contains(msg, "read only") {
		t.Errorf("delete in the read-only library: %d %v", code, out)
	}
	// An action that names All libraries where one is needed says so.
	code, out, _ = send(t, "POST", srv.URL+"/api/kb/rename?library=all", `{"path":"kb/main.md","name":"x.md"}`)
	if msg, _ := out["error"].(string); code != 400 || !strings.Contains(msg, "one library at a time") {
		t.Errorf("rename in All: %d %v", code, out)
	}

	// Removing the library removes its labels.
	if code, _, _ := send(t, "DELETE", srv.URL+"/api/libraries/other", ""); code != 200 {
		t.Fatalf("remove the library: %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "ix", "libraries", "other", "labels.json")); err == nil {
		t.Error("its labels file stays")
	}
}
