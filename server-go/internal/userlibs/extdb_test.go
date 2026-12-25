package userlibs

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The GUFI common external database preview for libraries built on another
// system (extdb.go): a build there writes GUFI's format with the preview
// on, Write now converts one built before in place, and one converted
// stays so with the preview off. The system's GUFI must read the shards
// (--external-copy, fts5); these skip without one that does.

func extGufi(t *testing.T) string {
	t.Helper()
	bin := needGufi(t)
	if out, _ := exec.Command(filepath.Join(bin, "gufi_query"), "-h").CombinedOutput(); !strings.Contains(string(out), "external-copy") {
		t.Skip("this GUFI has no --external-copy")
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_sqlite3")); err != nil {
		t.Skip("no gufi_sqlite3")
	}
	return bin
}

// studioTables are the Studio's text and vector tables in each db.db of
// an index there, by folder.
func studioTables(t *testing.T, bin, root string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.Name() != "db.db" {
			return nil
		}
		b, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), p,
			"SELECT name FROM sqlite_master WHERE name IN ('words', 'gchunks', 'gvec', 'gvecmodel') ORDER BY name;").Output()
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if s := strings.Fields(string(b)); len(s) > 0 {
			rel, _ := filepath.Rel(root, filepath.Dir(p))
			out[rel] = s
		}
		return nil
	})
	return out
}

