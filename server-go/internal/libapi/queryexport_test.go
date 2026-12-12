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
	"reflect"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// An export is written on the Studio's computer as its account: on a
// Studio with sign-in, only its administrators export and download exports.
func TestQueryExportIsTheAdministrators(t *testing.T) {
	for _, signIn := range []bool{true, false} {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
		exports := filepath.Join(dir, "exports")
		t.Setenv("STUDIO_EXPORT_DIR", exports)
		os.MkdirAll(exports, 0o755)
		os.WriteFile(filepath.Join(exports, "done.tsv"), []byte("/ix/a.txt\t5\t2026-01-01 00:00:00\n"), 0o644)
		os.WriteFile(filepath.Join(dir, "secret"), []byte("not an export"), 0o644)
		os.Symlink(filepath.Join(dir, "secret"), filepath.Join(exports, "link.tsv"))
		env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
			"PW_USER": "owner"}
		if signIn {
			env["AUTH_JWKS_URL"] = "http://127.0.0.1:1/jwks"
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
		for name, u := range map[string]*auth.User{"eve": {ID: "e1", Username: "eve"}, "owner": {ID: "o1", Username: "owner"}, "nobody": nil} {
			may := !signIn || name == "owner"
			do := func(r *http.Request) *httptest.ResponseRecorder {
				if u != nil {
					r = auth.WithUser(r, u)
				}
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				return w
			}
			post := func(body string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", "/api/query/export", bytes.NewBufferString(body))
				r.Header.Set("Content-Type", "application/json")
				return do(r)
			}
			// Refused before anything runs, or refused for its name.
			w := post(`{"canned":"largest","name":"../out.tsv"}`)
			if want := map[bool]int{true: 400, false: 403}[may]; w.Code != want || (may && !strings.Contains(w.Body.String(), "file name")) {
				t.Errorf("sign-in %v, %s: export %d %s", signIn, name, w.Code, w.Body.String())
			}
			// Downloading a full export is for a Studio nobody signs in to.
			w = post(`{"canned":"largest","name":"../out.tsv","destination":"download"}`)
			if may && signIn && (w.Code != 403 || !strings.Contains(w.Body.String(), FullDownloadOff)) {
				t.Errorf("sign-in %v, %s: full download %d %s", signIn, name, w.Code, w.Body.String())
			}
			if !signIn && w.Code == 403 {
				t.Errorf("sign-in %v, %s: full download refused %s", signIn, name, w.Body.String())
			}
			w = post(`{"saved":"no-such-query"}`)
			if want := map[bool]int{true: 404, false: 403}[may]; w.Code != want {
				t.Errorf("sign-in %v, %s: unknown saved query %d %s", signIn, name, w.Code, w.Body.String())
			}
			w = do(httptest.NewRequest("GET", "/api/query/exports/done.tsv", nil))
			if !may {
				if w.Code != 403 {
					t.Errorf("sign-in %v, %s: download %d", signIn, name, w.Code)
				}
				continue
			}
			if w.Code != 200 || w.Body.String() != "/ix/a.txt\t5\t2026-01-01 00:00:00\n" || !strings.Contains(w.Header().Get("Content-Disposition"), `attachment; filename=done.tsv`) {
				t.Errorf("sign-in %v, %s: download %d %q %v", signIn, name, w.Code, w.Body.String(), w.Header())
			}
			for _, p := range []string{"link.tsv", "missing.tsv", "..%2Fsecret"} {
				if w := do(httptest.NewRequest("GET", "/api/query/exports/"+p, nil)); w.Code == 200 || strings.Contains(w.Body.String(), "not an export") {
					t.Errorf("sign-in %v, %s: %s %d %s", signIn, name, p, w.Code, w.Body.String())
				}
			}
		}
	}
}

