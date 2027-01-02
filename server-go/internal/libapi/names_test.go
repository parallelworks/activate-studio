package libapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

type nameBed struct {
	t     *testing.T
	a     *app.App
	mux   *http.ServeMux
	index string
}

// newNameBed is a Studio with a pinned library ("team"), signed in to or
// not, whose administrators are owner and ada.
func newNameBed(t *testing.T, signIn bool) *nameBed {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
	os.MkdirAll(filepath.Join(dir, "team"), 0o755)
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
		"PW_USER": "owner", "STUDIO_ADMINS": "ada",
		"STUDIO_LIBRARIES": `[{"id":"team","label":"Team docs","indexRoot":"` + filepath.Join(dir, "team-index") + `","sourceRoot":"` + filepath.Join(dir, "team") + `"}]`}
	if signIn {
		env["AUTH_JWKS_URL"] = "http://127.0.0.1:1/jwks"
	}
	g := mainlib.Getenv
	t.Cleanup(func() { mainlib.Getenv = g })
	mainlib.Getenv = func(k string) string { return env[k] }
	t.Setenv("STUDIO_LIBRARIES", env["STUDIO_LIBRARIES"])
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	mux := http.NewServeMux()
	Register(mux, a)
	return &nameBed{t: t, a: a, mux: mux, index: filepath.Join(dir, "ix")}
}

var namePeople = map[string]*auth.User{
	"owner": {ID: "o1", Username: "owner"},
	"ada":   {ID: "a1", Username: "ada"},
	"eve":   {ID: "e1", Username: "eve"},
	"bob":   {ID: "b1", Username: "bob"},
}

