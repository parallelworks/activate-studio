package server

import (
	"bytes"
	"encoding/json"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// muxPatterns are the patterns registered on mux. net/http lists none, so
// this reads its routing tree; a Go that changes the tree fails the test
// that uses it rather than passing with nothing to check.
func muxPatterns(t *testing.T, mux *http.ServeMux) []string {
	t.Helper()
	seen := map[string]bool{}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return
			}
			v = v.Elem()
		}
		switch v.Kind() {
		case reflect.Struct:
			if v.Type().Name() == "pattern" {
				seen[v.FieldByName("str").String()] = true
				return
			}
			for i := 0; i < v.NumField(); i++ {
				walk(v.Field(i))
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				walk(v.Index(i))
			}
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				walk(it.Value())
			}
		}
	}
	walk(reflect.ValueOf(mux).Elem().FieldByName("tree"))
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	slices.Sort(out)
	if len(out) < 300 {
		t.Fatalf("found %d routes in the server's mux; the walk of net/http's routing tree no longer works", len(out))
	}
	return out
}

// gateServer is a Node-free server with sign-in, so every route the
// shipped server has is registered (the sign-in front's among them).
func gateServer(t *testing.T) *Server { return gateServerWith(t, true) }

// gateServerWith is gateServer, without sign-in where signIn is false.
func gateServerWith(t *testing.T, signIn bool) *Server {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"STUDIO_NODE": "off", "INDEX_BASE": dir + "/ix", "KB_ROOT": dir + "/kb", "STUDIO_WEB_DIST": dir + "/web",
		"GUFI_BIN": dir + "/no-gufi", "PW_CLI": dir + "/no-pw"}
	if signIn {
		env["OIDC_ISSUER"], env["OIDC_CLIENT_ID"] = "https://issuer.invalid", "studio"
	}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	log := slog.New(slog.DiscardHandler)
	var front *auth.Front
	if signIn {
		front = auth.NewFront(cfg, log, nil, nil)
	}
	s := New(cfg, log, nil, front)
	quietAtEnd(t, s.App)
	return s
}

// TestEveryRouteIsInTheTable: every route of the server has its line in
// foldergate.Routes, saying what it does with the shared library, and the
// table names no route the server no longer has. A new route fails here
// until it is classed; one the table did not know would be refused while
// the setting is on.
func TestEveryRouteIsInTheTable(t *testing.T) {
	s := gateServer(t)
	have := muxPatterns(t, s.ported)
	for _, p := range have {
		if _, ok := foldergate.Routes[p]; !ok {
			t.Errorf("route %q is not in foldergate.Routes", p)
		}
	}
	for p := range foldergate.Routes {
		if !slices.Contains(have, p) {
			t.Errorf("foldergate.Routes names %q, which the server does not have", p)
		}
	}
}