// A signed-in person who may change the main library, as everyone who signs
// in may by default, still neither exports nor downloads an export: that is
// the Studio's administrators' alone.
func TestQueryExportRefusesWhoMayChangeTheMainLibraryButIsNoAdministrator(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
	exports := filepath.Join(dir, "exports")
	t.Setenv("STUDIO_EXPORT_DIR", exports)
	os.MkdirAll(exports, 0o755)
	os.WriteFile(filepath.Join(exports, "theirs.tsv"), []byte("/ix/payroll.xlsx\t5\t2026-01-01 00:00:00\n"), 0o644)
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
		"PW_USER": "owner", "AUTH_JWKS_URL": "http://127.0.0.1:1/jwks"}
	defer func(g func(string) string) { mainlib.Getenv = g }(mainlib.Getenv)
	mainlib.Getenv = func(k string) string { return env[k] }
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	mux := http.NewServeMux()
	Register(mux, a)
	eve := &auth.User{ID: "e1", Username: "eve"}

	as := func(r *http.Request) *http.Request { return auth.WithUser(r, eve) }
	if ok, why := mainlib.Request(a, as(httptest.NewRequest("POST", "/api/query/export", nil))); !ok {
		t.Fatalf("eve should be able to change the main library, as everyone who signs in may by default: %s", why)
	}
	for _, r := range []*http.Request{
		httptest.NewRequest("POST", "/api/query/export", bytes.NewBufferString(`{"canned":"largest","name":"mine.tsv"}`)),
		httptest.NewRequest("POST", "/api/query/export", bytes.NewBufferString(`{"canned":"largest","name":"theirs.tsv","overwrite":true}`)),
		httptest.NewRequest("GET", "/api/query/exports/theirs.tsv", nil),
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, as(r))
		if w.Code != 403 || strings.Contains(w.Body.String(), "payroll") {
			t.Errorf("%s %s as eve: %d %s", r.Method, r.URL.Path, w.Code, w.Body.String())
		}
	}
	if b, _ := os.ReadFile(filepath.Join(exports, "theirs.tsv")); !strings.Contains(string(b), "payroll") {
		t.Fatalf("another's export changed: %q", b)
	}
	if ents, _ := os.ReadDir(exports); len(ents) != 1 {
		t.Fatalf("the export folder holds %d entries after eve's refused requests", len(ents))
	}
}

// The setting that opens full exports to everyone is people's: a request the
// front let through without one (a handler called without it, as here) is not
// everyone, and neither exports nor fetches an export's file.
func TestQueryExportEveryoneIsAPerson(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
	exports := filepath.Join(dir, "exports")
	t.Setenv("STUDIO_EXPORT_DIR", exports)
	t.Setenv("QUERY_EXPORTERS", "everyone")
	os.MkdirAll(exports, 0o755)
	os.WriteFile(filepath.Join(exports, "done.tsv"), []byte("/ix/a.txt\t5\t2026-01-01 00:00:00\n"), 0o644)
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
		"PW_USER": "owner", "AUTH_JWKS_URL": "http://127.0.0.1:1/jwks"}
	defer func(g func(string) string) { mainlib.Getenv = g }(mainlib.Getenv)
	mainlib.Getenv = func(k string) string { return env[k] }
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	mux := http.NewServeMux()
	Register(mux, a)
	do := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	post := httptest.NewRequest("POST", "/api/query/export", bytes.NewBufferString(`{"canned":"largest","name":"nobody.tsv"}`))
	post.Header.Set("Content-Type", "application/json")
	for _, r := range []*http.Request{post, httptest.NewRequest("GET", "/api/query/exports/done.tsv", nil)} {
		if w := do(r); w.Code != 403 {
			t.Errorf("%s %s with no one: %d %s", r.Method, r.URL.Path, w.Code, w.Body.String())
		}
	}
	// A person who signs in: the setting opens it to them, for an export
	// they made.
	if err := recordMakers(exports, []string{"done.tsv"}, "u:e1"); err != nil {
		t.Fatal(err)
	}
	eve := auth.WithUser(httptest.NewRequest("GET", "/api/query/exports/done.tsv", nil), &auth.User{ID: "e1", Username: "eve"})
	if w := do(eve); w.Code != 200 || w.Body.String() != "/ix/a.txt\t5\t2026-01-01 00:00:00\n" {
		t.Fatalf("eve's download: %d %s", w.Code, w.Body.String())
	}
	// Another person does not fetch eve's export by its name, which is easy
	// to guess.
	mallory := auth.WithUser(httptest.NewRequest("GET", "/api/query/exports/done.tsv", nil), &auth.User{ID: "m1", Username: "mallory"})
	if w := do(mallory); w.Code == 200 || strings.Contains(w.Body.String(), "/ix/a.txt") {
		t.Fatalf("mallory fetched eve's export: %d %s", w.Code, w.Body.String())
	}
	// Nor does she overwrite it, which would let eve fetch mallory's rows.
	over := httptest.NewRequest("POST", "/api/query/export", bytes.NewBufferString(`{"canned":"largest","name":"done.tsv","overwrite":true}`))
	over.Header.Set("Content-Type", "application/json")
	if w := do(auth.WithUser(over, &auth.User{ID: "m1", Username: "mallory"})); w.Code != 403 {
		t.Fatalf("mallory overwrote eve's export: %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(exports, "done.tsv")); string(b) != "/ix/a.txt\t5\t2026-01-01 00:00:00\n" {
		t.Fatalf("eve's export changed: %q", b)
	}
}