// shardsUnder are the ext shards of an index there.
func shardsUnder(root string) []string {
	var out []string
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && regexp.MustCompile(`^ext_(ur|gr|or|\d+_\d+)\.db$`).MatchString(info.Name()) {
			rel, _ := filepath.Rel(root, p)
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func (h *harness) def(id string) libraries.UserDef {
	h.t.Helper()
	for _, d := range h.m.Users.Load("single") {
		if d.ID == id {
			return d
		}
	}
	h.t.Fatalf("no %s", id)
	return libraries.UserDef{}
}

// writeNow is Write now in Feature previews for one of the viewer's
// libraries on another system.
func (h *harness) writeNow(id string) error {
	r := httptest.NewRequest("POST", "/api/extdb/"+id+"/write", nil)
	if h.user != nil {
		r = auth.WithUser(r, h.user)
	}
	return h.m.ConvertRemote(r, id)
}

func TestRemoteBuildInGUFIFormat(t *testing.T) {
	bin := extGufi(t)
	h, homes := buildHarness(t)
	box := homes["me@linux-box"]
	write(t, filepath.Join(box, "project", "notes", "kestrel.md"), "kestrel survey of the moor\n")
	preview := false
	h.m.ExtPreview = func() bool { return preview }

	// Off: the Studio's own format, as before.
	b := h.post("/api/user-libraries/ssh/build", map[string]any{"destination": "me@linux-box:2222", "sourceRoot": "~/project", "label": "Project", "depth": "text", "gufiBin": bin})
	if b.Status != 200 {
		t.Fatalf("%v", b.Body)
	}
	id := b.Body["id"].(string)
	got := h.waitFor(id)
	eq(t, []any{got["state"], got["fullText"]}, []any{"ready", true}, "built")
	root := got["indexRoot"].(string)
	if tabs := studioTables(t, bin, root); len(tabs["."]) == 0 || tabs["."][0] != "words" {
		t.Fatalf("the Studio's tables: %v", tabs)
	}
	if d := h.def(id); d.Ext != nil {
		t.Errorf("off: %+v", d.Ext)
	}
	if err := h.writeNow(id); err == nil || !strings.Contains(err.Error(), "Turn on") {
		t.Errorf("Write now with the preview off: %v", err)
	}
	ls := h.m.ExtRemotes(httptest.NewRequest("GET", "/api/extdb", nil))
	if len(ls) != 1 || ls[0].ID != id || ls[0].Host != "me@linux-box:2222" && ls[0].Host != "me@linux-box" || ls[0].Index != root || ls[0].Ext != nil {
		t.Errorf("listed %+v", ls)
	}

	// Write now: in place, from the tables, as an update.
	preview = true
	files := filepath.Join(box, "project", "notes", "kestrel.md")
	before, _ := os.Stat(files)
	if err := h.writeNow(id); err != nil {
		t.Fatal(err)
	}
	got = h.waitFor(id)
	eq(t, []any{got["state"], got["error"], got["files"]}, []any{"ready", nil, 4}, "written")
	d := h.def(id)
	if d.Ext == nil || d.Ext.Format != "ext" || !d.Ext.Converted || d.Ext.Files != 3 || d.Ext.Shards == 0 || d.Ext.Fsid == "" || d.Ext.Why != "" || d.Build.Convert {
		t.Fatalf("written: %+v %+v", d.Ext, d.Build)
	}
	if tabs := studioTables(t, bin, root); len(tabs) != 0 {
		t.Errorf("the Studio's tables are left: %v", tabs)
	}
	if s := shardsUnder(root); len(s) == 0 || s[0] != "ext_ur.db" {
		t.Errorf("shards %v", s)
	}
	dir := filepath.Join(filepath.Dir(root), ".extdb")
	eq(t, d.Ext.Dir, dir, "its folder there")
	for _, f := range []string{"extdb.json", extdb.ArtifactFile, "spread/ext"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("no %s there", f)
		}
	}
	if after, _ := os.Stat(files); !after.ModTime().Equal(before.ModTime()) {
		t.Error("a file was touched")
	}
	raw, _ := os.ReadFile(filepath.Join(filepath.Dir(root), ".studio-index.json"))
	mf, _ := jsonv.Decode(raw)
	eq(t, jsonv.Str(get(jsonv.Obj(get(jsonv.Obj(mf), "extdb")), "format")), "ext", "the manifest says so")
	ls = h.m.ExtRemotes(httptest.NewRequest("GET", "/api/extdb", nil))
	if len(ls) != 1 || ls[0].Ext == nil || ls[0].Ext.Format != "ext" || ls[0].Dir != dir {
		t.Errorf("listed %+v", ls)
	}
	if err := h.writeNow(id); err == nil || !strings.Contains(err.Error(), "already in GUFI's format") {
		t.Errorf("Write now again: %v", err)
	}

	// Off again: its next build still writes GUFI's format.
	preview = false
	write(t, filepath.Join(box, "project", "later.md"), "# later heron notes\n")
	if r := h.post("/api/user-libraries/"+id+"/refresh", nil); r.Status != 200 {
		t.Fatalf("%v", r.Body)
	}
	got = h.waitFor(id)
	eq(t, []any{got["state"], got["files"], got["builtDepth"]}, []any{"ready", 5, "text"}, "rebuilt")
	d = h.def(id)
	if d.Ext == nil || d.Ext.Format != "ext" || d.Ext.Files != 4 || d.Ext.Fsid == "" {
		t.Fatalf("rebuilt: %+v", d.Ext)
	}
	if tabs := studioTables(t, bin, root); len(tabs) != 0 {
		t.Errorf("rebuilt with the Studio's tables: %v", tabs)
	}
	if len(shardsUnder(root)) == 0 {
		t.Error("rebuilt without shards")
	}
	for _, g := range got["gaps"].([]any) {
		if strings.Contains(g.(string), "GUFI") {
			t.Errorf("gap %v", g)
		}
	}

	// On, a new library is written so by its first build.
	preview = true
	write(t, filepath.Join(box, "papers", "heron.txt"), "the heron colony nests by the river\n")
	nb := h.post("/api/user-libraries/ssh/build", map[string]any{"destination": "me@linux-box:2222", "sourceRoot": "~/papers", "label": "Papers", "depth": "text", "gufiBin": bin})
	if nb.Status != 200 {
		t.Fatalf("%v", nb.Body)
	}
	nid := nb.Body["id"].(string)
	got = h.waitFor(nid)
	eq(t, []any{got["state"], got["fullText"]}, []any{"ready", true}, "new built")
	if d := h.def(nid); d.Ext == nil || d.Ext.Format != "ext" || d.Ext.Files != 1 {
		t.Fatalf("new: %+v", d.Ext)
	}
	if tabs := studioTables(t, bin, got["indexRoot"].(string)); len(tabs) != 0 {
		t.Errorf("new with the Studio's tables: %v", tabs)
	}
}

// Where the system's gufi_query cannot read the shards, a build with the
// preview on keeps the Studio's format and says why in one line, as does
// Write now; the library stays searchable as it was.
func TestRemoteBuildKeepsTheStudiosFormatIfGUFICannot(t *testing.T) {
	bin := extGufi(t)
	h, homes := buildHarness(t)
	box := homes["me@linux-box"]
	old := filepath.Join(box, "oldgufi", "bin")
	for _, tool := range []string{"gufi_dir2index", "gufi_sqlite3"} {
		exe(t, filepath.Join(old, tool), "#!/bin/sh\nexec "+filepath.Join(bin, tool)+" \"$@\"\n")
	}
	exe(t, filepath.Join(old, "gufi_query"), "#!/bin/sh\nfor a; do [ \"$a\" = --external-copy ] && { echo \"gufi_query: unrecognized option '--external-copy'\" >&2; exit 1; }; done\nexec "+filepath.Join(bin, "gufi_query")+" \"$@\"\n")
	preview := true
	h.m.ExtPreview = func() bool { return preview }
	b := h.post("/api/user-libraries/ssh/build", map[string]any{"destination": "me@linux-box:2222", "sourceRoot": "~/project", "label": "Project", "depth": "text", "gufiBin": old})
	if b.Status != 200 {
		t.Fatalf("%v", b.Body)
	}
	id := b.Body["id"].(string)
	got := h.waitFor(id)
	eq(t, []any{got["state"], got["fullText"], got["error"]}, []any{"ready", true, nil}, "built")
	d := h.def(id)
	if d.Ext == nil || d.Ext.Format != "studio" || d.Ext.Converted || !strings.Contains(d.Ext.Why, "--external-copy") || strings.Contains(d.Ext.Why, "\n") {
		t.Fatalf("kept: %+v", d.Ext)
	}
	gaps := strings.Join(toStrings(got["gaps"]), "\n")
	match(t, gaps, `Kept in the Studio's format, not GUFI's: .*--external-copy`, "the build says why")
	root := got["indexRoot"].(string)
	if tabs := studioTables(t, bin, root); len(tabs["."]) == 0 {
		t.Errorf("the Studio's tables are gone: %v", tabs)
	}
	if s := shardsUnder(root); len(s) != 0 {
		t.Errorf("shards left: %v", s)
	}
	if err := h.writeNow(id); err != nil {
		t.Fatal(err)
	}
	got = h.waitFor(id)
	eq(t, []any{got["state"], got["error"]}, []any{"ready", nil}, "Write now leaves it ready")
	d = h.def(id)
	if d.Ext == nil || d.Ext.Format != "studio" || !strings.Contains(d.Ext.Why, "--external-copy") || d.Build.Convert {
		t.Fatalf("Write now kept: %+v %+v", d.Ext, d.Build)
	}
	if tabs := studioTables(t, bin, root); len(tabs["."]) == 0 {
		t.Errorf("Write now dropped the Studio's tables: %v", tabs)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
