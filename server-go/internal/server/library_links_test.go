package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A library with links: one to a file in it, and others that lead out of it
// and to the Studio's own files.
type linkBed struct {
	t                    *testing.T
	s                    *Server
	a                    *app.App
	kb, outside, ix, env string
}

const (
	farText   = "marlinquartz" // in the files outside the library
	stateText = "heronvault"   // in the Studio's own files
	nearText  = "plainotter"   // in the library
)

func newLinkBed(t *testing.T, signIn bool, more map[string]string) *linkBed {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("makes symbolic links")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &linkBed{t: t, kb: filepath.Join(dir, "kb"), outside: filepath.Join(dir, "outside"), ix: filepath.Join(dir, "ix"), env: filepath.Join(dir, "studio.env")}
	home := filepath.Join(dir, "home")
	put := func(p, text string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, rel string) {
		t.Helper()
		p := filepath.Join(b.kb, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(b.kb, "real", "in.md"), nearText+" in the library\n", 0o644)
	put(filepath.Join(b.kb, "docs", "own.md"), "# Own\n", 0o644)
	stl := "solid " + farText + "\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid x\n"
	for name, text := range map[string]string{"far.md": farText + " far\n", "far.html": "<p>" + farText + "</p>", "far.stl": stl,
		"far.yaml": "jobs:\n  " + farText + ":\n    steps: []\n", "far.pdf": string(onePagePDF()), "far.eml": "Subject: " + farText + "\n\n" + farText + "\n",
		"sub/deep.md": farText + " deep\n"} {
		put(filepath.Join(b.outside, name), text, 0o600)
	}
	put(filepath.Join(b.ix, "user-credentials.json"), `{"k":"`+stateText+`"}`, 0o600)
	put(filepath.Join(b.ix, "users", "x", "pw", "credentials.md"), stateText+"\n", 0o600)
	put(b.env, "KEY="+stateText+"\n", 0o600)
	put(filepath.Join(home, ".config", "pw", "credentials"), stateText+"\n", 0o600)
	link("../real/in.md", "docs/in.md")
	link(filepath.Join(b.kb, "real"), "docs/near")
	for _, n := range []string{"md", "html", "stl", "yaml", "pdf", "eml"} {
		link(filepath.Join(b.outside, "far."+n), "docs/far."+n)
	}
	link(b.outside, "docs/away")
	link(filepath.Join(b.kb, "docs", "far.md"), "docs/twice.md")
	link(filepath.Join(b.ix, "user-credentials.json"), "docs/vault.json")
	link(filepath.Join(b.ix, "users"), "docs/people")
	link(b.env, "docs/env.txt")
	link(filepath.Join(home, ".config", "pw", "credentials"), "docs/pw.txt")
	if runtime.GOOS == "linux" {
		link("/proc/self/environ", "docs/environ.txt")
	}
	link(filepath.Join(b.outside, "far.md"), "uploads/chat/far.md")
	link(filepath.Join(b.outside, "new.md"), "docs/dangling.md")

	env := map[string]string{"KB_ROOT": b.kb, "INDEX_BASE": b.ix, "GUFI_BIN": filepath.Join(dir, "no-gufi"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
		"HOST": "127.0.0.1", "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "STUDIO_CONFIG_FILE": b.env, "HOME": home, "PW_USER": "boss", "STUDIO_PROBE": stateText}
	if signIn {
		env["AUTH_JWKS_URL"] = "http://127.0.0.1:9/keys"
	}
	for k, v := range more {
		env[k] = v
	}
	os.MkdirAll(env["STUDIO_WEB_DIST"], 0o755)
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	b.a = app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	b.s = NewWithApp(cfg, slog.New(slog.DiscardHandler), b.a, nil, nil)
	// What a request began may still be writing as the test ends: it is
	// stopped, and the folder goes once nothing writes in it.
	t.Cleanup(func() {
		b.a.Drain("the test is over", time.Second)
		for end := time.Now().Add(10 * time.Second); os.RemoveAll(dir) != nil && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
		}
		// Anything still writing there after all is named, with when it
		// wrote, before the folder's own cleanup fails on it.
		time.Sleep(100 * time.Millisecond)
		var left []string
		filepath.Walk(dir, func(p string, st os.FileInfo, err error) error {
			if err == nil && p != dir {
				left = append(left, strings.TrimPrefix(p, dir)+" "+st.ModTime().Format("15:04:05.000"))
			}
			return nil
		})
		if len(left) > 0 {
			t.Logf("still written in the test's folder at %s, after it was removed: %q", time.Now().Format("15:04:05.000"), left)
		}
	})
	return b
}

// onePagePDF is a PDF whose only page shows nothing and whose title is farText.
func onePagePDF() []byte {
	return []byte("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]>>endobj\n4 0 obj<</Title(" + farText + ")>>endobj\ntrailer<</Root 1 0 R/Info 4 0 R>>\n%%EOF\n")
}

func (b *linkBed) as(who, method, u, ctype string, body []byte) (int, string) {
	b.t.Helper()
	r := httptest.NewRequest(method, u, bytes.NewReader(body))
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	if who != "" {
		r = auth.WithUser(r, &auth.User{ID: who, Username: who})
	}
	w := httptest.NewRecorder()
	b.s.ServeHTTP(w, r)
	out := w.Body.String()
	if z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len())); err == nil {
		for _, f := range z.File {
			rc, _ := f.Open()
			c, _ := io.ReadAll(rc)
			rc.Close()
			out += "\n[" + f.Name + "]\n" + string(c)
		}
	}
	return w.Code, out
}