func (b *nameBed) req(who, method, path, body string) (int, map[string]any) {
	var rd io.Reader
	if body != "" {
		rd = bytes.NewBufferString(body)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if u := namePeople[who]; u != nil {
		r = auth.WithUser(r, u)
	}
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (b *nameBed) rename(who, id string, name any) (int, map[string]any) {
	body, _ := json.Marshal(map[string]any{"name": name})
	return b.req(who, "PUT", "/api/libraries/"+id+"/name", string(body))
}

// seen is the libraries as who's client lists them (the config's), by id.
func (b *nameBed) seen(who string) map[string]libraries.PublicLibrary {
	r := httptest.NewRequest("GET", "/api/config", nil)
	viewer := ""
	if u := namePeople[who]; u != nil {
		r = auth.WithUser(r, u)
		viewer = u.ID
	}
	raws, err := b.a.Providers.Libraries(r, b.a.Settings.Effective().KbLabel, viewer)
	if err != nil {
		b.t.Fatal(err)
	}
	out := map[string]libraries.PublicLibrary{}
	for _, raw := range raws {
		var l libraries.PublicLibrary
		json.Unmarshal(raw, &l)
		out[l.ID] = l
	}
	return out
}

// addUserLibrary writes a library of owner's on a system, as the add
// routes leave it.
func (b *nameBed) addUserLibrary(owner string, d map[string]any) {
	f := filepath.Join(b.index, "users", libraries.OwnerHash(owner), "libraries.json")
	var defs []map[string]any
	if raw, err := os.ReadFile(f); err == nil {
		json.Unmarshal(raw, &defs)
	}
	base := map[string]any{"site": "cluster-a", "resource": "cluster-a", "sourceDir": "~/notes", "sourceRoot": "/home/x/notes",
		"indexRoot": "/home/x/.activate-studio/index/notes", "gufiBin": "/opt/gufi/bin", "state": "ready", "run": nil, "error": nil,
		"builtAt": nil, "directories": nil, "files": nil, "scheduler": nil}
	for k, v := range d {
		base[k] = v
	}
	defs = append(defs, base)
	raw, _ := json.Marshal(defs)
	os.MkdirAll(filepath.Dir(f), 0o700)
	if err := os.WriteFile(f, raw, 0o600); err != nil {
		b.t.Fatal(err)
	}
}

// One person, no sign-in: they name every library, the names are theirs,
// and nothing kept under a library's id or key moves.
func TestRenameALibraryOnAStudioOfOne(t *testing.T) {
	b := newNameBed(t, false)
	b.addUserLibrary("single", map[string]any{"id": "u-notes", "label": "notes"})

	before := b.seen("")
	if before["kb"].Label != "My library" || before["kb"].DefaultLabel != "My library" || before["team"].Label != "Team docs" || before["u-notes"].Label != "notes" {
		t.Fatalf("default names changed: %+v", before)
	}
	// The depth of the main library is kept under its id; it is set first.
	if code, _ := b.req("", "PUT", "/api/libraries/kb/depth", `{"depth":"names"}`); code != 200 {
		t.Fatalf("depth %d", code)
	}

	for id, name := range map[string]string{"kb": "Research", "team": "Handbooks", "u-notes": "Field notes"} {
		code, out := b.rename("", id, "  "+name+"\n")
		lib, _ := out["library"].(map[string]any)
		if code != 200 || lib["id"] != id || lib["label"] != name || lib["nameSeenBy"] != libraries.NameSeenByYou {
			t.Errorf("rename %s: %d %v", id, code, out)
		}
	}
	after := b.seen("")
	for id, name := range map[string]string{"kb": "Research", "team": "Handbooks", "u-notes": "Field notes"} {
		l := after[id]
		if l.Label != name || l.ID != id || l.DefaultLabel != before[id].Label || l.OwnerLabel != "" {
			t.Errorf("%s listed %+v", id, l)
		}
	}
	// The main library's name is its setting, as Settings, General shows it.
	if got := b.a.Settings.Effective().KbLabel; got != "Research" {
		t.Errorf("kbLabel %q", got)
	}
	// Ids, keys and what is kept under them stay.
	reg := libraries.Of(b.a)
	l, err := reg.Get(context.Background(), "u-notes", b.a.Settings.Effective().KbLabel, libraries.ViewerOf(""))
	if err != nil || l.StateKey() != "u-notes" || kb.StateKey(l.ID, l.IndexRoot) != "u-notes" {
		t.Errorf("key of u-notes: %v %q", err, l.StateKey())
	}
	if d := reg.Settings().Depth("kb"); d != "names" {
		t.Errorf("depth after rename %q", d)
	}
	// Either name finds it where a person or the model names one.
	for _, name := range []string{"Field notes", "field NOTES", "notes", "u-notes"} {
		if l, err := reg.Find(context.Background(), name, "Research", libraries.ViewerOf("")); err != nil || l.ID != "u-notes" {
			t.Errorf("Find(%q) = %v %v", name, l.ID, err)
		}
	}
	// A search's library by name, searched or left out by its id.
	libs, omitted, err := reg.Scope(context.Background(), []string{"Handbooks"}, libraries.ViewerOf(""), "Research")
	ids := []string{}
	for _, l := range libs {
		ids = append(ids, l.ID)
	}
	for _, o := range omitted {
		ids = append(ids, o.ID)
	}
	if err != nil || len(ids) != 1 || ids[0] != "team" {
		t.Errorf("Scope by name: %v %v", err, ids)
	}
	// Get, which the routes that act on an id use, takes ids only.
	if _, err := reg.Get(context.Background(), "Field notes", "Research", libraries.ViewerOf("")); err == nil {
		t.Error("Get took a name")
	}

	// An empty name, or the library's own, is no name: the default comes back.
	b.rename("", "kb", nil)
	b.rename("", "team", "Team docs")
	b.rename("", "u-notes", "")
	back := b.seen("")
	for id := range before {
		if back[id].Label != before[id].Label {
			t.Errorf("%s back to %q, want %q", id, back[id].Label, before[id].Label)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(b.index, "library-names.json")); strings.Contains(string(raw), "team") {
		t.Errorf("the deployment's names still hold team: %s", raw)
	}
	if _, ok := b.a.Settings.Saved()["kbLabel"]; ok {
		t.Error("kbLabel kept after reset")
	}

	// Refused: too long, not a string, no such library.
	if code, _ := b.rename("", "team", strings.Repeat("x", libraries.MaxNameLen+1)); code != 400 {
		t.Errorf("long name %d", code)
	}
	if code, _ := b.req("", "PUT", "/api/libraries/team/name", `{"name":7}`); code != 400 {
		t.Errorf("number %d", code)
	}
	if code, _ := b.rename("", "nope", "x"); code != 404 {
		t.Errorf("missing %d", code)
	}
}

// Where people sign in: an administrator names the Studio's libraries for
// everyone, anyone else keeps a name of their own, two people's libraries
// with one id never share a name, and a folder shared whole shows its
// owner's name to the people it is shared with.
func TestRenameALibraryWherePeopleSignIn(t *testing.T) {
	b := newNameBed(t, true)
	// eve and bob each have a library with the same id.
	b.addUserLibrary("e1", map[string]any{"id": "u-space-studio", "label": "My library", "space": map[string]any{"account": "eve", "uid": 1001}})
	b.addUserLibrary("b1", map[string]any{"id": "u-space-studio", "label": "My library", "space": map[string]any{"account": "bob", "uid": 1002}})
	// bob shared his whole library with eve, who added it.
	b.addUserLibrary("e1", map[string]any{"id": "u-shared-bob", "label": "My library (bob)",
		"shared": map[string]any{"shareId": "s1", "from": "bob", "access": "read", "account": "eve", "uid": 1001}})
	reg := libraries.Of(b.a)
	reg.SetShareSource(func(id string) (string, string, string, string, bool) {
		if id == "s1" {
			return "b1", "u-space-studio", "", "bob", true
		}
		return "", "", "", "", false
	})
	reg.SetSharedOut(func(owner, id string) bool { return owner == "b1" && id == "u-space-studio" })

	// Nobody signed in names nothing.
	if code, _ := b.rename("nobody", "kb", "Mine"); code != 401 {
		t.Errorf("anonymous %d", code)
	}

	// eve's name for the main library is hers.
	code, out := b.rename("eve", "kb", "Team shelf")
	if lib, _ := out["library"].(map[string]any); code != 200 || lib["label"] != "Team shelf" || lib["nameSeenBy"] != libraries.NameSeenByYou {
		t.Fatalf("eve rename: %d %v", code, out)
	}
	if got := b.seen("bob")["kb"].Label; got != "Shared library" {
		t.Errorf("bob sees %q", got)
	}
	if _, ok := b.a.Settings.Saved()["kbLabel"]; ok {
		t.Error("eve's name reached the setting")
	}

	// ada administers the Studio: her names are everyone's.
	if code, out := b.rename("ada", "kb", "Program library"); code != 200 || out["library"].(map[string]any)["nameSeenBy"] != libraries.NameSeenByEveryone {
		t.Fatalf("ada rename main: %d %v", code, out)
	}
	if code, _ := b.rename("ada", "team", "Handbooks"); code != 200 {
		t.Fatalf("ada rename team: %d", code)
	}
	for who, want := range map[string]string{"bob": "Program library", "ada": "Program library", "owner": "Program library", "eve": "Team shelf"} {
		l := b.seen(who)["kb"]
		if l.Label != want || l.DefaultLabel != "Shared library" {
			t.Errorf("%s sees the main library as %+v", who, l)
		}
	}
	if l := b.seen("eve")["kb"]; l.OwnerLabel != "Program library" || l.NameBase != "Program library" {
		t.Errorf("eve's main library does not say what others see: %+v", l)
	}
	// Cleared, an administrator's name goes back to the library's own;
	// anyone else's to the one everyone sees.
	if l := b.seen("ada")["kb"]; l.NameBase != "Shared library" || l.NameSeenBy != libraries.NameSeenByEveryone {
		t.Errorf("ada's main library: %+v", l)
	}
	if l := b.seen("bob")["kb"]; l.NameBase != "Program library" || l.NameSeenBy != libraries.NameSeenByYou {
		t.Errorf("bob's main library: %+v", l)
	}
	for _, who := range []string{"bob", "eve"} {
		if l := b.seen(who)["team"]; l.Label != "Handbooks" || l.DefaultLabel != "Team docs" {
			t.Errorf("%s sees team as %+v", who, l)
		}
	}
	// bob's name for the deployment library is his alone.
	b.rename("bob", "team", "Manuals")
	if b.seen("bob")["team"].Label != "Manuals" || b.seen("eve")["team"].Label != "Handbooks" || b.seen("ada")["team"].Label != "Handbooks" {
		t.Error("bob's name for team reached others")
	}

	// eve names her library; bob's of the same id keeps its name.
	b.rename("eve", "u-space-studio", "Eve's notes")
	if b.seen("eve")["u-space-studio"].Label != "Eve's notes" || b.seen("bob")["u-space-studio"].Label != "My library" {
		t.Errorf("one person's library name reached another's of the same id: eve %q bob %q",
			b.seen("eve")["u-space-studio"].Label, b.seen("bob")["u-space-studio"].Label)
	}
	// The names are each person's own, in their own folder, by StateKey.
	for owner, want := range map[string]string{"e1": "u-space-studio@", "b1": ""} {
		raw, _ := os.ReadFile(filepath.Join(b.index, "users", libraries.OwnerHash(owner), "library-names.json"))
		if want != "" && !strings.Contains(string(raw), want) {
			t.Errorf("%s's names: %s", owner, raw)
		}
		if st, err := os.Stat(filepath.Join(b.index, "users", libraries.OwnerHash(owner), "library-names.json")); err == nil && st.Mode().Perm() != 0o600 {
			t.Errorf("%s's names are %v", owner, st.Mode().Perm())
		}
	}

	// bob names the library he shared: eve sees his name for it.
	if code, out := b.rename("bob", "u-space-studio", "Bob's papers"); code != 200 || out["library"].(map[string]any)["nameSeenBy"] != libraries.NameSeenByShared {
		t.Fatalf("bob rename shared: %d %v", code, out)
	}
	if l := b.seen("eve")["u-shared-bob"]; l.Label != "Bob's papers (bob)" || l.DefaultLabel != "My library (bob)" {
		t.Errorf("eve sees bob's library as %+v", l)
	}
	// eve keeps a name of her own for it; bob's stays his.
	b.rename("eve", "u-shared-bob", "Reading")
	if l := b.seen("eve")["u-shared-bob"]; l.Label != "Reading" || l.OwnerLabel != "Bob's papers (bob)" {
		t.Errorf("eve's own name for bob's: %+v", l)
	}
	if b.seen("bob")["u-space-studio"].Label != "Bob's papers" {
		t.Error("eve's name reached bob")
	}
	// Cleared, she sees bob's name again.
	b.rename("eve", "u-shared-bob", nil)
	if l := b.seen("eve")["u-shared-bob"]; l.Label != "Bob's papers (bob)" || l.OwnerLabel != "" {
		t.Errorf("eve's cleared name: %+v", l)
	}

	// Settings' list names the deployment's libraries as the person sees them.
	_, list := b.req("bob", "GET", "/api/libraries", "")
	found := false
	for _, x := range list["libraries"].([]any) {
		l := x.(map[string]any)
		if l["id"] == "team" {
			found = l["label"] == "Manuals"
		}
	}
	if !found {
		t.Errorf("Settings list for bob: %v", list)
	}
}

// TestTwoLibrariesOfOneNameSayTheirFolders: the page is given the folder of
// a library only where another the viewer sees has its name, and where
// people sign in only for a library of their own.
func TestTwoLibrariesOfOneNameSayTheirFolders(t *testing.T) {
	for _, signIn := range []bool{false, true} {
		b := newNameBed(t, signIn)
		who, owner := "", "single"
		if signIn {
			who, owner = "ada", "a1"
		}
		b.addUserLibrary(owner, map[string]any{"id": "u-one", "label": "Runs", "sourceDir": "~/a/runs"})
		b.addUserLibrary(owner, map[string]any{"id": "u-two", "label": "runs", "sourceDir": "~/b/runs"})
		b.addUserLibrary(owner, map[string]any{"id": "u-team", "label": "Team docs", "sourceDir": "~/team"})
		b.addUserLibrary(owner, map[string]any{"id": "u-alone", "label": "Alone", "sourceDir": "~/alone"})
		got := b.seen(who)
		want := map[string]string{"u-one": "~/a/runs", "u-two": "~/b/runs", "u-team": "~/team", "u-alone": "", "kb": ""}
		for id, folder := range want {
			if l, ok := got[id]; !ok || l.Folder != folder {
				t.Errorf("sign-in %v: %s has the folder %q (listed %v), want %q", signIn, id, l.Folder, ok, folder)
			}
		}
		if team := got["team"].Folder; (team == "") != signIn {
			t.Errorf("sign-in %v: the deployment's library has the folder %q", signIn, team)
		}
	}
}