// A saved query's payload can name the library of whoever saved it: the
// permit is asked over the payload too, so its owner may export it.
func TestQueryExportPermitsASavedQuerysLibrary(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
	exports := filepath.Join(dir, "exports")
	t.Setenv("STUDIO_EXPORT_DIR", exports)
	os.MkdirAll(exports, 0o755)
	ownerDir := filepath.Join(dir, "ix", "users", libraries.OwnerHash("e1"))
	if err := os.MkdirAll(ownerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ownerDir, "owner"), []byte("e1"), 0o600); err != nil {
		t.Fatal(err)
	}
	def := `[{"id":"u-eve","label":"Eve's papers","transport":"ssh","site":"nobody@127.0.0.1","port":1,"indexRoot":"/tmp/eve-index","gufiBin":"/bin/true"}]`
	if err := os.WriteFile(filepath.Join(ownerDir, "libraries.json"), []byte(def), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := `[{"id":"mine","name":"Mine","createdAt":"2026-01-01T00:00:00.000Z","payload":{"library":"u-eve","sql":"SELECT name FROM vrpentries"}}]`
	if err := os.WriteFile(filepath.Join(dir, "ix", "saved-queries.json"), []byte(saved), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
		"PW_USER": "owner", "AUTH_JWKS_URL": "http://127.0.0.1:1/jwks"}
	defer func(g func(string) string) { mainlib.Getenv = g }(mainlib.Getenv)
	mainlib.Getenv = func(k string) string { return env[k] }
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	mux := http.NewServeMux()
	Register(mux, a)
	r := httptest.NewRequest("POST", "/api/query/export", bytes.NewBufferString(`{"saved":"mine","name":"eve.tsv"}`))
	r.Header.Set("Content-Type", "application/json")
	r = auth.WithUser(r, &auth.User{ID: "e1", Username: "eve"})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	// The library is over ssh, which a Studio with sign-in does not offer
	// (it has no per-person keys), so the export stops there; what matters is
	// that the permit let it past, not refused it as another's.
	if strings.Contains(w.Body.String(), "only its administrators") {
		t.Fatalf("an owner's saved query was refused: %d %s", w.Code, w.Body.String())
	}
}

// saved names a saved query; the body's own fields go over its payload.
func TestWithSavedQuery(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"INDEX_BASE": dir, "STUDIO_NODE": "off", "KB_ROOT": filepath.Join(dir, "kb")}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	s := &Service{a: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)}
	got, err := s.withSaved([]byte(`{"saved":"starter-large","name":"large.tsv","library":"kb"}`))
	if err != nil {
		t.Fatal(err)
	}
	var b map[string]any
	json.Unmarshal(got, &b)
	builder, _ := b["builder"].(map[string]any)
	if b["name"] != "large.tsv" || b["library"] != "kb" || b["saved"] != nil || builder["sort"] != "size" || builder["limit"] != float64(200) {
		t.Fatalf("%s", got)
	}
	if got, err := s.withSaved([]byte(`{"saved":"starter-large","builder":{"source":"directories"}}`)); err != nil || !strings.Contains(string(got), `"builder":{"source":"directories"}`) {
		t.Fatalf("the body's builder over the saved one: %s %v", got, err)
	}
	plain := []byte(`{"canned":"largest"}`)
	if got, err := s.withSaved(plain); err != nil || !reflect.DeepEqual(got, plain) {
		t.Fatalf("%s %v", got, err)
	}
	for _, body := range []string{`{"saved":"nope"}`, `{"saved":7}`, `{"saved":""}`, `[]`} {
		if _, err := s.withSaved([]byte(body)); err == nil {
			t.Fatalf("%s passed", body)
		}
	}
}