func (b *linkBed) get(who, u string) (int, string) { b.t.Helper(); return b.as(who, "GET", u, "", nil) }

func (b *linkBed) json(who, method, u string, body any) (int, string) {
	b.t.Helper()
	j, _ := json.Marshal(body)
	return b.as(who, method, u, "application/json", j)
}

// reads is every route that answers with a library file, for the file at p.
func reads(p string) []string {
	e := url.QueryEscape(p)
	out := []string{"/api/kb/file?path=" + e, "/api/kb/raw?path=" + e, "/api/kb/download?path=" + e, "/api/kb/text?path=" + e, "/api/kb/stat?path=" + e,
		"/api/chat/attachments/" + base64.RawURLEncoding.EncodeToString([]byte(p)) + "/download"}
	switch filepath.Ext(p) {
	case ".html":
		out = append(out, "/api/kb/html?path="+e, "/api/kb/html?print=1&path="+e)
	case ".stl":
		out = append(out, "/api/kb/model?path="+e)
	case ".yaml":
		out = append(out, "/api/kb/dag?path="+e)
	case ".pdf":
		out = append(out, "/api/kb/pdf-info?path="+e, "/api/kb/pdf-page?page=1&path="+e)
	}
	return out
}

var farPaths = []string{"docs/far.md", "docs/far.html", "docs/far.stl", "docs/far.yaml", "docs/far.pdf", "docs/far.eml", "docs/away/far.md", "docs/away/sub/deep.md", "docs/twice.md"}

func ownPaths() []string {
	out := []string{"docs/vault.json", "docs/people/x/pw/credentials.md", "docs/env.txt", "docs/pw.txt"}
	if runtime.GOOS == "linux" {
		out = append(out, "docs/environ.txt")
	}
	return out
}

