package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// asPersonSpawn stands in for pw ssh to the shared library's system: it
// notes the key each command came with, and runs it here for ada and boss,
// answers for the others with the pw CLI's own messages (cmd/cli), or
// with one it does not name.
const asPersonSpawn = `#!/bin/sh
printf '%s\n' "$PW_API_KEY" >> "$SPAWN_LOG"
e() { echo "2026-12-22T00:00:00Z [ERROR] $1" >&2; exit 1; }
case "$PW_API_KEY" in
ada-key|boss-key) exec bash -c "$2" ;;
odd-key|oddboss-key) echo "odd trouble in /var/spool/zqodd" >&2; exit 1 ;;
gwen-key) echo "Error: you are not allowed to access cluster home" >&2; exit 1 ;;
hang-key) exec sleep 20 ;;
gone-key) e "Cluster not found" ;;
noacct-key) e "Cluster SSH username is not set" ;;
stopped-key) e "Cluster is not running" ;;
expired-key) e "Unauthorized" ;;
far-key) e 'failed to get auth session: Get "https://platform.test/api/auth/session": dial tcp: lookup platform.test: no such host' ;;
handshake-key) e "failed to start SSH connection: ssh: handshake failed: ssh: unable to authenticate, attempted methods [none publickey], no supported methods remain" ;;
*) echo "ssh: connect to host home port 22: Connection refused" >&2; exit 255 ;;
esac
`

// personBed is the shared library on a stand-in for its system, read as
// each person through asPersonSpawn, with the setting on. Its folders and
// files are those of TestSharedLibraryReadAsThePerson.
type personBed struct {
	t                     *testing.T
	s                     *Server
	a                     *app.App
	cfg                   config.Config
	dir, kbRoot, ix, gufi string
	spawn, spawnLog       string
	keys                  map[string]string
}

