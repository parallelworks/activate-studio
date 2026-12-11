package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// studioConfig is the config of a Studio with these variables and none of
// the developer's own.
func studioConfig(t *testing.T, vars map[string]string) config.Config {
	t.Helper()
	for _, k := range []string{"STUDIO_CONFIG_FILE", "STUDIO_DATA_DIR", "APP_NAME", "KB_LABEL", "PW_API_KEY", "OPENAI_API_KEY", "AUTH_JWKS_URL", "OIDC_ISSUER", "STUDIO_SECTIONS", "STUDIO_LIBRARIES"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	home := t.TempDir()
	all := map[string]string{"HOME": home, "GUFI_BIN": filepath.Join(home, "no-gufi"), "STUDIO_PROJECT_ROOT": home, "SWEEP_INTERVAL_SEC": "0"}
	for k, v := range vars {
		all[k] = v
	}
	for k, v := range all {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func studioServer(cfg config.Config) *Server { return New(cfg, slog.New(slog.DiscardHandler), nil) }

func callOn(t *testing.T, s *Server, method, u string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, u, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m
}

// librariesOf is GET /api/libraries by id.
func librariesOf(t *testing.T, s *Server) map[string]map[string]any {
	t.Helper()
	code, b := callOn(t, s, "GET", "/api/libraries", nil)
	if code != 200 {
		t.Fatalf("GET /api/libraries: %d %v", code, b)
	}
	out := map[string]map[string]any{}
	list, _ := b["libraries"].([]any)
	for i, l := range list {
		m := l.(map[string]any)
		if i == 0 && m["id"] != "kb" {
			t.Errorf("the main folder's library is not first: %v", m["id"])
		}
		id, _ := m["id"].(string)
		out[id] = m
	}
	return out
}

// Libraries beside the main folder: one the deployment pins with no files
// on this host, and indexes an administrator adds in Settings, each named
// on a request, with the main folder's library when none is named.
func TestLibrariesBesideTheMainFolder(t *testing.T) {
	kbDir, ix := t.TempDir(), t.TempDir()
	siteSrc := t.TempDir()
	siteIdx := filepath.Join(t.TempDir(), "Site Index")
	remoteIdx := t.TempDir()
	os.WriteFile(filepath.Join(siteSrc, "report.md"), []byte("# site report\n"), 0o644)
	os.Mkdir(filepath.Join(siteSrc, "notes"), 0o755)
	// A db.db at the root is what makes a tree look like a GUFI index to the
	// probe; no GUFI is needed for that.
	os.Mkdir(siteIdx, 0o755)
	os.WriteFile(filepath.Join(siteIdx, "db.db"), nil, 0o644)
	os.WriteFile(filepath.Join(remoteIdx, "db.db"), nil, 0o644)
	pinned, _ := json.Marshal([]map[string]string{{"id": "scratch", "label": "Scratch filesystem", "indexRoot": remoteIdx}})
	cfg := studioConfig(t, map[string]string{"KB_ROOT": kbDir, "INDEX_BASE": ix, "STUDIO_SECTIONS": "library,search,overview", "STUDIO_LIBRARIES": string(pinned)})
	s := studioServer(cfg)
	call := func(method, u string, body any) (int, map[string]any) { return callOn(t, s, method, u, body) }
	said := func(b map[string]any) string { return fmt.Sprint(b["error"], " ", b["message"]) }
	indexed := func(l map[string]any) bool {
		caps, _ := l["caps"].(map[string]any)
		return caps["index"] == true
	}
	entries := func(b map[string]any) []string {
		var out []string
		list, _ := b["entries"].([]any)
		for _, e := range list {
			name, _ := e.(map[string]any)["name"].(string)
			out = append(out, name)
		}
		return out
	}
	samePath := func(a any, b string) bool {
		s, ok := a.(string)
		if !ok {
			return false
		}
		x, _ := filepath.EvalSymlinks(s)
		y, _ := filepath.EvalSymlinks(b)
		return x == y
	}

	// The main folder's library is first and writable; the pinned one is read
	// only, with no files here.
	by := librariesOf(t, s)
	if kb := by["kb"]; kb == nil || kb["primary"] != true || kb["writable"] != true {
		t.Errorf("the main folder's library: %v", kb)
	}
	scratch := by["scratch"]
	if scratch == nil || scratch["writable"] != false || scratch["pinned"] != true || scratch["sourceRoot"] != nil || !indexed(scratch) {
		t.Errorf("the pinned library: %v", scratch)
	}

	// An unknown name is a 404.
	if code, b := call("GET", "/api/kb/tree?path=&library=nope", nil); code != 404 || !strings.Contains(said(b), "no library named nope") {
		t.Errorf("an unknown library: %d %v", code, b)
	}

	// An administrator adds an index by path, and it is probed.
	if code, _ := call("POST", "/api/libraries", map[string]any{"id": "site", "indexRoot": filepath.Join(ix, "does-not-exist")}); code != 400 {
		t.Errorf("a missing folder: %d", code)
	}
	if code, b := call("POST", "/api/libraries", map[string]any{"id": "site", "indexRoot": siteSrc}); code != 400 || !strings.Contains(said(b), "does not look like a GUFI index") {
		t.Errorf("a folder that is not an index: %d %v", code, b)
	}
	code, b := call("POST", "/api/libraries", map[string]any{"id": "Site", "label": "Site index", "indexRoot": siteIdx, "sourceRoot": siteSrc})
	lib, _ := b["library"].(map[string]any)
	if code != 200 || lib["id"] != "site" || lib["writable"] != false || lib["source"] != true || !indexed(lib) {
		t.Fatalf("adding the site index: %d %v", code, b)
	}
	// It is kept on disk: a Studio started again has it.
	if site := librariesOf(t, studioServer(cfg))["site"]; site == nil || !samePath(site["sourceRoot"], siteSrc) {
		t.Errorf("after a restart: %v", site)
	}
	if code, _ := call("POST", "/api/libraries", map[string]any{"id": "site", "indexRoot": siteIdx}); code != 409 {
		t.Errorf("the same id again: %d", code)
	}

	// Listing follows the library named on the request.
	if _, main := call("GET", "/api/kb/tree?path=", nil); slices.Contains(entries(main), "report.md") {
		t.Error("the site's file listed in the main folder")
	}
	code, tree := call("GET", "/api/kb/tree?path=&library=site", nil)
	names := entries(tree)
	slices.Sort(names)
	if code != 200 || !slices.Equal(names, []string{"notes", "report.md"}) {
		t.Errorf("the site's tree: %d %q", code, names)
	}
	if code, f := call("GET", "/api/kb/file?path=report.md&library=site", nil); code != 200 || f["content"] != "# site report\n" {
		t.Errorf("the site's file: %d %v", code, f)
	}

	// A library without files on this host can be described but not opened.
	if code, b := call("GET", "/api/kb/tree?path=&library=scratch", nil); code != 409 || !strings.Contains(said(b), "no files on this host") {
		t.Errorf("the pinned library's tree: %d %v", code, b)
	}

	// Every change is refused on a read-only library and allowed on the main one.
	for _, c := range []struct {
		method, url string
		body        any
	}{
		{"POST", "/api/kb/delete?library=site", map[string]any{"paths": []string{"report.md"}}},
		{"POST", "/api/kb/rename?library=site", map[string]any{"path": "report.md", "name": "x.md"}},
		{"POST", "/api/kb/move?library=site", map[string]any{"paths": []string{"report.md"}, "dest": "notes"}},
		{"DELETE", "/api/kb/file?path=report.md&library=site", nil},
		{"POST", "/api/kb/mkdir?library=site", map[string]any{"path": "new"}},
		{"POST", "/api/index/dir?library=site", map[string]any{"path": ""}},
	} {
		if code, b := call(c.method, c.url, c.body); code != 403 || !strings.Contains(said(b), "read only") {
			t.Errorf("%s %s: %d %v", c.method, c.url, code, b)
		}
	}
	if _, err := os.Stat(filepath.Join(siteSrc, "report.md")); err != nil {
		t.Error("the site's file was touched")
	}
	if code, _ := call("POST", "/api/kb/mkdir", map[string]any{"path": "made-here"}); code != 200 {
		t.Errorf("mkdir in the main folder: %d", code)
	}
	if _, err := os.Stat(filepath.Join(kbDir, "made-here")); err != nil {
		t.Error("no folder made in the main folder")
	}

	// The client's config carries the libraries, without their paths, and the sections.
	_, conf := call("GET", "/api/config", nil)
	if fmt.Sprint(conf["sections"]) != "[library search overview]" {
		t.Errorf("sections %v", conf["sections"])
	}
	var ids []string
	confLibs, _ := conf["libraries"].([]any)
	for _, l := range confLibs {
		m := l.(map[string]any)
		id, _ := m["id"].(string)
		ids = append(ids, id)
		if _, ok := m["indexRoot"]; ok {
			t.Errorf("%s's index path reached the client", m["id"])
		}
		if _, ok := m["sourceRoot"]; ok {
			t.Errorf("%s's folder reached the client", m["id"])
		}
	}
	if len(ids) == 0 || ids[0] != "kb" || !slices.Contains(ids, "scratch") || !slices.Contains(ids, "site") {
		t.Errorf("config libraries %q", ids)
	}

	// Settings shows where each library points.
	by = librariesOf(t, s)
	if root, _ := by["kb"]["indexRoot"].(string); !samePath(by["kb"]["sourceRoot"], kbDir) || root == "" {
		t.Errorf("the main folder's library: %v", by["kb"])
	}
	if !samePath(by["site"]["indexRoot"], siteIdx) || !samePath(by["site"]["sourceRoot"], siteSrc) {
		t.Errorf("the site: %v", by["site"])
	}
	if by["scratch"]["sourceRoot"] != nil {
		t.Errorf("a library without files here has a folder: %v", by["scratch"]["sourceRoot"])
	}

	// A pinned library cannot be removed; an added one can.
	if code, _ := call("DELETE", "/api/libraries/scratch", nil); code != 403 {
		t.Errorf("removing the pinned library: %d", code)
	}
	if code, _ := call("DELETE", "/api/libraries/site", nil); code != 200 {
		t.Errorf("removing the site: %d", code)
	}
	if code, _ := call("GET", "/api/kb/tree?path=&library=site", nil); code != 404 {
		t.Errorf("the removed site: %d", code)
	}

	// Without an id, a library is named from its label, else its folder,
	// never by a name a request already means something by.
	idOf := func(body map[string]any) (int, string) {
		t.Helper()
		code, b := call("POST", "/api/libraries", body)
		lib, _ := b["library"].(map[string]any)
		id, _ := lib["id"].(string)
		return code, id
	}
	added := []string{}
	for _, c := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"label": "Lab archive", "indexRoot": siteIdx}, "lab-archive"},
		{map[string]any{"id": "", "label": "Lab archive", "indexRoot": siteIdx}, "lab-archive-2"},
		{map[string]any{"indexRoot": siteIdx}, "site-index"},
		{map[string]any{"label": "All", "indexRoot": siteIdx}, "all-2"},
		{map[string]any{"label": "KB", "indexRoot": siteIdx}, "kb-2"},
	} {
		code, id := idOf(c.body)
		if code != 200 || id != c.want {
			t.Errorf("%v: %d %q, want %q", c.body, code, id, c.want)
		}
		added = append(added, id)
	}
	if code, _ := call("POST", "/api/libraries", map[string]any{"id": "all", "indexRoot": siteIdx}); code != 409 {
		t.Errorf("the id all: %d", code)
	}
	for _, id := range added {
		if code, _ := call("DELETE", "/api/libraries/"+id, nil); code != 200 {
			t.Errorf("removing %s: %d", id, code)
		}
	}
}