// Where people sign in, no route opens a file a link leads to outside the
// library, for its administrators either, and a link inside it opens.
func TestLinksOutOfTheLibraryAreNotOpenedWherePeopleSignIn(t *testing.T) {
	b := newLinkBed(t, true, nil)
	for _, who := range []string{"ada", "boss"} {
		for _, p := range append(append([]string{}, farPaths...), ownPaths()...) {
			for _, u := range reads(p) {
				if c, o := b.get(who, u); c < 400 || strings.Contains(o, farText) || strings.Contains(o, stateText) {
					t.Errorf("%s GET %s: %d %.120q", who, u, c, o)
				}
			}
		}
		for _, p := range []string{"docs/in.md", "docs/near/in.md"} {
			for _, u := range []string{"/api/kb/file?path=" + p, "/api/kb/raw?path=" + p, "/api/kb/download?path=" + p} {
				if c, o := b.get(who, u); c != 200 || !strings.Contains(o, nearText) {
					t.Errorf("%s GET %s: %d %.120q", who, u, c, o)
				}
			}
		}
		for _, u := range []string{"/api/kb/tree?path=docs/away", "/api/kb/tree?path=docs/people", "/api/kb/download?folder=1&path=docs", "/api/kb/download?folder=1&path=docs/away", "/api/kb/dirs"} {
			if c, o := b.get(who, u); strings.Contains(o, farText) || strings.Contains(o, stateText) || strings.Contains(o, "deep.md") || strings.Contains(o, `"x"`) {
				t.Errorf("%s GET %s: %d %.200q", who, u, c, o)
			}
		}
		for _, p := range []string{"docs/far.md", "docs/away", "docs/away/far.md", "docs/vault.json"} {
			c, o := b.json(who, "POST", "/api/kb/download-items", map[string]any{"items": []any{map[string]any{"path": p}, map[string]any{"path": "docs/own.md"}}})
			var got struct{ ID string }
			json.Unmarshal([]byte(o), &got)
			if got.ID != "" {
				c, o = b.get(who, "/api/kb/download-items/"+got.ID)
			}
			if strings.Contains(o, farText) || strings.Contains(o, stateText) {
				t.Errorf("%s zip of %s: %d %.200q", who, p, c, o)
			}
		}
	}
	// The listing names the link and says nothing of what it leads to.
	if _, o := b.get("ada", "/api/kb/tree?path=docs"); !strings.Contains(o, `"far.md"`) || strings.Contains(o, fmt.Sprintf(`"size":%d`, len(farText+" far\n"))) {
		t.Errorf("listing: %s", o)
	}
}

// A single-user Studio follows links, and never to its own files.
func TestLinksOfASingleUserStudio(t *testing.T) {
	b := newLinkBed(t, false, nil)
	for _, p := range farPaths {
		u := "/api/kb/raw?path=" + p
		if c, o := b.get("", u); c != 200 || !strings.Contains(o, farText) {
			t.Errorf("GET %s: %d %.120q", u, c, o)
		}
	}
	for _, p := range ownPaths() {
		for _, u := range reads(p) {
			if c, o := b.get("", u); c < 400 || strings.Contains(o, stateText) {
				t.Errorf("GET %s: %d %.120q", u, c, o)
			}
		}
	}
	if c, o := b.get("", "/api/kb/tree?path=docs/people"); strings.Contains(o, `"x"`) {
		t.Errorf("the Studio's folder listed: %d %s", c, o)
	}
}

// The Studio's own folder inside the library is no part of it, in any mode.
func TestTheStudiosOwnFolderInTheLibrary(t *testing.T) {
	for _, signIn := range []bool{false, true} {
		b := newLinkBed(t, signIn, nil)
		// The same library with its state in it.
		inside := filepath.Join(b.kb, "state")
		os.MkdirAll(inside, 0o755)
		for _, name := range []string{"user-credentials.json", "settings.json"} {
			os.WriteFile(filepath.Join(inside, name), []byte(`{"kbMission":"`+stateText+`"}`), 0o600)
		}
		env := map[string]string{"INDEX_BASE": inside, "KB_ROOT": b.kb}
		for k, v := range env {
			t.Setenv(k, v)
		}
		cfg := b.a.Cfg
		cfg.IndexBase, cfg.IndexDir = inside, inside
		b.a = app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
		b.s = NewWithApp(cfg, slog.New(slog.DiscardHandler), b.a, nil, nil)
		for _, u := range append(reads("state/user-credentials.json"), reads("state/settings.json")...) {
			if c, o := b.get("boss", u); c < 400 || strings.Contains(o, stateText) {
				t.Errorf("sign-in %v GET %s: %d %.120q", signIn, u, c, o)
			}
		}
		for _, u := range []string{"/api/kb/tree?path=", "/api/kb/tree?path=state", "/api/kb/dirs", "/api/kb/download?folder=1&path="} {
			if c, o := b.get("boss", u); strings.Contains(o, "user-credentials") || strings.Contains(o, `"state"`) || strings.Contains(o, stateText) {
				t.Errorf("sign-in %v GET %s: %d %.200q", signIn, u, c, o)
			}
		}
		for _, c := range [][3]string{
			{"DELETE", "/api/kb/file?path=state/settings.json", ""}, {"DELETE", "/api/kb/dir?path=state", ""},
			{"POST", "/api/kb/rename", `{"path":"state","name":"old"}`}, {"POST", "/api/kb/move", `{"paths":["state"],"dest":"docs"}`},
			{"POST", "/api/kb/copy", `{"paths":["state"],"dest":"docs"}`}, {"POST", "/api/kb/mkdir", `{"path":"state/more"}`}} {
			b.as("boss", c[0], c[1], "application/json", []byte(c[2]))
			if got, err := os.ReadFile(filepath.Join(inside, "settings.json")); err != nil || !strings.Contains(string(got), stateText) {
				t.Fatalf("sign-in %v %s %s: the Studio's settings are gone", signIn, c[0], c[1])
			}
			if _, err := os.Stat(filepath.Join(b.kb, "docs", "state")); err == nil {
				t.Fatalf("sign-in %v %s %s: copied", signIn, c[0], c[1])
			}
			if _, err := os.Stat(filepath.Join(inside, "more")); err == nil {
				t.Fatalf("sign-in %v %s: made", signIn, c[1])
			}
		}
	}
}

