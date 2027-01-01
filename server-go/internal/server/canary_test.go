package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/semanticmap/semanticmaptest"
)

// canaryMark is in every name and text planted in the shared library, and
// in the state made from it before the setting was turned on.
const canaryMark = "zqcanary"

// canaryLivePaths are the paths the live socket reads on its own for an
// open page (internal/live).
var canaryLivePaths = []string{"/healthz", "/api/ai/health", "/api/chat/pwcode/here", "/api/chat/pwcode/names", "/api/delegated", "/api/fleet",
	"/api/index/status", "/api/kb/stat", "/api/kb/stats", "/api/kb/tree", "/api/libraries", "/api/me/platform-sign-in", "/api/notices", "/api/runs",
	"/api/sessions", "/api/settings/mcp-servers", "/api/transfers", "/api/transfers/summary", "/api/user-libraries", "/api/user-libraries/known", "/api/version", "/api/whoami",
	"/api/workflows/runs", "/api/workflows/collection"}

// TestCanaryWithFolderPermissions: marked names and text in the shared
// folder, and state made from them by another person before the setting
// was on (a chat, saved queries, index runs and their log, denied folders,
// history). With the setting on, a signed-in person who administers
// nothing asks every GET route, with and without the shared library
// named, and the paths the live socket reads on its own: no answer holds
// the mark. As pieces are built, the person's own folders will be open to
// them and this test says which marks they may see.
func TestCanaryWithFolderPermissions(t *testing.T) {
	s, a, as := newCanaryBed(t)

	// With the setting on, and where it is not known whether it is on.
	for _, state := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		a.SetFolderState(state)
		t.Run(map[app.FolderState]string{app.FoldersOn: "on", app.FoldersNotKnown: "not known"}[state], func(t *testing.T) {
			shows := map[string]string{}
			asked := 0
			ask := func(label, u string) {
				code, out := as("eve", "GET", u, "", nil)
				asked++
				q := ""
				if i := strings.Index(u, "?"); i >= 0 {
					q, _ = url.QueryUnescape(u[i:])
				}
				if b := strings.ReplaceAll(strings.ReplaceAll(out, u, ""), q, ""); strings.Contains(b, canaryMark) {
					i := strings.Index(b, canaryMark)
					shows[label] = strings.TrimSpace(b[max(0, i-80):min(len(b), i+40)]) + " (" + http.StatusText(code) + ")"
				}
			}
			for _, p := range muxPatterns(t, s.ported) {
				if !strings.HasPrefix(p, "GET ") || strings.Contains(p, "socket") || strings.HasSuffix(p, "/ws") || p == "GET /api/live" ||
					strings.Contains(p, "events") || strings.Contains(p, "feed") || strings.Contains(p, "/stream") {
					continue
				}
				e := foldergate.Routes[p]
				base := sample(p, e, "kb").URL.Path
				// The last asks about another library, which the first line lets
				// through: a route that reads the shared library whatever it is
				// asked must refuse it itself.
				for _, q := range []string{"", "?library=kb", "?library=all", "?path=" + canaryMark + "-dir", "?id=" + canaryMark + "&name=" + canaryMark + "&path=" + canaryMark + "-top.md",
					"?library=u-other&path=" + canaryMark + "-dir/workflow.yaml"} {
					ask(p+q, base+q)
				}
			}
			live := "/api/live/read?"
			for i, p := range canaryLivePaths {
				if i > 0 {
					live += "&"
				}
				live += "p=" + url.QueryEscape(p)
			}
			ask("GET /api/live/read (every path the socket reads)", live)
			labels := make([]string, 0, len(shows))
			for l := range shows {
				labels = append(labels, l)
			}
			sort.Strings(labels)
			for _, l := range labels {
				t.Errorf("%s shows the mark: ...%s", l, shows[l])
			}
			if asked < 900 {
				t.Errorf("only %d requests asked", asked)
			}
			t.Logf("%d requests", asked)
		})
	}
}