// sample is a request for route pattern about library lib ("kb" the shared
// one), in the way its table entry says a request names its library.
func sample(pattern string, e foldergate.Entry, lib string) *http.Request {
	method, path, _ := strings.Cut(pattern, " ")
	if lib != "" {
		path = strings.Replace(path, "{id}", lib, 1)
	}
	path = samplePath(path)
	var body io.Reader
	switch e.Target {
	case foldergate.LibParam, foldergate.Scope:
		key := "library"
		if len(e.Keys) > 0 {
			key = e.Keys[0]
		}
		path += "?" + key + "=" + lib
	case foldergate.Location:
		// Another library's location would be one of the person's own,
		// which this server has none of; a computer's is not a library.
		if lib == "kb" {
			path += "?location=library:kb"
		} else {
			path += "?location=computer:Downloads"
		}
	}
	if method == "POST" || method == "PUT" || method == "PATCH" {
		body = strings.NewReader("{}")
	}
	r := localRequest(method, path, body)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

func gateRefused(w *httptest.ResponseRecorder) bool {
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return m["folderPermissions"] == true
}

// stopsOnShared is what the table says of a request about the shared
// library while the setting is on, for someone who administers the Studio
// (admin) or not: refused, or let through to the route.
func stopsOnShared(e foldergate.Entry, admin bool) bool {
	switch e.Target {
	case foldergate.OwnPart:
		// The route leaves the shared part out itself (the second line).
		return false
	case foldergate.Upload, foldergate.Link, foldergate.Job, foldergate.Selection:
		// A made-up id names nothing and goes on to be answered as gone;
		// ids of the shared library are tested with real ones in kb
		// (TestServerMadeIDsWithFolderPermissions).
		return false
	}
	switch e.Reach {
	case foldergate.None:
		return false
	case foldergate.Refused:
		return true
	case foldergate.Changes, foldergate.Manages:
		return !admin || e.Piece > foldergate.Built
	default:
		return e.Piece > foldergate.Built
	}
}

// TestFolderGateOffAnswersAsBefore: with the setting off, every route that
// reads the shared library answers as before, and turned on and off again
// it answers as before too. Each GET route is asked twice with the setting
// off, once with it on and once off again; where the first two answers
// agree, the last must too. (That off answers as main's server does is
// checked against main's server itself: the index half's report.)
func TestFolderGateOffAnswersAsBefore(t *testing.T) {
	s := gateServer(t)
	compared := 0
	for _, p := range muxPatterns(t, s.ported) {
		e := foldergate.Routes[p]
		if e.Reach == foldergate.None || !strings.HasPrefix(p, "GET ") || strings.Contains(p, "socket") {
			continue
		}
		var answers [4]string
		for i, on := range []bool{false, false, true, false} {
			s.App.SetFolderState(foldersState(on))
			w := httptest.NewRecorder()
			s.ServeHTTP(w, sample(p, e, "kb"))
			if !on && gateRefused(w) {
				t.Errorf("%s: refused with the setting off", p)
			}
			answers[i] = w.Result().Status + "\n" + w.Body.String()
		}
		if answers[0] == answers[1] {
			compared++
			if answers[3] != answers[0] {
				t.Errorf("%s answers differently once the setting is off again:\n%s\nwant\n%s", p, answers[3], answers[0])
			}
		}
	}
	t.Logf("%d routes compared", compared)
	if compared < 30 {
		t.Errorf("only %d routes answered the same twice; the comparison checks too little", compared)
	}
	// Off, the gate does not look at a request at all: not the body, not
	// who is asking.
	for p, e := range foldergate.Routes {
		r := sample(p, e, "kb")
		before := r.Body
		if f := foldergate.Decide(false, e, p, r, false); f != nil {
			t.Errorf("%s: Decide refused with the setting off", p)
		}
		if r.Body != before {
			t.Errorf("%s: the gate read the body with the setting off", p)
		}
	}
}

// TestFolderGateOnRefusesWhatIsNotBuilt: with the setting on, a request
// about the shared library to a route not built to read it as the person
// is refused with a plain reason, before the route runs; a change by
// someone who does not administer the Studio is refused too. The same
// request about another library is let through.
func TestFolderGateOnRefusesWhatIsNotBuilt(t *testing.T) {
	s := gateServer(t)
	s.App.SetFolderState(app.FoldersOn)
	// Through a server without sign-in, where the sign-in front does not
	// answer first.
	one := gateServerWith(t, false)
	one.App.SetFolderState(app.FoldersOn)
	routes := muxPatterns(t, s.ported)
	refused := 0
	for _, p := range routes {
		e := foldergate.Routes[p]
		for _, admin := range []bool{false, true} {
			want := stopsOnShared(e, admin)
			f := foldergate.Decide(true, e, p, sample(p, e, "kb"), admin)
			if want != (f != nil) {
				t.Errorf("%s (admin %v) about the shared library: refused %v, want %v", p, admin, f != nil, want)
			}
			if f != nil && (f.Status != http.StatusForbidden || !strings.Contains(f.Reason, "folders' permissions")) {
				t.Errorf("%s: refusal %+v gives no plain reason", p, f)
			}
			switch e.Target {
			case foldergate.LibParam, foldergate.Scope, foldergate.IDPath, foldergate.Location:
				if f := foldergate.Decide(true, e, p, sample(p, e, "desktop"), admin); f != nil {
					t.Errorf("%s (admin %v) about another library: refused: %s", p, admin, f.Reason)
				}
			}
		}
		// Through the server: a route that refuses never runs. Without
		// sign-in the one person administers the Studio.
		if _, pattern := one.ported.Handler(sample(p, e, "kb")); pattern == p && stopsOnShared(e, true) {
			refused++
			w := httptest.NewRecorder()
			one.ServeHTTP(w, sample(p, e, "kb"))
			if w.Code != http.StatusForbidden || !gateRefused(w) {
				t.Errorf("%s: %d through the server with the setting on: %s", p, w.Code, w.Body)
			}
		}
	}
	if refused < 50 {
		t.Fatalf("only %d routes refused through the server", refused)
	}
	t.Logf("%d routes refused through the server", refused)
	// A route the table does not know is refused; the web app's own files
	// are not.
	if _, f := s.folderGate(localRequest("GET", "/api/no-such-route", nil), ""); f == nil {
		t.Error("an unlisted /api route was let through")
	}
	if _, f := s.folderGate(localRequest("GET", "/index.html", nil), ""); f != nil {
		t.Errorf("the web app refused: %s", f.Reason)
	}
}

// TestHistoryIsRefusedToEveryoneWithFolderPermissions: a snapshot names every
// folder of the shared library with its files, also one that could not be
// read and is shown as last known, so while the setting is on no one is
// given one, who administers the Studio or not.
func TestHistoryIsRefusedToEveryoneWithFolderPermissions(t *testing.T) {
	s := gateServerWith(t, false)
	s.App.SetFolderState(app.FoldersOn)
	n := 0
	for _, p := range muxPatterns(t, s.ported) {
		if !strings.Contains(p, " /api/kb/history") {
			continue
		}
		n++
		e := foldergate.Routes[p]
		for _, admin := range []bool{false, true} {
			if foldergate.Decide(true, e, p, sample(p, e, "kb"), admin) == nil {
				t.Errorf("%s (admin %v) is let through", p, admin)
			}
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, sample(p, e, "kb"))
		if w.Code != http.StatusForbidden || !gateRefused(w) {
			t.Errorf("%s: %d: %s", p, w.Code, w.Body)
		}
	}
	if n < 6 {
		t.Errorf("only %d routes of History", n)
	}
}

// TestSecondLineRefusesWhatTheFirstLetThrough: where the route table is
// wrong about a route, the place where the request's library becomes the
// shared one refuses it all the same while the setting is on. Each route is
// marked here as reading nothing of the shared library, so the first line
// lets it through; the shared library is reached through kb's libraries,
// the libraries' registry and search, and a transfer location.
func TestSecondLineRefusesWhatTheFirstLetThrough(t *testing.T) {
	s := gateServerWith(t, false)
	s.App.SetFolderState(app.FoldersOn)
	for _, c := range []struct{ pattern, url string }{
		{"GET /api/kb/tree", "/api/kb/tree?library=kb"},
		{"GET /api/kb/file", "/api/kb/file?library=kb&path=a.txt"},
		{"GET /api/kb/tree", "/api/kb/tree?library=all&path=kb"},
		{"GET /api/search", "/api/search?q=x&library=kb"},
		{"GET /api/kb/details", "/api/kb/details?library=kb&path=a.txt"},
		{"GET /api/transfers/browse", "/api/transfers/browse?location=library:kb"},
	} {
		was := foldergate.Routes[c.pattern]
		foldergate.Routes[c.pattern] = foldergate.Entry{}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, localRequest("GET", c.url, nil))
		foldergate.Routes[c.pattern] = was
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "folders' permissions") {
			t.Errorf("%s with the route marked as reading nothing: %d %s", c.url, w.Code, w.Body)
		}
	}
	// The same requests about another library are not refused by it.
	s.App.SetFolderState(app.FoldersOff)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, localRequest("GET", "/api/kb/tree?library=kb", nil))
	if w.Code == http.StatusForbidden {
		t.Errorf("setting off: %d %s", w.Code, w.Body)
	}
}