// Nothing is written, moved, renamed or deleted outside the library.
func TestWritesStayInTheLibrary(t *testing.T) {
	b := newLinkBed(t, true, nil)
	seen := func() string {
		var s strings.Builder
		filepath.Walk(b.outside, func(p string, st os.FileInfo, err error) error {
			if err == nil {
				c, _ := os.ReadFile(p)
				fmt.Fprintf(&s, "%s %v %q\n", p, st.Mode(), c)
			}
			return nil
		})
		return s.String()
	}
	before := seen()
	up := func(dir, name string) []byte {
		return []byte("--B\r\nContent-Disposition: form-data; name=\"file\"; filename=\"" + name + "\"\r\n\r\nnew\r\n--B--\r\n")
	}
	const form = "multipart/form-data; boundary=B"
	type call struct {
		method, u, ctype string
		body             []byte
	}
	j := "application/json"
	calls := []call{
		{"POST", "/api/kb/upload?index=0&dir=docs/away", form, up("", "a.txt")},
		{"POST", "/api/kb/upload?index=0&dir=docs/away/made", form, up("", "a.txt")},
		{"POST", "/api/kb/upload?index=0&dir=docs", form, up("", "far.md")},
		{"POST", "/api/kb/mkdir", j, []byte(`{"path":"docs/away/made"}`)},
		{"POST", "/api/kb/move", j, []byte(`{"paths":["docs/own.md"],"dest":"docs/away"}`)},
		{"POST", "/api/kb/move", j, []byte(`{"paths":["docs/away/far.md"],"dest":"real"}`)},
		{"POST", "/api/kb/copy", j, []byte(`{"paths":["docs/own.md"],"dest":"docs/away"}`)},
		{"POST", "/api/kb/copy", j, []byte(`{"paths":["docs/away/far.md"],"dest":"real"}`)},
		{"POST", "/api/kb/rename", j, []byte(`{"path":"docs/away/far.md","name":"gone.md"}`)},
		{"POST", "/api/kb/delete", j, []byte(`{"paths":["docs/away/far.md"]}`)},
		{"DELETE", "/api/kb/file?path=docs/away/far.html", "", nil},
		{"DELETE", "/api/kb/dir?path=docs/away/sub", "", nil},
		{"POST", "/api/kb/upload-parts", j, []byte(`{"dir":"docs/away","path":"big.bin","name":"big.bin","size":4}`)},
		{"PUT", "/api/kb/text", j, []byte(`{"path":"docs/away/new.txt","content":"x","create":true}`)},
		{"PUT", "/api/kb/text", j, []byte(`{"path":"docs/dangling.md","content":"x","create":true}`)},
		{"POST", "/api/kb/tags", j, []byte(`{"paths":["docs/away/far.md","docs/far.md"],"add":["seen"]}`)},
		{"DELETE", "/api/chat/attachments/" + base64.RawURLEncoding.EncodeToString([]byte("docs/away/far.md")), "", nil},
	}
	for _, c := range calls {
		code, o := b.as("boss", c.method, c.u, c.ctype, c.body)
		if now := seen(); now != before {
			t.Errorf("%s %s %s: %d %.160s\nchanged:\n%s", c.method, c.u, c.body, code, o, now)
			before = now
		}
	}
	// What was moved or copied in holds nothing from outside.
	if got, err := os.ReadFile(filepath.Join(b.kb, "real", "far.md")); err == nil {
		t.Errorf("a file from outside was brought in: %q", got)
	}
	if exec.Command("getfattr", "--version").Run() == nil {
		if out, _ := exec.Command("getfattr", "-d", filepath.Join(b.outside, "far.md")).Output(); strings.Contains(string(out), "seen") {
			t.Errorf("a label was written outside: %s", out)
		}
	}
	// A link inside the library still takes writes.
	if c, o := b.as("boss", "POST", "/api/kb/upload?index=0&dir=docs/near", form, up("", "b.txt")); c != 200 {
		t.Errorf("upload through a link inside: %d %s", c, o)
	} else if _, err := os.Stat(filepath.Join(b.kb, "real", "b.txt")); err != nil {
		t.Error(err)
	}
}

