package libapi

import (
	"bytes"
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

// whoLine is what the main library's card says, by sign-in and rule.
var whoLine = map[bool]map[string]string{true: {
	"write": "Everyone who signs in can read it and change files.",
	"add":   "Everyone who signs in can read it and add files. Administrators change files.",
	"read":  "Everyone who signs in can read it. Administrators change files.",
}}

// On a Studio with sign-in, everyone who signs in changes the main library
// by default; Settings may leave it to adding only (mainLibraryEditors) or
// read only (mainLibraryAdders) for all but its administrators (the
// deployment's owner, and those STUDIO_ADMINS names), who always change
// it. How it is indexed stays theirs either way. Without sign-in nothing
// changes.
func TestWhoChangesTheMainLibraryForSignedInPeople(t *testing.T) {
	for _, c := range []struct {
		signIn bool
		rule   string
	}{{true, "write"}, {true, "add"}, {true, "read"}, {false, "write"}, {false, "read"}} {
		signIn := c.signIn
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
		env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
			"PW_USER": "owner", "STUDIO_ADMINS": "ada@platform.example"}
		if signIn {
			env["AUTH_JWKS_URL"], env["AUTH_REQUIRED"] = "http://127.0.0.1:1/jwks", "1"
		}
		defer func(g func(string) string) { mainlib.Getenv = g }(mainlib.Getenv)
		mainlib.Getenv = func(k string) string { return env[k] }
		cfg, err := config.Load(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
		mux := http.NewServeMux()
		Register(mux, a)
		switch c.rule {
		case "add":
			a.Settings.Update(map[string]any{"mainLibraryEditors": "admins"})
		case "read":
			a.Settings.Update(map[string]any{"mainLibraryAdders": "admins"})
		}
		as := func(r *http.Request, u *auth.User) *http.Request {
			if u == nil {
				return r
			}
			return auth.WithUser(r, u)
		}
		people := map[string]*auth.User{
			"eve":    {ID: "e1", Username: "eve"},
			"owner":  {ID: "o1", Username: "owner"},
			"ada":    {ID: "a1", Username: "ada", Claims: auth.Claims{"email": "ada@platform.example"}},
			"nobody": nil,
		}
		for name, u := range people {
			admin := !signIn || name == "owner" || name == "ada"
			may := admin || (name == "eve" && c.rule == "write")
			why := ""
			if !may {
				why = "only its administrators"
			}
			r := as(httptest.NewRequest("GET", "/api/libraries", nil), u)
			// The libraries the client lists, and Settings' list.
			raws, err := a.Providers.Libraries(r, "kb", "")
			if err != nil {
				t.Fatal(err)
			}
			var main libraries.PublicLibrary
			json.Unmarshal(raws[0], &main)
			if main.ID != libraries.PrimaryID || main.Writable != may || main.Access.Write != may || (main.ReadOnlyWhy != "") == may {
				t.Errorf("%+v, %s: listed %+v", c, name, main)
			}
			// The line on its card and in the picker says what is enforced.
			if want := whoLine[signIn][c.rule]; main.Access.Who != want {
				t.Errorf("%+v, %s: who can open it: %q, want %q", c, name, main.Access.Who, want)
			}
			if addOnly := name == "eve" && signIn && c.rule == "add"; main.AddOnly != addOnly {
				t.Errorf("%+v, %s: addOnly %v", c, name, main.AddOnly)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, as(httptest.NewRequest("GET", "/api/libraries", nil), u))
			if !strings.Contains(w.Body.String(), `"writable":`+map[bool]string{true: "true", false: "false"}[may]) {
				t.Errorf("%+v, %s: Settings list %s", c, name, w.Body.String()[:200])
			}
			// The file routes' library, and what they say when refused.
			lib := kb.ForRequest(as(httptest.NewRequest("POST", "/api/kb/mkdir", nil), u), kb.Library{ID: "kb", Label: "kb", Writable: true, Primary: true})
			err = kb.RequireWritable(lib)
			if (err == nil) != may || (err != nil && !strings.Contains(err.Error(), why)) {
				t.Errorf("%+v, %s: write %v", c, name, err)
			}
			// How the main library is indexed is its administrators' too.
			w = httptest.NewRecorder()
			dr := httptest.NewRequest("PUT", "/api/libraries/kb/depth", bytes.NewBufferString(`{"depth":"names"}`))
			dr.Header.Set("Content-Type", "application/json")
			mux.ServeHTTP(w, as(dr, u))
			if (w.Code == 403) == admin || (admin && w.Code != 200) {
				t.Errorf("%+v, %s: depth %d %s", c, name, w.Code, w.Body.String())
			}
			// So is the GUFI external database preview: who sees each
			// library's paths, and who writes one now.
			w = httptest.NewRecorder()
			mux.ServeHTTP(w, as(httptest.NewRequest("GET", "/api/extdb", nil), u))
			if (w.Code == 403) == admin || (admin && w.Code != 200) {
				t.Errorf("%+v, %s: extdb %d %s", c, name, w.Code, w.Body.String())
			}
			w = httptest.NewRecorder()
			mux.ServeHTTP(w, as(httptest.NewRequest("POST", "/api/extdb/kb/write", nil), u))
			if (w.Code == 403) == admin {
				t.Errorf("%+v, %s: extdb write %d %s", c, name, w.Code, w.Body.String())
			}
		}
	}
}