// TestSecondLineCatchesBodiesTheFirstReadsOtherwise: a body the route
// table may read otherwise than the handler (sent as text or a form, over
// 1 MB, naming the library twice) is refused where its library becomes the
// shared one, though the first line lets it through: here the route's
// table entry is blanked, so the first line lets everything through. The
// shared file it names is still there afterwards.
func TestSecondLineCatchesBodiesTheFirstReadsOtherwise(t *testing.T) {
	s := gateServerWith(t, false)
	s.App.SetFolderState(app.FoldersOn)
	const route = "POST /api/kb/delete"
	was := foldergate.Routes[route]
	foldergate.Routes[route] = foldergate.Entry{}
	t.Cleanup(func() { foldergate.Routes[route] = was })
	file := filepath.Join(s.App.Cfg.KBRoot, "a.txt")
	os.MkdirAll(filepath.Dir(file), 0o755)
	for _, c := range []struct{ name, ct, body string }{
		{"json", "application/json", `{"library":"kb","paths":["a.txt"]}`},
		{"text/plain", "text/plain", `{"library":"kb","paths":["a.txt"]}`},
		{"form", "application/x-www-form-urlencoded", `library=kb&paths=a.txt`},
		{"over 1 MB", "application/json", `{"pad":"` + strings.Repeat("x", 1<<20+10) + `","library":"kb","paths":["a.txt"]}`},
		{"twice", "application/json", `{"library":"mine","library":"kb","paths":["a.txt"]}`},
		{"none named", "application/json", `{"paths":["a.txt"]}`},
	} {
		if err := os.WriteFile(file, []byte("SHARED-FILE-4471"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := localRequest("POST", "/api/kb/delete", strings.NewReader(c.body))
		r.Header.Set("Content-Type", c.ct)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if _, err := os.Stat(file); err != nil {
			t.Errorf("%s: the shared file was deleted (%d %.200s)", c.name, w.Code, w.Body)
		}
		if w.Code == 200 {
			t.Errorf("%s: answered 200: %.200s", c.name, w.Body)
		}
	}
}

// foldersState is the folder state of the setting on or off.
func foldersState(on bool) app.FolderState {
	if on {
		return app.FoldersOn
	}
	return app.FoldersOff
}

// managesServer is a Studio with sign-in, PW_USER boss its administrator,
// with the setting on.
func managesServer(t *testing.T) (*Server, func(who, method, u, body string) (int, string)) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"KB_ROOT": dir + "/kb", "INDEX_BASE": dir + "/ix", "GUFI_BIN": dir + "/no-gufi", "PW_CLI": dir + "/no-pw",
		"STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1", "STUDIO_WEB_DIST": dir + "/web", "HOME": dir + "/home",
		"PW_USER": "boss", "AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "STUDIO_CONFIG_FILE": dir + "/studio.env"}
	for _, d := range []string{env["KB_ROOT"], env["INDEX_BASE"], env["HOME"], env["STUDIO_WEB_DIST"]} {
		os.MkdirAll(d, 0o755)
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	s := NewWithApp(cfg, slog.New(slog.DiscardHandler), a, nil, nil)
	quietAtEnd(t, a)
	a.SetFolderState(app.FoldersOn)
	return s, func(who, method, u, body string) (int, string) {
		r := localRequest(method, u, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r = auth.WithUser(r, &auth.User{ID: who, Username: who})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
}

// TestManagesIsTheAdministratorsWithFolderPermissions: while the setting
// is on, what manages the shared library or its index is refused to
// everyone who does not administer the Studio, by the route table and
// again by the route itself where the table is made to let it through.
// People's own libraries are not touched by it.
func TestManagesIsTheAdministratorsWithFolderPermissions(t *testing.T) {
	s, do := managesServer(t)
	var patterns []string
	for p, e := range foldergate.Routes {
		if e.Reach == foldergate.Manages {
			patterns = append(patterns, p)
		}
	}
	sort.Strings(patterns)
	if len(patterns) < 40 {
		t.Fatalf("only %d Manages routes", len(patterns))
	}
	registered := map[string]bool{}
	for _, p := range muxPatterns(t, s.ported) {
		registered[p] = true
	}
	call := func(who, p string) (int, string) {
		method, _, _ := strings.Cut(p, " ")
		body := ""
		if method != "GET" {
			body = "{}"
		}
		return do(who, method, sample(p, foldergate.Routes[p], "kb").URL.Path, body)
	}
	lineTwo := 0
	for _, p := range patterns {
		if !registered[p] {
			continue
		}
		if code, out := call("ada", p); code != http.StatusForbidden || !strings.Contains(out, "only its administrators manage it") {
			t.Errorf("%s by a person who administers nothing: %d %.200s", p, code, out)
		}
		if code, out := call("boss", p); strings.Contains(out, "only its administrators manage it") {
			t.Errorf("%s by the administrator: %d %.200s", p, code, out)
		}
		// The table made to see nothing of the shared library: the route
		// refuses all the same.
		was := foldergate.Routes[p]
		e := was
		e.Target = foldergate.OwnPart
		foldergate.Routes[p] = e
		code, out := call("ada", p)
		foldergate.Routes[p] = was
		if code != http.StatusForbidden || !strings.Contains(out, "folders' permissions") {
			t.Errorf("%s let through by the table: %d %.200s", p, code, out)
		}
		lineTwo++
	}
	t.Logf("%d Manages routes, %d asked", len(patterns), lineTwo)
	// A person's own library is theirs to manage, as before.
	for _, u := range []string{"/api/libraries/u-own/name", "/api/libraries/u-own/skip"} {
		if code, out := do("ada", "PUT", u, "{}"); strings.Contains(out, "folders' permissions") {
			t.Errorf("%s, a library of the person's own: %d %.200s", u, code, out)
		}
	}
	// The index's state for everyone: no name, count or error.
	_, out := do("ada", "GET", "/api/index/status", "")
	var st map[string]any
	json.Unmarshal([]byte(out), &st)
	for k := range st {
		switch k {
		case "running", "indexed", "lastSweepAt", "sweepIntervalSec", "scan", "writes": // writes: of what they changed themselves
		default:
			t.Errorf("the index's state shows %s to a person who administers nothing: %.300s", k, out)
		}
	}
	if _, out := do("boss", "GET", "/api/index/status", ""); !strings.Contains(out, "lastChanges") {
		t.Errorf("the index's state for the administrator: %.300s", out)
	}
}

// TestCitedTellsNoClosedFileFromAMissingOne: a scope that names the shared
// library only with a character inside its id ("k\u200bb", "k\x00b") is
// not the shared library to the first line, which lets the request
// through; what keeps a file there that is closed from one that is not
// there is cited's own skip of the shared library where the request may
// not reach it. Both answer alike.
func TestCitedTellsNoClosedFileFromAMissingOne(t *testing.T) {
	s := gateServerWith(t, true)
	os.MkdirAll(s.App.Cfg.KBRoot, 0o755)
	if err := os.WriteFile(filepath.Join(s.App.Cfg.KBRoot, "closed-4471.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ask := func(lib string) (int, string) {
		b, _ := json.Marshal(map[string]any{"libraries": []string{lib}, "paths": []any{map[string]any{"path": "closed-4471.md"}, map[string]any{"path": "missing-4471.md"}}})
		r := localRequest("POST", "/api/libraries/cited", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r = auth.WithUser(r, &auth.User{ID: "zed", Username: "zed"})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, st := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		s.App.SetFolderState(st)
		for _, lib := range []string{"k\u200bb", "k\x00b", "k\u200b\u200bb"} {
			code, body := ask(lib)
			if code != http.StatusOK {
				t.Errorf("%v %q: the first line refused it (%d %s); the test asks what passes it", st, lib, code, body)
			}
			if strings.Contains(body, "closed-4471") {
				t.Errorf("%v %q: the closed file is told from the missing one: %s", st, lib, body)
			}
		}
	}
	// With the setting off, as before: the file is found.
	s.App.SetFolderState(app.FoldersOff)
	if _, body := ask("k\u200bb"); !strings.Contains(body, "closed-4471") {
		t.Errorf("setting off: %s", body)
	}
}