// notTried are routes this test leaves alone: they act on this host or the
// network, not on a library's files.
var notTried = regexp.MustCompile(`updates|reveal|/login|restart|quit|shutdown|exit|voice|install|/open|^(POST|PUT|DELETE) /api/(setup|access|index/location)|/stream`)

// Every route of the Studio, as the source registers them, given a link out
// of the library in every place a path could go.
func TestNoRouteGoesThroughALinkOutOfTheLibrary(t *testing.T) {
	// When it fails, for whatever reason, it says what each route
	// answered, in the order asked; this runs after the bed's cleanup.
	var answered []string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("what each route answered, in order:\n%s", strings.Join(answered, "\n"))
		}
	})
	b := newLinkBed(t, true, map[string]string{"PW_CLI": "/nonexistent/pw"})
	routes := map[string]bool{}
	re := regexp.MustCompile(`"((?:GET|POST|PUT|PATCH|DELETE) /[^"\s]+)"`)
	filepath.Walk("..", func(p string, st os.FileInfo, err error) error {
		if err == nil && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			src, _ := os.ReadFile(p)
			for _, m := range re.FindAllStringSubmatch(string(src), -1) {
				if !notTried.MatchString(m[1]) {
					routes[m[1]] = true
				}
			}
		}
		return nil
	})
	if len(routes) < 200 {
		t.Fatalf("found only %d routes", len(routes))
	}
	seen := func() string {
		var s strings.Builder
		filepath.Walk(b.outside, func(p string, st os.FileInfo, err error) error {
			if err == nil {
				c, _ := os.ReadFile(p)
				fmt.Fprintf(&s, "%s %v %x\n", p, st.Mode(), c)
			}
			return nil
		})
		return s.String()
	}
	before := seen()
	vault, _ := os.ReadFile(filepath.Join(b.ix, "user-credentials.json"))
	keep := filepath.Join(filepath.Dir(b.kb), "keep")
	if out, err := exec.Command("cp", "-a", b.kb, keep).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	wild := regexp.MustCompile(`\{[^}]*\}`)
	names := []string{"path", "file", "folder", "dir", "rel", "doc", "src", "source", "from", "to", "dest", "under", "subtree", "root", "name", "key", "item", "target"}
	for route := range routes {
		method, pattern, _ := strings.Cut(route, " ")
		for _, p := range []string{"docs/far.md", "docs/away", "docs/away/far.md", "docs/vault.json", "docs/environ.txt"} {
			if method != "GET" {
				os.RemoveAll(b.kb)
				exec.Command("cp", "-a", keep, b.kb).Run()
			}
			q, body := url.Values{}, map[string]any{"paths": []string{p}, "files": []string{p}, "items": []any{map[string]any{"path": p}}, "attachments": []any{map[string]any{"path": p}},
				"content": "written", "text": "written", "create": true, "add": []string{"seen"}, "body": "written"}
			for _, n := range names {
				q.Set(n, p)
				body[n] = p
			}
			id := "kb"
			if strings.Contains(pattern, "attachments") {
				id = base64.RawURLEncoding.EncodeToString([]byte(p))
			}
			u := wild.ReplaceAllString(pattern, id) + "?" + q.Encode()
			var j []byte
			if method != "GET" {
				j, _ = json.Marshal(body)
			}
			r := httptest.NewRequest(method, u, bytes.NewReader(j))
			r.Header.Set("Content-Type", "application/json")
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			w := httptest.NewRecorder()
			t0 := time.Now()
			b.s.ServeHTTP(w, auth.WithUser(r.WithContext(ctx), &auth.User{ID: "boss", Username: "boss"}))
			cancel()
			answered = append(answered, fmt.Sprintf("%s of %s: %d after %s, %.100q", route, p, w.Code, time.Since(t0).Round(time.Millisecond), w.Body.String()))
			if o := w.Body.String(); strings.Contains(o, farText) || strings.Contains(o, stateText) {
				t.Errorf("%s of %s: %d %.200q", route, p, w.Code, o)
			}
			if now := seen(); now != before {
				t.Errorf("%s of %s changed the folder outside: %d %.200q", route, p, w.Code, w.Body.String())
				before = now
			}
			if now, _ := os.ReadFile(filepath.Join(b.ix, "user-credentials.json")); !bytes.Equal(now, vault) {
				t.Errorf("%s of %s changed the Studio's own file", route, p)
				vault = now
			}
		}
	}
}