// newPersonBed makes a personBed, or skips where the GUFI tools are not
// installed or the test runs as root.
func newPersonBed(t *testing.T) *personBed {
	t.Helper()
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
	dir := t.TempDir()
	kbRoot, ix, home := filepath.Join(dir, "kb"), filepath.Join(dir, "ix"), filepath.Join(dir, "home")
	spawn, spawnLog := filepath.Join(dir, "spawn"), filepath.Join(dir, "spawn.log")
	os.WriteFile(spawn, []byte(asPersonSpawn), 0o755)
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "GUFI_BIN": gufi, "PW_CLI": filepath.Join(dir, "no-pw"),
		"STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1", "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "HOME": home,
		"PW_USER": "boss", "AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "STUDIO_CONFIG_FILE": filepath.Join(dir, "studio.env"),
		"STUDIO_HOME_CLUSTER": "pw://boss/home", "STUDIO_REMOTE_SPAWN": spawn, "STUDIO_ADMINS": "oddboss", "SPAWN_LOG": spawnLog, "PW_API_KEY": "studio-key"}
	for _, d := range []string{kbRoot, ix, home, env["STUDIO_WEB_DIST"]} {
		os.MkdirAll(d, 0o755)
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	files := map[string]string{
		"open/alpha.md":       "alpha text",
		"open/closedfile.md":  "closed text",
		"nolist/secretx.md":   "secret text",
		"blind/hiddenx.md":    "blind text",
		"top.md":              "top text",
		"open/sub/beta.md":    "beta text",
		"open/sub/gamma.yaml": "a: 1",
		"shutfirst/a.md":      "first text",
		"shutfirst/b.md":      "second text",
		"shutall/a.md":        "first shut text",
		"shutall/b.md":        "second shut text",
	}
	for f, body := range files {
		p := filepath.Join(kbRoot, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-n", "2", kbRoot, filepath.Dir(cfg.GufiIndex)).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	// As the index would be for a person outside the folder's group: the
	// folder closed to listing, in the files and in the index, and a file
	// closed to reading.
	// "blind" may be entered but not listed (--x): its names are not
	// shown, and a file in it is opened by its exact name, as POSIX lets.
	for p, mode := range map[string]os.FileMode{"nolist": 0, "blind": 0o311} {
		os.Chmod(filepath.Join(kbRoot, p), mode)
		os.Chmod(filepath.Join(cfg.GufiIndex, p), mode)
	}
	os.Chmod(filepath.Join(kbRoot, "open/closedfile.md"), 0)
	os.Chmod(filepath.Join(kbRoot, "shutfirst/a.md"), 0)
	os.Chmod(filepath.Join(kbRoot, "shutall/a.md"), 0)
	os.Chmod(filepath.Join(kbRoot, "shutall/b.md"), 0)
	t.Cleanup(func() {
		for _, p := range []string{"nolist", "blind"} {
			os.Chmod(filepath.Join(kbRoot, p), 0o755)
			os.Chmod(filepath.Join(cfg.GufiIndex, p), 0o755)
		}
	})

	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	s := NewWithApp(cfg, slog.New(slog.DiscardHandler), a, nil, nil)
	// What a request starts in the background (the registry's probes and
	// counts write library-caps.json) ends before the folders go, as at
	// the server's stop.
	quietAtEnd(t, a)
	keys := map[string]string{"ada": "ada-key", "boss": "boss-key", "frank": "frank-key"}
	for _, who := range []string{"gone", "noacct", "handshake", "stopped", "expired", "far", "odd", "oddboss", "gwen", "hang"} {
		keys[who] = who + "-key"
	}
	a.Providers.SignInKey = func(owner string) string { return keys[owner] }
	a.SetFolderState(app.FoldersOn)

	b := &personBed{t: t, s: s, a: a, cfg: cfg, dir: dir, kbRoot: kbRoot, ix: ix, gufi: gufi, spawn: spawn, spawnLog: spawnLog, keys: keys}
	return b
}

// as is the answer to a GET of u by who, checked to hold nothing of where
// the shared library is on its system.
func (b *personBed) as(who, u string) (int, string) {
	t, s, kbRoot, ix := b.t, b.s, b.kbRoot, b.ix
	{
		r := httptest.NewRequest("GET", u, nil)
		r = auth.WithUser(r, &auth.User{ID: who, Username: who})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		// Where the shared library is on its system is never handed to a
		// person reading it.
		if out := w.Body.String(); strings.Contains(out, kbRoot) || strings.Contains(out, ix) {
			t.Errorf("%s %s holds where the shared library is: %.300s", who, u, out)
		}
		return w.Code, w.Body.String()
	}
}

// names is what the tree shows who at rel.
func (b *personBed) names(who, rel string) []string {
	{
		code, out := b.as(who, "/api/kb/tree?path="+rel)
		if code != 200 {
			return []string{"(" + out + ")"}
		}
		var v struct{ Entries []struct{ Path string } }
		json.Unmarshal([]byte(out), &v)
		var got []string
		for _, e := range v.Entries {
			got = append(got, e.Path)
		}
		return got
	}
}

// While the shared library follows its folders' permissions, the tree,
// the file view, downloads and previews read it as the person asking, on
// its system, with their own key: a folder they may list shows its names,
// one they may not list shows nothing, a file they may not read is
// refused, and a person who cannot be read as gets a sentence saying why.
// Run with the real GUFI tools where they are installed.
func TestSharedLibraryReadAsThePerson(t *testing.T) {
	b := newPersonBed(t)
	a, cfg, dir, kbRoot, gufi, spawnLog, as, names := b.a, b.cfg, b.dir, b.kbRoot, b.gufi, b.spawnLog, b.as, b.names
	var err error
	for _, who := range []string{"ada", "boss"} {
		if got := strings.Join(names(who, ""), " "); !strings.Contains(got, "open") || !strings.Contains(got, "top.md") {
			t.Errorf("%s: the top of the shared library: %s", who, got)
		}
		if got := strings.Join(names(who, "open"), " "); !strings.Contains(got, "open/alpha.md") || !strings.Contains(got, "open/closedfile.md") {
			t.Errorf("%s: a folder they may list shows its names: %s", who, got)
		}
		for _, d := range []string{"nolist", "blind"} {
			if got := strings.Join(names(who, d), " "); strings.Contains(got, "secretx") || strings.Contains(got, "hiddenx") {
				t.Errorf("%s: a folder they may not list shows its names: %s", who, got)
			}
		}
		if code, out := as(who, "/api/kb/file?path=blind/hiddenx.md"); code != 200 || !strings.Contains(out, "blind text") {
			t.Errorf("%s: a file opened by name in a folder they may enter: %d %.200s", who, code, out)
		}
		for _, u := range []string{"/api/kb/file?path=open/alpha.md", "/api/kb/download?path=open/alpha.md", "/api/kb/raw?path=open/alpha.md", "/api/kb/raw?path=open/alpha.md"} {
			if code, out := as(who, u); code != 200 || !strings.Contains(out, "alpha text") {
				t.Errorf("%s %s: %d %.200s", who, u, code, out)
			}
		}
		for _, u := range []string{"/api/kb/file?path=open/closedfile.md", "/api/kb/download?path=open/closedfile.md", "/api/kb/raw?path=open/closedfile.md",
			"/api/kb/file?path=nolist/secretx.md", "/api/kb/raw?path=nolist/secretx.md", "/api/kb/download?path=nolist"} {
			if code, out := as(who, u); code == 200 || strings.Contains(out, "closed text") || strings.Contains(out, "secret text") {
				t.Errorf("%s %s: %d %.200s", who, u, code, out)
			}
		}
		for _, u := range []string{"/api/kb/details?path=nolist&count=1", "/api/kb/stats", "/api/kb/topology", "/api/kb/details?path=&count=1"} {
			if _, out := as(who, u); strings.Contains(out, "secretx") || strings.Contains(out, "secret text") || strings.Contains(out, "hiddenx") {
				t.Errorf("%s %s shows what they may not list: %.300s", who, u, out)
			}
		}
	}

	for who, want := range map[string]string{
		"gone":      "has no access to home",
		"noacct":    "no account on home",
		"handshake": "no account on home",
		"stopped":   "is not running just now",
		"expired":   "has expired or was revoked",
		"far":       "could not be reached just now",
		"frank":     "could not be reached just now",
		"zed":       "add your ACTIVATE API key",
	} {
		for _, u := range []string{"/api/kb/tree?path=open", "/api/kb/file?path=open/alpha.md", "/api/kb/raw?path=open/alpha.md", "/api/kb/download?path=open/alpha.md",
			"/api/kb/stats", "/api/kb/details?path=open&count=1", "/api/kb/topology"} {
			code, out := as(who, u)
			if code == 200 || !strings.Contains(out, want) || strings.Contains(out, "alpha") || strings.Contains(out, "[ERROR]") {
				t.Errorf("%s %s: %d %.200s, want a sentence with %q", who, u, code, out, want)
			}
		}
	}
	// A failure pw does not name: the sentence, and what the system said
	// for administrators only.
	for _, u := range []string{"/api/kb/tree?path=open", "/api/kb/file?path=open/alpha.md", "/api/kb/raw?path=open/alpha.md", "/api/kb/stats",
		"/api/kb/stats?library=all", "/api/kb/topology", "/api/kb/details?path=open&count=1"} {
		if code, out := as("odd", u); code == 200 && !strings.Contains(u, "library=all") || !strings.Contains(out, "could not be read as you just now") || strings.Contains(out, "odd trouble") {
			t.Errorf("odd %s, an unnamed failure: %d %.200s", u, code, out)
		}
		if code, out := as("oddboss", u); code == 200 && !strings.Contains(u, "library=all") || !strings.Contains(out, "could not be read as you just now") || !strings.Contains(out, "odd trouble") {
			t.Errorf("oddboss %s, an unnamed failure for an administrator: %d %.200s", u, code, out)
		}
	}

	// The check before the setting is turned on, and again once its index
	// is in use: the administrator turning it on reads the top as
	// themselves with the GUFI people will use.
	check := a.Providers.SharedReadCheck
	if check == nil {
		t.Fatal("no SharedReadCheck")
	}
	ctx := context.Background()
	for _, c := range []struct {
		owner, gufiDir, why, index, want string
	}{
		{"boss", gufi, "", "", ""},
		{"boss", gufi, "", cfg.GufiIndex, ""},
		{"", gufi, "", "", "sign in with ACTIVATE first"},
		{"zed", gufi, "", "", "add your ACTIVATE API key"},
		{"boss", "", "the system's GUFI is in a folder closed to others", "", "the system's GUFI is in a folder closed to others"},
		// No GUFI and no reason: GUFI and the index are left out.
		{"boss", "", "", "", ""},
		{"boss", "", "", filepath.Join(dir, "no-index"), ""},
		{"zed", "", "", "", "add your ACTIVATE API key"},
		{"boss", filepath.Join(dir, "no-gufi"), "", "", "cannot run GUFI from"},
		{"boss", gufi, "", filepath.Join(dir, "no-index"), "cannot read the top of"},
		{"gone", gufi, "", "", "has no access to home"},
		{"noacct", gufi, "", "", "no account on home"},
		{"stopped", gufi, "", "", "is not running just now"},
		{"oddboss", gufi, "", "", "odd trouble"},
	} {
		err := check(ctx, c.owner, c.gufiDir, c.why, c.index)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("check %+v: %v", c, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("check %+v: %v, want %q", c, err, c.want)
		}
	}
	os.Chmod(kbRoot, 0)
	err = check(ctx, "boss", gufi, "", "")
	errNoGufi := check(ctx, "boss", "", "", "")
	os.Chmod(kbRoot, 0o755)
	if err == nil || !strings.Contains(err.Error(), "may not open the top of") {
		t.Errorf("check with the top closed to the administrator: %v", err)
	}
	if errNoGufi == nil || !strings.Contains(errNoGufi.Error(), "may not open the top of") {
		t.Errorf("check without GUFI, with the top closed to the administrator: %v", errNoGufi)
	}
	t.Setenv("STUDIO_HOME_CLUSTER", "")
	t.Setenv("PW_USER", "")
	if err := check(ctx, "boss", gufi, "", ""); err == nil || !strings.Contains(err.Error(), "does not know which system") {
		t.Errorf("check with no known system: %v", err)
	}

	logged, _ := os.ReadFile(spawnLog)
	for _, k := range strings.Fields(string(logged)) {
		if k == "studio-key" {
			t.Errorf("a reading was made with the Studio's own key")
		}
	}
	if !bytes.Contains(logged, []byte("ada-key")) || !bytes.Contains(logged, []byte("boss-key")) {
		t.Errorf("the readings were not made with each person's key: %s", logged)
	}
}

// A file previewed as the person, whose access is then taken away, or
// whose folder they may then no longer pass into, is refused from then
// on: the copy kept from the first preview is not served, though the
// file's size and time are as they were.
func TestSharedLibraryAccessTakenAway(t *testing.T) {
	b := newPersonBed(t)
	for _, u := range []string{"/api/kb/raw?path=open/alpha.md", "/api/kb/raw?path=open/sub/beta.md"} {
		if code, out := b.as("ada", u); code != 200 {
			t.Fatalf("first preview %s: %d %.200s", u, code, out)
		}
	}
	alpha, sub := filepath.Join(b.kbRoot, "open/alpha.md"), filepath.Join(b.kbRoot, "open/sub")
	os.Chmod(alpha, 0)
	os.Chmod(sub, 0o644)
	t.Cleanup(func() { os.Chmod(alpha, 0o644); os.Chmod(sub, 0o755) })
	for _, c := range []struct{ u, name string }{
		{"/api/kb/raw?path=open/alpha.md", "alpha.md"},
		{"/api/kb/file?path=open/alpha.md", "alpha.md"},
		{"/api/kb/download?path=open/alpha.md", ""},
		{"/api/kb/raw?path=open/sub/beta.md", "beta.md"},
		{"/api/kb/file?path=open/sub/beta.md", ""},
	} {
		code, out := b.as("ada", c.u)
		if code != http.StatusForbidden || !strings.Contains(out, "may not open "+c.name) || strings.Contains(out, "text") {
			t.Errorf("%s after access was taken away: %d %.200s", c.u, code, out)
		}
	}
}

// Read as the person, an index reading that did not run to its end is a
// failure with a sentence, never an empty or partial folder: GUFI missing
// or not runnable there, a gufi_query killed half way, or an index the
// person may not open (gufi_query exits 0 where it cannot open a folder).
func TestSharedLibraryReadingThatDidNotFinish(t *testing.T) {
	b := newPersonBed(t)
	reads := []string{"/api/kb/tree?path=", "/api/kb/tree?path=open", "/api/kb/stats", "/api/kb/topology",
		"/api/kb/details?path=open&count=1", "/api/kb/details?path=open/alpha.md", "/api/kb/download?path=open&folder=1&check=1"}
	expect := func(what, want string, urls []string) {
		t.Helper()
		for _, u := range urls {
			code, out := b.as("ada", u)
			if code < 400 || !strings.Contains(out, want) || strings.Contains(out, "alpha") && !strings.Contains(u, "alpha") {
				t.Errorf("%s, %s: %d %.200s, want %q", what, u, code, out, want)
			}
		}
	}
	gufi := b.a.Cfg.GufiBin
	// Each case on a bed of its own: stats and topology are kept for a
	// while once read.
	bed := func(bin string) {
		b = newPersonBed(t)
		if bin != "" {
			b.a.Cfg.GufiBin = bin
		}
	}
	bed(filepath.Join(b.dir, "no-gufi"))
	expect("GUFI missing there", "GUFI could not be run as you", reads)
	notRunnable := t.TempDir()
	os.WriteFile(filepath.Join(notRunnable, "gufi_query"), []byte("x"), 0o644)
	bed(notRunnable)
	expect("GUFI not runnable there", "GUFI could not be run as you", reads)
	killed := t.TempDir()
	os.WriteFile(filepath.Join(killed, "gufi_query"), []byte("#!/bin/sh\n"+filepath.Join(gufi, "gufi_query")+" \"$@\" | head -n 1\nkill -9 $$\n"), 0o755)
	bed(killed)
	expect("gufi_query killed half way", "could not be read as you just now", reads)

	// A folder closed to the person is refused, not shown empty, and so
	// is the whole index where its top is closed to them.
	bed("")
	expect("a folder closed to the person", "may not open this folder", []string{"/api/kb/tree?path=nolist", "/api/kb/details?path=nolist&count=1"})
	ixTop := filepath.Dir(b.cfg.GufiIndex)
	os.Chmod(ixTop, 0)
	t.Cleanup(func() { os.Chmod(ixTop, 0o755) })
	expect("the index closed to the person", "may not open this folder", []string{"/api/kb/tree?path=", "/api/kb/stats", "/api/kb/topology", "/api/kb/details?path=&count=1"})
	os.Chmod(ixTop, 0o755)

	// A folder they may open is shown, as before.
	if code, out := b.as("ada", "/api/kb/tree?path=open/sub"); code != 200 || !strings.Contains(out, "beta.md") {
		t.Errorf("a folder they may open: %d %.200s", code, out)
	}
}

// What is kept of the shared library read as the person: their key is
// asked for before it, so counts and folder sizes are not shown once the
// key is gone; nothing of it is saved in remote-stats.json; and details
// kept from before the setting was on are not shown after.
func TestSharedLibraryKeptReadings(t *testing.T) {
	b := newPersonBed(t)
	b.a.SetFolderState(app.FoldersOff)
	if code, out := b.as("ada", "/api/kb/details?path=open"); code != 200 {
		t.Fatalf("details with the setting off: %d %.200s", code, out)
	}
	b.a.SetFolderState(app.FoldersOn)
	b.keys["ada"] = ""
	if code, out := b.as("ada", "/api/kb/details?path=open"); code == 200 || !strings.Contains(out, "add your ACTIVATE API key") {
		t.Errorf("details kept from before the setting: %d %.200s", code, out)
	}
	b.keys["ada"] = "ada-key"
	reads := []string{"/api/kb/stats", "/api/kb/topology", "/api/kb/details?path=&count=1", "/api/kb/details?path=open&count=1"}
	for _, u := range reads {
		if code, out := b.as("ada", u); code != 200 {
			t.Fatalf("%s: %d %.200s", u, code, out)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(b.ix, "remote-stats.json")); strings.Contains(string(raw), ":kb") {
		t.Errorf("counts read as the person were saved: %s", raw)
	}
	delete(b.keys, "ada")
	for _, u := range reads {
		if code, out := b.as("ada", u); code == 200 || !strings.Contains(out, "add your ACTIVATE API key") {
			t.Errorf("%s once the key is gone: %d %.200s", u, code, out)
		}
	}
}

// The mark of a login that runs only gufi_query is never set or read for
// the shared library read as the person: a refused sign-in whose words the
// pool would take for such a login leaves no mark (kept in
// remote-direct.json), and a mark set for the person's own libraries on
// the same system does not stop the shared library's reading.
func TestSharedLibraryReadingSetsAndReadsNoMark(t *testing.T) {
	b := newPersonBed(t)
	for _, u := range []string{"/api/kb/tree?path=", "/api/kb/tree?path=open", "/api/kb/stats", "/api/kb/file?path=open/alpha.md", "/api/kb/raw?path=open/alpha.md"} {
		if code, _ := b.as("gwen", u); code == 200 {
			t.Errorf("gwen %s: 200", u)
		}
	}
	site := "pw://boss/home"
	if search.Of(b.a).Pool.IsDirect(site, "gwen-key") {
		t.Errorf("a refused sign-in to the shared library was marked as a login that runs only gufi_query")
	}
	if raw, _ := os.ReadFile(filepath.Join(b.ix, "remote-direct.json")); len(bytes.TrimSpace(raw)) > 2 {
		t.Errorf("remote-direct.json: %s", raw)
	}
	search.Of(b.a).Pool.SetDirect(site, "ada-key", true)
	for _, u := range []string{"/api/kb/tree?path=open", "/api/kb/file?path=open/alpha.md", "/api/kb/raw?path=open/sub/beta.md", "/api/kb/download?path=open/alpha.md", "/api/kb/stats"} {
		if code, out := b.as("ada", u); code != 200 {
			t.Errorf("ada %s with a mark set for her own libraries there: %d %.200s", u, code, out)
		}
	}
}

// Links to the shared library: one made with the setting off or on opens
// for whoever may open the item when read as them, and tells anyone else
// it does not open anything for them; a person who cannot be read as gets
// the sentence saying why.
func TestSharedLibraryLinksReadAsThePerson(t *testing.T) {
	b := newPersonBed(t)
	post := func(who, rel string) string {
		r := httptest.NewRequest("POST", "/api/links", strings.NewReader(`{"path":"`+rel+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r = auth.WithUser(r, &auth.User{ID: who, Username: who})
		w := httptest.NewRecorder()
		b.s.ServeHTTP(w, r)
		var v struct{ ID string }
		json.Unmarshal(w.Body.Bytes(), &v)
		if v.ID == "" {
			t.Fatalf("%s makes a link to %s: %d %s", who, rel, w.Code, w.Body)
		}
		return v.ID
	}
	b.a.SetFolderState(app.FoldersOff)
	offOpen := post("boss", "open/alpha.md")
	b.a.SetFolderState(app.FoldersOn)
	onOpen := post("ada", "open/sub/beta.md")
	onClosed := post("boss", "open/sub/gamma.yaml")
	os.Chmod(filepath.Join(b.kbRoot, "open/sub/gamma.yaml"), 0)
	t.Cleanup(func() { os.Chmod(filepath.Join(b.kbRoot, "open/sub/gamma.yaml"), 0o644) })
	for _, c := range []struct {
		who, id string
		code    int
		want    string
	}{
		{"ada", offOpen, 200, `"path":"open/alpha.md"`},
		{"boss", offOpen, 200, `"replaced":false`},
		{"ada", onOpen, 200, `"path":"open/sub/beta.md"`},
		{"boss", onOpen, 200, `"path":"open/sub/beta.md"`},
		{"ada", onClosed, 404, "does not open anything for you"},
		{"gone", offOpen, 502, "has no access to home"},
		{"zed", offOpen, 502, "add your ACTIVATE API key"},
	} {
		code, out := b.as(c.who, "/api/links/"+c.id)
		if code != c.code || !strings.Contains(out, c.want) || strings.Contains(out, "gamma") {
			t.Errorf("%s opens %s: %d %.300s, want %d with %q", c.who, c.id, code, out, c.code, c.want)
		}
	}
}

// A connection that hangs: each reading stops when the request's time is
// up, and says the system did not answer in time; one waiting for the
// session another opened stops too. And people at once (run with -race):
// each gets their own answer, and one who cannot be read as gets their
// sentence, never another's answer or the other way round.
func TestSharedLibraryHangsAndPeopleAtOnce(t *testing.T) {
	b := newPersonBed(t)
	reads := []string{"/api/kb/tree?path=open", "/api/kb/file?path=open/alpha.md", "/api/kb/raw?path=open/alpha.md",
		"/api/kb/download?path=open/alpha.md", "/api/kb/stats", "/api/kb/topology", "/api/kb/details?path=open&count=1"}
	var wg sync.WaitGroup
	for _, u := range reads {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			r := auth.WithUser(httptest.NewRequest("GET", u, nil).WithContext(ctx), &auth.User{ID: "hang", Username: "hang"})
			w := httptest.NewRecorder()
			t0 := time.Now()
			b.s.ServeHTTP(w, r)
			if took := time.Since(t0); took > 6*time.Second || w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), "did not answer in time") {
				t.Errorf("hang %s: %v %d %.200s", u, took.Round(time.Millisecond), w.Code, w.Body)
			}
		}(u)
	}
	wg.Wait()

	want := map[string]string{"ada": "alpha text", "boss": "alpha text", "frank": "could not be reached just now", "expired": "has expired or was revoked"}
	for i := 0; i < 24; i++ {
		who := []string{"ada", "boss", "frank", "expired"}[i%4]
		wg.Add(1)
		go func(who string) {
			defer wg.Done()
			for _, u := range []string{"/api/kb/file?path=open/alpha.md", "/api/kb/raw?path=open/alpha.md", "/api/kb/tree?path=open", "/api/kb/stats", "/api/kb/topology"} {
				code, out := b.as(who, u)
				ok := code == 200
				if who == "frank" || who == "expired" {
					ok = code != 200 && strings.Contains(out, want[who])
				} else if strings.Contains(u, "alpha") {
					ok = ok && strings.Contains(out, want[who])
				}
				if !ok || who != "ada" && who != "boss" && strings.Contains(out, "alpha") {
					t.Errorf("%s %s at once with others: %d %.200s", who, u, code, out)
				}
			}
		}(who)
	}
	wg.Wait()
}

// A folder downloaded as the person: a zip none of whose files they may
// read is refused before anything is sent, with the reason; a zip with a
// file they may not read among others, the first among them, holds the
// rest and a note naming what was left out and why. With the setting off
// the zip is main's.
func TestSharedLibraryFolderZipAsThePerson(t *testing.T) {
	b := newPersonBed(t)
	entries := func(out string) map[string]string {
		zr, err := zip.NewReader(strings.NewReader(out), int64(len(out)))
		if err != nil {
			return nil
		}
		got := map[string]string{}
		for _, f := range zr.File {
			rc, _ := f.Open()
			body, _ := io.ReadAll(rc)
			rc.Close()
			got[f.Name] = string(body)
		}
		return got
	}
	code, out := b.as("ada", "/api/kb/download?path=shutall&folder=1")
	if code < 400 || entries(out) != nil || strings.Contains(out, "shut text") || !strings.Contains(out, "may not") && !strings.Contains(out, "permission") {
		t.Errorf("a zip none of whose files open: %d %.300s", code, out)
	}
	code, out = b.as("ada", "/api/kb/download?path=shutfirst&folder=1")
	if got := entries(out); code != 200 || got["shutfirst/b.md"] != "second text" || got["shutfirst/a.md"] != "" ||
		!strings.Contains(got["Left out of this download.txt"], "shutfirst/a.md: you may not read it") {
		t.Errorf("a zip whose first file is closed and the rest open: %d %v %.300s", code, keysOf(got), out)
	}
	code, out = b.as("ada", "/api/kb/download?path=open&folder=1")
	got := entries(out)
	if code != 200 || got == nil {
		t.Fatalf("a zip with a closed file: %d %.300s", code, out)
	}
	if !strings.Contains(got["open/alpha.md"], "alpha text") || !strings.Contains(got["open/sub/beta.md"], "beta text") {
		t.Errorf("the files they may read are not all in it: %v", keysOf(got))
	}
	if _, ok := got["open/closedfile.md"]; ok {
		t.Errorf("the closed file is in it")
	}
	note := got["Left out of this download.txt"]
	if !strings.Contains(note, "open/closedfile.md: you may not read it") || strings.Contains(note, "alpha") {
		t.Errorf("the note: %q", note)
	}
	// Setting off: as main sends it, with no note.
	b.a.SetFolderState(app.FoldersOff)
	for _, u := range []string{"/api/kb/download?path=open&folder=1", "/api/kb/download?path=shutfirst&folder=1", "/api/kb/download?path=shutall&folder=1"} {
		code, out := b.as("boss", u)
		got := entries(out)
		if code != 200 || got == nil {
			t.Errorf("off, %s: %d %.200s", u, code, out)
		}
		if _, ok := got["Left out of this download.txt"]; ok {
			t.Errorf("off, %s: a note", u)
		}
	}
}

func keysOf(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// A folder whose subfolders list but whose own files cannot be read as the
// person (its database in the index is closed to them) is refused with the
// reason, not shown as a folder with no files.
func TestSharedLibraryFolderWhoseOwnFilesCannotBeRead(t *testing.T) {
	b := newPersonBed(t)
	db := filepath.Join(b.cfg.GufiIndex, "open", "db.db")
	if got := strings.Join(b.names("ada", "open"), " "); !strings.Contains(got, "open/alpha.md") {
		t.Fatalf("before: %s", got)
	}
	os.Chmod(db, 0)
	t.Cleanup(func() { os.Chmod(db, 0o644) })
	code, out := b.as("ada", "/api/kb/tree?path=open")
	if code == 200 || !strings.Contains(out, "may not open this folder") {
		t.Errorf("a folder whose own files cannot be read: %d %.300s", code, out)
	}
	// One with subfolders and no files of its own still lists.
	if got := strings.Join(b.names("ada", "open/sub"), " "); !strings.Contains(got, "open/sub/beta.md") {
		t.Errorf("a folder with files: %s", got)
	}
}

// A folder the person may not open is refused as one, whatever its name:
// one called "unknown option" is not taken for a GUFI that does not know an
// option.
func TestSharedLibraryAFolderNamedLikeAnError(t *testing.T) {
	b := newPersonBed(t)
	for _, d := range []string{"unknown option", "nolist"} {
		os.MkdirAll(filepath.Join(b.kbRoot, d), 0o755)
		os.WriteFile(filepath.Join(b.kbRoot, d, "inner.md"), []byte("inner text"), 0o644)
	}
	if out, err := exec.Command(filepath.Join(b.gufi, "gufi_dir2index"), "-n", "2", b.kbRoot, filepath.Dir(b.cfg.GufiIndex)).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	for _, d := range []string{"unknown option", "nolist"} {
		os.Chmod(filepath.Join(b.kbRoot, d), 0)
		os.Chmod(filepath.Join(b.cfg.GufiIndex, d), 0)
	}
	t.Cleanup(func() {
		os.Chmod(filepath.Join(b.kbRoot, "unknown option"), 0o755)
		os.Chmod(filepath.Join(b.cfg.GufiIndex, "unknown option"), 0o755)
	})
	answers := map[string]string{}
	for _, d := range []string{"unknown option", "nolist"} {
		code, out := b.as("ada", "/api/kb/details?count=1&path="+url.QueryEscape(d))
		answers[d] = fmt.Sprintf("%d %s", code, strings.ReplaceAll(out, d, "D"))
		if code == 200 || strings.Contains(out, "inner") {
			t.Errorf("%s: %d %.300s", d, code, out)
		}
	}
	if answers["unknown option"] != answers["nolist"] {
		t.Errorf("answered otherwise by name: %s | %s", answers["unknown option"], answers["nolist"])
	}
}

// A file not there, read as the person: 404 in every route once the
// folder above it may be entered, as one missing from the top is; in a
// folder they may not enter, the same 403 as a file that is there.
func TestSharedLibraryAMissingFileReadAsThePerson(t *testing.T) {
	b := newPersonBed(t)
	routes := []string{"/api/kb/raw?path=", "/api/kb/html?path=", "/api/kb/file?path=", "/api/kb/download?path="}
	for _, p := range []string{"open/missing.md", "open/sub/missing.md", "nothere/missing.md", "missing.md"} {
		for _, u := range routes {
			if code, out := b.as("ada", u+p); code != 404 || !strings.Contains(out, "no such file") {
				t.Errorf("%s%s: %d %.200s, want 404", u, p, code, out)
			}
		}
	}
	for _, u := range routes {
		code, there := b.as("ada", u+"nolist/secretx.md")
		for _, p := range []string{"nolist/missing.md", "nolist/sub/x.md"} {
			c, out := b.as("ada", u+p)
			if c != 403 || c != code || strings.ReplaceAll(out, path.Base(p), "F") != strings.ReplaceAll(there, "secretx.md", "F") {
				t.Errorf("%s%s: %d %.200s, want the answer for a file that is there: %d %.200s", u, p, c, out, code, there)
			}
		}
	}
}

// GUFI that could not be run as the person (the shell's 127 and 126):
// stats, as the tree, shows administrators what the system said, and
// everyone else the sentence alone.
func TestSharedLibraryStatsSayWhyGUFICouldNotRun(t *testing.T) {
	notRunnable := t.TempDir()
	os.WriteFile(filepath.Join(notRunnable, "gufi_query"), []byte("x"), 0o644)
	for exit, bin := range map[string]string{"(exit 127)": "", "(exit 126)": notRunnable} {
		b := newPersonBed(t)
		if bin == "" {
			bin = filepath.Join(b.dir, "no-gufi")
		}
		b.a.Cfg.GufiBin = bin
		for _, u := range []string{"/api/kb/stats", "/api/kb/tree?path=open"} {
			// Asked first by someone else, so a reading kept for everyone
			// holds their sentence.
			_, out := b.as("ada", u)
			if !strings.Contains(out, "GUFI could not be run as you") || strings.Contains(out, "exit 12") {
				t.Errorf("%s, ada %s: %.300s", exit, u, out)
			}
			if _, out := b.as("boss", u); !strings.Contains(out, "GUFI could not be run as you") || !strings.Contains(out, exit) {
				t.Errorf("%s, an administrator %s: %.300s", exit, u, out)
			}
		}
	}
}

// A folder downloaded as the person: its files are checked as them in one
// call (kb.FirstFileLimit on that call alone), the closed ones noted with
// no try, and each file that may be read then comes over with the time it
// has anywhere else. A failure of the system or the connection stops the
// download there. The system's file reads (cat) and its check stand in
// for it: the listing is GUFI's.
func TestFolderZipStopsWhereTheSystemDoes(t *testing.T) {
	b := newPersonBed(t)
	real, _ := os.ReadFile(b.spawn)
	bin, reads, down, pids, checks, checkThen := filepath.Join(b.dir, "bin"), filepath.Join(b.dir, "reads"), filepath.Join(b.dir, "down"),
		filepath.Join(b.dir, "pids"), filepath.Join(b.dir, "checks"), filepath.Join(b.dir, "checkthen")
	os.MkdirAll(bin, 0o755)
	// Each session runs with the stand-in cat; once the system is down, a
	// session opening says so; the check (an encoded command, as one with
	// a newline goes) is counted, and runs checkthen where there is one.
	os.WriteFile(b.spawn, []byte(strings.Replace(string(real), "ada-key|boss-key) exec", `ada-key|boss-key) if [ -e `+down+` ]; then echo "ssh: connect to host home port 22: Connection refused" >&2; exit 255; fi
	case "$(printf %s "$2" | sed "s/^.* sh //" | tr -d " " | base64 -d 2>/dev/null)" in *"# files as the reader"*) echo x >> `+checks+`; [ -e `+checkThen+` ] && . `+checkThen+`;; esac
	echo $$ >> `+pids+`; PATH=`+bin+`:$PATH exec`, 1)), 0o755)
	cat := func(then string) {
		os.Remove(reads)
		os.Remove(checks)
		// A file's read is "cat -- file"; the session's own uses of cat run.
		os.WriteFile(filepath.Join(bin, "cat"), []byte("#!/bin/sh\n[ \"$1\" = -- ] || exec /bin/cat \"$@\"\necho \"$2\" >> "+reads+"\n"+then+"\n"), 0o755)
	}
	count := func(f string) int {
		b, _ := os.ReadFile(f)
		return strings.Count(string(b), "\n")
	}
	saved := kb.FirstFileLimit
	kb.FirstFileLimit = 3 * time.Second
	t.Cleanup(func() { kb.FirstFileLimit = saved; os.WriteFile(b.spawn, real, 0o755) })
	killAll := ": > " + down + "; k() { for c in $(ps -o pid= --ppid $1); do k $c; done; kill -9 $1; }; for p in $(/bin/cat " + pids + "); do k $p; done; exit 1"
	entries := func(out string) (map[string]string, error) {
		zr, err := zip.NewReader(strings.NewReader(out), int64(len(out)))
		if err != nil {
			return nil, err
		}
		got := map[string]string{}
		for _, f := range zr.File {
			rc, _ := f.Open()
			x, _ := io.ReadAll(rc)
			rc.Close()
			got[f.Name] = string(x)
		}
		return got, nil
	}

	// One check for the whole folder; the closed file is noted with no
	// try, each other file read once.
	cat(`exec /bin/cat "$@"`)
	code, out := b.as("ada", "/api/kb/download?path=open&folder=1")
	got, err := entries(out)
	rb, _ := os.ReadFile(reads)
	if err != nil || code != 200 || count(checks) != 1 || strings.Contains(string(rb), "closedfile") || count(reads) != len(got)-1 ||
		!strings.Contains(got["Left out of this download.txt"], "open/closedfile.md: you may not read it") {
		t.Errorf("one check: %d, %d checks, reads %q, %v", code, count(checks), rb, keysOf(got))
	}

	// The first file takes longer than the limit to come over: it is sent
	// whole, as are the rest.
	cat(`sleep 4; exec /bin/cat "$@"`)
	code, out = b.as("boss", "/api/kb/download?path=open&folder=1")
	if got, err := entries(out); err != nil || code != 200 || !strings.Contains(got["open/alpha.md"], "alpha text") || !strings.Contains(got["open/sub/beta.md"], "beta text") {
		t.Errorf("a first file slower than the limit: %d %v %.200s", code, keysOf(got), out)
	}

	// The connection is lost at the first file: every session ends, with
	// all it runs, as when ssh drops, and none opens again.
	cat(killAll)
	t0 := time.Now()
	code, out = b.as("ada", "/api/kb/download?path=open&folder=1")
	if took, n := time.Since(t0), count(reads); code == 200 || took > 2*time.Second || n != 1 || !strings.Contains(out, "Try again") || strings.Contains(out, "ssh") {
		t.Errorf("the connection is lost after the listing: %d after %v, %d files tried: %.300s", code, took, n, out)
	}
	os.Remove(down)

	// The system is silent at the check: refused at the limit, no file
	// tried, in the check's own words or, where the reading's own wait ends
	// a moment before it, in that reading's.
	cat(`exec /bin/cat "$@"`)
	os.WriteFile(checkThen, []byte("exec sleep 300\n"), 0o644)
	t0 = time.Now()
	code, out = b.as("boss", "/api/kb/download?path=open&folder=1")
	if took, n := time.Since(t0), count(reads); code != http.StatusGatewayTimeout || took > 20*time.Second || n != 0 || count(checks) != 1 || !strings.Contains(out, "within 3 seconds") && !strings.Contains(out, "did not answer in time. Try again") {
		t.Errorf("the system is silent at the check: %d after %v, %d files tried, %d checks: %.300s", code, took, n, count(checks), out)
	}

	// The connection is lost at the check.
	os.WriteFile(checkThen, []byte(killAll+"\n"), 0o644)
	cat(`exec /bin/cat "$@"`)
	code, out = b.as("ada", "/api/kb/download?path=open&folder=1")
	if n := count(reads); code == 200 || n != 0 || !strings.Contains(out, "Try again") || strings.Contains(out, "ssh") {
		t.Errorf("the connection is lost at the check: %d, %d files tried: %.300s", code, n, out)
	}
	os.Remove(down)
	os.Remove(checkThen)

	// The connection is lost after the first file was sent: the zip ends
	// with it, and the note names the rest as not tried.
	once := filepath.Join(b.dir, "once")
	os.Remove(pids)
	cat("if [ -e " + once + " ]; then " + killAll + "; fi; : > " + once + "; exec /bin/cat \"$@\"")
	code, out = b.as("boss", "/api/kb/download?path=open&folder=1")
	got, err = entries(out)
	if err != nil || code != 200 {
		t.Fatalf("the connection is lost after the first file: %d %v", code, err)
	}
	sent := 0
	for n := range got {
		if n != "Left out of this download.txt" {
			sent++
		}
	}
	note := got["Left out of this download.txt"]
	if n := count(reads); sent != 1 || n != 2 || !strings.Contains(note, "not tried, as the system stopped answering") || strings.Contains(note, "ssh") {
		t.Errorf("the connection is lost after the first file: %d sent, %d tried, note %q", sent, n, note)
	}
	os.Remove(down)

	// Whoever asks and leaves stops it too.
	cat("exec sleep 300")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r := auth.WithUser(httptest.NewRequest("GET", "/api/kb/download?path=open&folder=1", nil).WithContext(ctx), &auth.User{ID: "ada", Username: "ada"})
	t0 = time.Now()
	b.s.ServeHTTP(httptest.NewRecorder(), r)
	if took := time.Since(t0); took > 10*time.Second {
		t.Errorf("the person left after a second; the download ran %v", took)
	}
}

// The top of the shared library read as the person, before it is counted,
// has no counts to show: it says they are not known, never 0 files and 0
// folders. Counted, it has them.
func TestSharedLibraryTopNotCountedIsNotZero(t *testing.T) {
	b := newPersonBed(t)
	code, out := b.as("ada", "/api/kb/details?path=")
	var d map[string]any
	if code != 200 || json.Unmarshal([]byte(out), &d) != nil {
		t.Fatalf("%d %.300s", code, out)
	}
	if d["counted"] != false || d["unknown"] != true {
		t.Fatalf("before it is counted: %.300s", out)
	}
	code, out = b.as("ada", "/api/kb/details?path=&count=1")
	d = nil
	if code != 200 || json.Unmarshal([]byte(out), &d) != nil {
		t.Fatalf("%d %.300s", code, out)
	}
	if d["counted"] != true || d["unknown"] != nil || d["files"].(float64) == 0 {
		t.Fatalf("counted: %.300s", out)
	}
}