// TestCanaryOpenToThePerson is the canary's other half, on the system's
// GUFI: with the setting on, a person who administers nothing asks every
// GET route, named five ways, and the paths the live socket reads. Marks
// in folders closed to them (closed to listing, or to listing and entering)
// show in no answer; marks in a folder they may open do show in the reads
// built to read the shared library as them.
func TestCanaryOpenToThePerson(t *testing.T) {
	gufi := os.Getenv("STUDIO_GUFI_BIN")
	if gufi == "" {
		gufi = "/opt/gufi/bin"
	}
	for _, tool := range []string{"gufi_query", "gufi_dir2index"} {
		if _, err := os.Stat(filepath.Join(gufi, tool)); err != nil {
			t.Skipf("no %s in %s", tool, gufi)
		}
	}
	if os.Geteuid() == 0 {
		t.Skip("folder modes do not hold for root")
	}
	const closed, open = "zqclosedmark", "zqopenmark"
	// Where it can, the person's commands run as an account of their own
	// (a bare uid, no account made), so the folders closed to them stay
	// open to the Studio's account, as on a system; else as the Studio's,
	// with the folders closed to both.
	other := exec.Command("sudo", "-n", "setpriv", "--version").Run() == nil
	dir := t.TempDir()
	if other {
		d, err := os.MkdirTemp("", "canary")
		if err != nil {
			t.Fatal(err)
		}
		os.Chmod(d, 0o755)
		dir = d
		t.Cleanup(func() { os.RemoveAll(d) })
	}
	kbRoot, ix, home := filepath.Join(dir, "kb"), filepath.Join(dir, "ix"), filepath.Join(dir, "home")
	spawn := filepath.Join(dir, "spawn")
	run := "exec bash -c \"$2\""
	if other {
		run = "exec sudo -n setpriv --reuid=60001 --regid=60001 --clear-groups env -i PATH=/usr/bin:/bin HOME=/tmp bash -c \"$2\""
	}
	t.Logf("the person runs as another account: %v", other)
	os.WriteFile(spawn, []byte("#!/bin/sh\n"+run+"\n"), 0o755)
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "GUFI_BIN": gufi, "PW_CLI": filepath.Join(dir, "no-pw"),
		"STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1", "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "HOME": home,
		"PW_USER": "boss", "AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "STUDIO_CONFIG_FILE": filepath.Join(dir, "studio.env"),
		"STUDIO_HOME_CLUSTER": "pw://boss/home", "STUDIO_REMOTE_SPAWN": spawn, "PW_API_KEY": "studio-key"}
	for _, d := range []string{kbRoot, ix, home, env["STUDIO_WEB_DIST"]} {
		os.MkdirAll(d, 0o755)
	}
	// Another library of the deployment's, with files of its own.
	docs, docsIx := filepath.Join(dir, "docs"), filepath.Join(dir, "docs-index")
	for _, f := range []string{"plan/one.md", "only-here.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(docs, f)), 0o755)
		os.WriteFile(filepath.Join(docs, f), []byte("# docs\n"), 0o644)
	}
	os.MkdirAll(docsIx, 0o755)
	os.WriteFile(filepath.Join(docsIx, "db.db"), nil, 0o644)
	os.WriteFile(filepath.Join(ix, "libraries.json"), []byte(`[{"id":"docs","label":"Field docs","indexRoot":"`+docsIx+`","sourceRoot":"`+docs+`"}]`), 0o644)
	for k, v := range env {
		t.Setenv(k, v)
	}
	const closedWord, closedLabel, openLabel = "zqclosedword", "zqclosedlabel", "zqopenlabel"
	text := []byte("# " + closed + " " + closedWord + " text\n")
	for _, f := range []string{closed + "-a/" + closed + "-1.md", closed + "-a/inner/" + closed + "-2.yaml", closed + "-b/" + closed + "-3.md"} {
		p := filepath.Join(kbRoot, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, text, 0o644)
	}
	for _, f := range []string{open + "/" + open + "-1.md", open + "/sub/" + open + "-2.md"} {
		p := filepath.Join(kbRoot, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("# "+open+" text\n"), 0o644)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-n", "2", kbRoot, filepath.Dir(cfg.GufiIndex)).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: kbRoot, Index: cfg.GufiIndex, Cache: filepath.Join(dir, "extract"), Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	// -a: closed to listing and entering; -b: may be entered, not listed,
	// with its files closed to reading (a file there opened by its exact
	// name is POSIX's to allow; TestSharedLibraryReadAsThePerson).
	if !other {
		os.Chmod(filepath.Join(kbRoot, closed+"-b", closed+"-3.md"), 0)
	}
	modes := map[string]os.FileMode{closed + "-a": 0, closed + "-b": 0o311}
	if other {
		modes = map[string]os.FileMode{closed + "-a": 0o700, closed + "-b": 0o711}
		os.Chmod(filepath.Join(kbRoot, closed+"-b", closed+"-3.md"), 0o600)
	}
	for d, m := range modes {
		os.Chmod(filepath.Join(kbRoot, d), m)
		os.Chmod(filepath.Join(cfg.GufiIndex, d), m)
	}
	t.Cleanup(func() {
		for d := range modes {
			os.Chmod(filepath.Join(kbRoot, d), 0o755)
			os.Chmod(filepath.Join(cfg.GufiIndex, d), 0o755)
		}
	})
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	s := NewWithApp(cfg, slog.New(slog.DiscardHandler), a, nil, nil)
	quietAtEnd(t, a)
	a.Providers.SignInKey = func(owner string) string { return owner + "-key" }
	// Labels, put on by the Studio: on a closed file and on an open one.
	if other {
		kb.Default.Tags.Overlay.Set(closed+"-a/"+closed+"-1.md", []string{closedLabel})
		kb.Default.Tags.Overlay.Set(open+"/"+open+"-1.md", []string{openLabel})
		kb.Default.Tags.Invalidate(t.Context())
	}
	// Setting off, the closed word is found: the index has its text.
	a.SetFolderState(app.FoldersOff)
	{
		r := auth.WithUser(httptest.NewRequest("GET", "/api/search?q="+closedWord, nil), &auth.User{ID: "ada", Username: "ada"})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), closed) {
			t.Fatalf("setting off, the closed word is not found, so the canary would prove nothing: %d %.300s", w.Code, w.Body.String())
		}
	}
	a.SetFolderState(app.FoldersOn)

	// The index's own record of the closed folders, made as an
	// administrator: a sync that finds a change there, a file it fails to
	// read, and a job left running.
	adminDo := func(method, u, body string) (int, string) {
		r := auth.WithUser(httptest.NewRequest(method, u, strings.NewReader(body)), &auth.User{ID: "boss", Username: "boss"})
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	os.WriteFile(filepath.Join(kbRoot, closed+"-a", closed+"-new.md"), text, 0o644)
	os.WriteFile(filepath.Join(kbRoot, closed+"-a", closed+"-fail.md"), text, 0)
	t.Cleanup(func() { os.Chmod(filepath.Join(kbRoot, closed+"-a", closed+"-fail.md"), 0o644) })
	code, out := adminDo("POST", "/api/index/sweep", "{}")
	t.Logf("boss's sync: %d %.300s", code, out)
	code, out = adminDo("POST", "/api/index/job", `{"path":"`+closed+`-a"}`)
	t.Logf("boss's job: %d %.300s", code, out)
	// Its id, and those beside it: a start begins its ids at a place of
	// its own, so 1, 2 and 3 are no job of this one's.
	var bossJob struct{ ID int }
	if err := json.Unmarshal([]byte(out), &bossJob); err != nil || bossJob.ID == 0 {
		t.Fatalf("the boss's job: %v %.300s", err, out)
	}
	jobIDs := []string{strconv.Itoa(bossJob.ID - 1), strconv.Itoa(bossJob.ID), strconv.Itoa(bossJob.ID + 1)}
	_, out = adminDo("GET", "/api/index/status", "")
	if !strings.Contains(out, closed) {
		t.Logf("the index's status names no closed folder even to an administrator: %.600s", out)
	}

	answer := func(u string) (int, string) {
		r := auth.WithUser(httptest.NewRequest("GET", u, nil), &auth.User{ID: "ada", Username: "ada"})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	shows := map[string]string{}
	asked := 0
	ask := func(label, u string) {
		code, out := answer(u)
		asked++
		// What the person asked is said back to them (the path, its last
		// part): that is no mark.
		b := out
		if i := strings.Index(u, "?"); i >= 0 {
			v, _ := url.ParseQuery(u[i+1:])
			for _, vs := range v {
				for _, x := range vs {
					b = strings.ReplaceAll(strings.ReplaceAll(b, x, ""), path.Base(x), "")
				}
			}
		}
		if strings.Contains(b, closed) {
			i := strings.Index(b, closed)
			shows[label] = strings.TrimSpace(b[max(0, i-80):min(len(b), i+40)]) + " (" + http.StatusText(code) + ")"
		}
	}
	// Every search form, and the labels: a closed name, word or label in
	// no answer. The query's own values are taken out of an answer first,
	// as above, so none of them is a part of the mark.
	searches := []string{"q=" + closedWord, "q=" + closedWord + "&library=all", "q=" + closedWord + "&library=kb&library=docs",
		"q=3.md", "q=" + closedWord + "+text", "q=text&name=-1", "q=text&text=" + closedWord, "q=text&tags=" + closedLabel,
		"q=" + closedWord + "&tags=" + closedLabel + "&library=all"}
	askAll := func(blanked string) {
		for _, p := range muxPatterns(t, s.ported) {
			if !strings.HasPrefix(p, "GET ") || strings.Contains(p, "socket") || strings.HasSuffix(p, "/ws") || p == "GET /api/live" ||
				strings.Contains(p, "events") || strings.Contains(p, "feed") || strings.Contains(p, "/stream") {
				continue
			}
			base := sample(p, foldergate.Routes[p], "kb").URL.Path
			for _, q := range []string{"", "?library=kb", "?path=" + closed + "-a", "?path=" + closed + "-b&count=1", "?path=" + closed + "-b/" + closed + "-3.md"} {
				ask(p+q, base+q)
			}
		}
		live := "/api/live/read?"
		for i, p := range canaryLivePaths {
			if i > 0 {
				live += "&"
			}
			live += "p=" + url.QueryEscape(p)
		}
		ask("GET /api/live/read (every path the socket reads)", live)
		for _, id := range jobIDs {
			ask("GET /api/index/job/"+id, "/api/index/job/"+id)
		}
		// What changes the index, asked by the person: refused, and naming
		// nothing.
		for _, u := range []string{"/api/index/sweep", "/api/index/cancel", "/api/index/job/" + jobIDs[1] + "/cancel"} {
			r := auth.WithUser(httptest.NewRequest("POST", u, strings.NewReader("{}")), &auth.User{ID: "ada", Username: "ada"})
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			asked++
			if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), closed) {
				t.Errorf("POST %s by the person: %d %.200s", u, w.Code, w.Body.String())
			}
		}
		for _, q := range searches {
			ask("GET /api/search?"+q+blanked, "/api/search?"+q)
		}
		ask("GET /api/tags"+blanked, "/api/tags")
	}
	askAll("")
	labels := make([]string, 0, len(shows))
	for l := range shows {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	for _, l := range labels {
		t.Errorf("%s shows a mark from a folder closed to the person: ...%s", l, shows[l])
	}
	if asked < 900 {
		t.Errorf("only %d requests asked", asked)
	}

	// The second line: with every route's table entry blanked, the first
	// line closes each request, and what each route reaches must refuse
	// the shared library itself; nothing closed shows either.
	saved := map[string]foldergate.Entry{}
	for p, e := range foldergate.Routes {
		saved[p] = e
		foldergate.Routes[p] = foldergate.Entry{}
	}
	shows = map[string]string{}
	before := asked
	askAll(" (entry blanked)")
	for p, e := range saved {
		foldergate.Routes[p] = e
	}
	labels = labels[:0]
	for l := range shows {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	for _, l := range labels {
		t.Errorf("%s shows a mark from a folder closed to the person: ...%s", l, shows[l])
	}
	t.Logf("%d requests with every entry blanked", asked-before)

	// What they may open shows.
	for _, u := range []string{"/api/kb/tree", "/api/kb/tree?path=" + open, "/api/kb/tree?path=" + open + "/sub",
		"/api/kb/file?path=" + open + "/" + open + "-1.md", "/api/kb/raw?path=" + open + "/" + open + "-1.md",
		"/api/kb/download?path=" + open + "/sub/" + open + "-2.md", "/api/kb/details?path=" + open + "/sub&count=1"} {
		code, out := answer(u)
		body := strings.ReplaceAll(out, u, "")
		if q := strings.Index(u, "?"); q >= 0 {
			uq, _ := url.QueryUnescape(u[q:])
			body = strings.ReplaceAll(body, uq, "")
		}
		if code != 200 || !strings.Contains(body, open) {
			t.Errorf("%s does not show what the person may open: %d %.200s", u, code, out)
		}
	}
	if code, out := answer("/api/search?q=" + open); code != 200 || !strings.Contains(strings.ReplaceAll(out, `"`+open+`"`, ""), open+"/") {
		t.Errorf("search does not find what the person may open: %d %.300s", code, out)
	}
	if code, out := answer("/api/tags"); other && (code != 200 || !strings.Contains(out, openLabel) || strings.Contains(out, closedLabel)) {
		t.Errorf("label counts as the person: %d %.300s", code, out)
	}
	if code, out := answer("/api/kb/stat?path=" + open + "/" + open + "-1.md"); code != 200 {
		t.Errorf("stat of a file the person may open: %d %.200s", code, out)
	}
	t.Logf("%d requests", asked)
}

// asFunc asks the server as a person: method, url, content type, body.
type asFunc func(who, method, u, ctype string, body []byte) (int, string)

// newCanaryBed is a signed-in Studio (boss administers it) whose shared
// library holds canaryMark in names and text, with state made from it
// before the setting was on, and a meaning map of it naming the mark.
func newCanaryBed(t *testing.T) (*Server, *app.App, asFunc) {
	t.Helper()
	dir := t.TempDir()
	kbRoot, ix, home := filepath.Join(dir, "kb"), filepath.Join(dir, "ix"), filepath.Join(dir, "home")
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "GUFI_BIN": filepath.Join(dir, "no-gufi"), "PW_CLI": filepath.Join(dir, "no-pw"),
		"STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1", "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "HOME": home,
		"PW_USER": "boss", "AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "STUDIO_CONFIG_FILE": filepath.Join(dir, "studio.env")}
	for _, d := range []string{kbRoot, ix, home, env["STUDIO_WEB_DIST"]} {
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

	text := []byte("---\nname: " + canaryMark + "text\ndescription: " + canaryMark + "text\n---\n# " + canaryMark + "text\n")
	for _, f := range []string{
		"CLAUDE.md", "AGENTS.md", "README.md", canaryMark + "-top.md", canaryMark + "-dir/inner.md", canaryMark + "-dir/workflow.yaml",
		"workflows/" + canaryMark + "/workflow.yaml", "workflows/" + canaryMark + "/README.md",
		".agents/" + canaryMark + ".md", ".agents/skills/" + canaryMark + "/SKILL.md", "personas/" + canaryMark + ".md",
		"skills/" + canaryMark + "/SKILL.md", "uploads/chat/" + canaryMark + ".txt", "chats/" + canaryMark + ".md", "tools/" + canaryMark + ".md",
	} {
		p := filepath.Join(kbRoot, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, text, 0o644)
	}
	// State from before the setting, as files the Studio keeps.
	for f, body := range map[string]string{
		"index-runs.json":            `[{"at":"2026-12-01T00:00:00Z","files":1,"note":"` + canaryMark + `-dir"}]`,
		"denied.json":                `["` + canaryMark + `-dir/closed"]`,
		"history/2026-12-01.jsonl":   `{"path":"` + canaryMark + `-top.md","op":"add"}` + "\n",
		"remote-previews/README.txt": canaryMark,
	} {
		p := filepath.Join(ix, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o600)
	}
	as := func(who, method, u, ctype string, body []byte) (int, string) {
		r := httptest.NewRequest(method, u, bytes.NewReader(body))
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		r = auth.WithUser(r, &auth.User{ID: who, Username: who})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	// Made by another person with the setting off.
	for _, c := range []struct{ method, u, body string }{
		{"POST", "/api/query/saved", `{"name":"` + canaryMark + ` saved","payload":{"path":"` + canaryMark + `-dir"}}`},
		{"POST", "/api/chat/conversations", `{"title":"` + canaryMark + ` chat","library":["kb"]}`},
	} {
		if code, out := as("ada", c.method, c.u, "application/json", []byte(c.body)); code >= 300 {
			t.Logf("setting up %s %s: %d %.120s", c.method, c.u, code, out)
		}
	}
	// An index with passages by meaning, one folder named with the mark,
	// from which a map can be made.
	semanticmaptest.WriteIndex(t, cfg.GufiIndex, map[string]int{canaryMark + "-dir": 0, "open": 10}, 6)
	// A meaning map of the shared library, made before the setting was on.
	mapDir := filepath.Join(cfg.IndexDir, "semantic-map")
	os.MkdirAll(mapDir, 0o755)
	os.WriteFile(filepath.Join(mapDir, "overview.json"), []byte(`{"version":3,"available":true,"files":1,"shown":1,"clusters":[{"c":0,"label":"`+canaryMark+`-dir","folder":"`+canaryMark+`-dir","terms":[],"count":1,"x":0.5,"y":0.5}]}`), 0o644)
	os.WriteFile(filepath.Join(mapDir, "cluster-0.json"), []byte(`{"c":0,"label":"`+canaryMark+`-dir","count":1,"offset":0,"points":[{"p":"`+canaryMark+`-dir/inner.md","x":0.5,"y":0.5,"z":0.5}]}`), 0o644)
	return s, a, as
}