// Until the index is in step with the rule for links, the Query page gives
// its text to administrators alone, and says why.
func TestTheIndexsTextWaitsForTheRule(t *testing.T) {
	bin := "/opt/gufi/bin"
	if _, err := os.Stat(filepath.Join(bin, "gufi_query")); err != nil {
		t.Skip("no GUFI")
	}
	b := newLinkBed(t, true, map[string]string{"GUFI_BIN": bin, "QUERY_EXPORTERS": "everyone"})
	tree := filepath.Join(b.ix, "gufi", "kb")
	os.MkdirAll(filepath.Dir(tree), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), b.kb, filepath.Dir(tree)).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(tree, "docs", "db.db"),
		"CREATE VIRTUAL TABLE words USING fts5(tinode, fname, wordf); INSERT INTO words VALUES ('1', 'far.md', '"+farText+"');").CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	mark := func(applied string) {
		v, _ := json.Marshal(map[string]any{"folders": []string{}, "applied": applied})
		if err := os.WriteFile(filepath.Join(b.ix, app.LinksFile), v, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	text := []map[string]any{
		{"library": "kb", "sql": "SELECT fname, wordf FROM words"},
		{"library": "kb", "sql": "SELECT name FROM entries WHERE EXISTS (SELECT 1 FROM \"WORDS\" WHERE wordf LIKE 'marlin%')"},
		{"library": "kb", "sql": "SELECT c0 FROM words_content"},
		{"library": "kb", "sql": "SELECT ctext FROM gchunks"},
		{"library": "kb", "builder": map[string]any{"filters": []map[string]any{{"field": "text", "op": "match", "value": farText}}}},
		{"library": "all", "sql": "SELECT fname, wordf FROM words"},
	}
	ask := func(who, route string, body map[string]any) (int, string) {
		if route != "/api/query" {
			body = maps.Clone(body)
			body["destination"], body["name"] = "server", fmt.Sprintf("x%d.tsv", time.Now().UnixNano())
		}
		return b.json(who, "POST", route, body)
	}
	for _, applied := range []string{"", `{"hold":false,"allow":null}`} {
		mark(applied)
		for _, q := range text {
			code, out := ask("ada", "/api/query", q)
			if strings.Contains(out, farText) || strings.Contains(out, `"far.md"`) || !strings.Contains(out, "being updated") {
				t.Errorf("applied %q, %v: %d %.300s", applied, q, code, out)
			}
		}
		if code, out := ask("ada", "/api/query", map[string]any{"library": "kb", "sql": "SELECT name FROM entries"}); code != 200 || !strings.Contains(out, "own.md") {
			t.Errorf("names: %d %.300s", code, out)
		}
		if code, out := ask("boss", "/api/query", text[0]); code != 200 || !strings.Contains(out, farText) {
			t.Errorf("administrator: %d %.300s", code, out)
		}
		if code, out := ask("ada", "/api/query/export", text[0]); code == 200 || !strings.Contains(out, "being updated") {
			t.Errorf("export: %d %.300s", code, out)
		}
	}
	mark(reach.Rule())
	if code, out := ask("ada", "/api/query", text[0]); code != 200 || !strings.Contains(out, farText) {
		t.Errorf("once in step: %d %.300s", code, out)
	}
}

// sameMeaning finds every phrase the same.
type sameMeaning struct{}

func (sameMeaning) Present() bool { return true }
func (sameMeaning) Embed(context.Context, []string) ([][]byte, error) {
	b := make([]byte, 384*4)
	binary.LittleEndian.PutUint32(b[7*4:], math.Float32bits(1))
	return [][]byte{b}, nil
}

// Until the index is in step with the rule for links, search does not show
// the text it has of a link, in words or by meaning, nor once the link is
// gone or a file is in its place.
func TestSearchWaitsForTheRule(t *testing.T) {
	bin := "/opt/gufi/bin"
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), ":memory:", "CREATE VIRTUAL TABLE v USING vec0(a float[2]);").CombinedOutput(); err != nil || len(out) > 0 {
		t.Skip("no GUFI with vectors")
	}
	b := newLinkBed(t, true, map[string]string{"GUFI_BIN": bin})
	engine := search.Of(b.a)
	engine.Embed = sameMeaning{}
	tree := filepath.Join(b.ix, "gufi", "kb")
	os.MkdirAll(filepath.Dir(tree), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), b.kb, filepath.Dir(tree)).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	vec := make([]string, 384)
	for i := range vec {
		vec[i] = "0"
	}
	vec[7] = "1"
	v := "[" + strings.Join(vec, ",") + "]"
	text := func(name string) string {
		return "CASE " + name + " WHEN 'own.md' THEN 'ownmarker " + farText + "' ELSE '" + farText + " zebrafinch' END"
	}
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(tree, "docs", "db.db"),
		"CREATE VIRTUAL TABLE words USING fts5(tinode, fname, wordf); INSERT INTO words SELECT inode, name, "+text("name")+" FROM entries WHERE name IN ('far.md', 'own.md');"+
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);"+
			"INSERT INTO gchunks SELECT row_number() OVER (), inode, name, 0, "+text("name")+", name FROM entries WHERE name IN ('far.md', 'own.md');"+
			"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]); INSERT INTO gvec VALUES (1, '"+v+"'), (2, '"+v+"');"+
			"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('minilm-l6-mean-int8');").CombinedOutput(); err != nil || strings.Contains(string(out), "rror") {
		t.Fatalf("%s %v", out, err)
	}
	mark := func(applied string) {
		v, _ := json.Marshal(map[string]any{"folders": []string{}, "applied": applied})
		if err := os.WriteFile(filepath.Join(b.ix, app.LinksFile), v, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Each way text is asked for, with what it answered.
	ways := map[string]func() string{
		"search":            func() string { _, out := b.get("ada", "/api/search?q="+farText); return out },
		"search by meaning": func() string { _, out := b.get("ada", "/api/search?q=something+quite+different"); return out },
		"indexed text": func() string {
			far := engine.IndexedTextState(t.Context(), tree, "docs", "far.md")
			own := engine.IndexedTextState(t.Context(), tree, "docs", "own.md")
			return far.Text + own.Text
		},
		"the vector tables": func() string {
			hits, err := engine.SearchVector(t.Context(), "something quite different", 10, tree)
			return fmt.Sprintf("%+v %v", hits, err)
		},
		"words and names": func() string {
			hits, _, err := engine.SearchWordsAndNames(t.Context(), farText, 10, 10, tree)
			return fmt.Sprintf("%+v %v", hits, err)
		},
	}
	far := filepath.Join(b.kb, "docs", "far.md")
	check := func(when string, shown bool) {
		t.Helper()
		for how, ask := range ways {
			out := ask()
			if got := strings.Contains(out, "zebrafinch"); got != shown {
				t.Errorf("%s, %s: the link's text is shown %v: %.600s", when, how, got, out)
			}
			if !strings.Contains(out, "ownmarker") {
				t.Errorf("%s, %s: the library's own text is not shown: %.600s", when, how, out)
			}
		}
	}
	mark("")
	check("the link there", false)
	if err := os.Remove(far); err != nil {
		t.Fatal(err)
	}
	check("the link gone", false)
	if err := os.WriteFile(far, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("a file in its place", false)
	if err := os.Rename(filepath.Join(b.kb, "docs"), filepath.Join(b.kb, "old")); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(b.kb, "docs"), 0o755)
	os.WriteFile(filepath.Join(b.kb, "docs", "own.md"), []byte("x"), 0o644)
	check("its folder moved", false)
	os.WriteFile(far, []byte("mine\n"), 0o644)
	mark(reach.Rule())
	check("once in step", true)
}
