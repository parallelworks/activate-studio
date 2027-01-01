package server

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// twoAccountSpawn stands in for pw ssh to the shared library's system with
// two accounts: nob runs as nobody, boss as the Studio's own account.
const twoAccountSpawn = `#!/bin/sh
case "$PW_API_KEY" in
nob-key) exec sudo -n setpriv --reuid=nobody --regid=nogroup --clear-groups env -i HOME="$PERSON_HOME" PATH=/usr/bin:/bin LANG=C.UTF-8 bash -c "$2" ;;
boss-key) exec bash -c "$2" ;;
*) echo "ssh: connect to host home port 22: Connection refused" >&2; exit 255 ;;
esac
`

// twoAccountBed is the shared library, indexed with its words, on a
// stand-in for its system where the person (nob, as nobody) and the
// Studio's account are different accounts: what the Studio may read and
// the person may not is told apart by the system itself.
type twoAccountBed struct {
	t          *testing.T
	s          *Server
	a          *app.App
	kbRoot, ix string
	personHome string
	gufiIndex  string
	gqLog      string
}

// Words and names found only where nob may not look, and where they may.
const (
	openWord       = "zqopenword"
	secretWord     = "zqsecretword"
	closedFileWord = "zqclosedfileword"
	secretName     = "zqsecretname"
	closedName     = "zqclosedname"
)

func newTwoAccountBed(t *testing.T, off bool) *twoAccountBed {
	t.Helper()
	gufi := os.Getenv("STUDIO_GUFI_BIN")
	if gufi == "" {
		gufi = "/opt/gufi/bin"
	}
	if _, err := os.Stat(filepath.Join(gufi, "gufi_query")); err != nil {
		t.Skipf("no gufi_query in %s", gufi)
	}
	if os.Geteuid() == 0 {
		t.Skip("folder modes do not hold for root")
	}
	if exec.Command("sudo", "-n", "setpriv", "--reuid=nobody", "--regid=nogroup", "--clear-groups", "true").Run() != nil {
		t.Skip("no second account here: sudo -n setpriv to nobody")
	}
	dir := t.TempDir()
	// nobody passes through to the bed.
	for d := dir; d != "/" && d != os.TempDir(); d = filepath.Dir(d) {
		os.Chmod(d, 0o755)
	}
	kbRoot, ix, home := filepath.Join(dir, "kb"), filepath.Join(dir, "ix"), filepath.Join(dir, "home")
	personHome := filepath.Join(dir, "nobhome")
	if out, err := exec.Command("sudo", "-n", "install", "-d", "-m", "700", "-o", "nobody", "-g", "nogroup", personHome).CombinedOutput(); err != nil {
		t.Skipf("a home for nobody: %v %s", err, out)
	}
	t.Cleanup(func() { exec.Command("sudo", "-n", "rm", "-rf", personHome).Run() })
	spawn := filepath.Join(dir, "spawn")
	os.WriteFile(spawn, []byte(twoAccountSpawn), 0o755)
	// gufi_query as the Studio runs it, through a stand-in that notes, as
	// it runs, its arguments, the command line of every process this test
	// started (the Studio's helpers and gufi_query: what any account on
	// the machine may read; other processes there are not the test's), and
	// the search's values file it attaches, with the folder it is in. Each
	// run writes its notes whole, so runs side by side do not mix theirs.
	wbin, gqLog := filepath.Join(dir, "gufi-bin"), filepath.Join(dir, "gq.log")
	os.MkdirAll(wbin, 0o755)
	tools, _ := os.ReadDir(gufi)
	for _, f := range tools {
		if f.Name() != "gufi_query" {
			os.Symlink(filepath.Join(gufi, f.Name()), filepath.Join(wbin, f.Name()))
		}
	}
	os.WriteFile(filepath.Join(wbin, "gufi_query"), []byte(`#!/bin/sh
rec=$(mktemp)
{ echo "== argv"; printf '%s\n' "$@"; echo "== ps"
  ps -eo pid=,ppid=,args= | awk -v root=`+strconv.Itoa(os.Getpid())+` '{ pid = $1; par[pid] = $2; $1 = ""; $2 = ""; sub(/^ +/, ""); args[pid] = $0 }
    END { for (p in args) { q = p; n = 0; while (q != "" && n++ < 64) { if (q == root) { print args[p]; break }; q = par[q] } } }'
  echo "== files"
  for a in "$@"; do printf '%s\n' "$a" | grep -o "ATTACH '[^']*'" | sed "s/^ATTACH '//; s/'$//" | while read -r f; do
    printf '%s %s %s %s\n' "$(stat -c %a "$f")" "$(stat -c %U "$f")" "$(stat -c %a "${f%/*}")" "$f"; done; done; } >"$rec" 2>/dev/null
cat "$rec" >>`+gqLog+`; rm -f "$rec"
exec `+filepath.Join(gufi, "gufi_query")+` "$@"
`), 0o755)
	os.WriteFile(gqLog, nil, 0o666)
	os.Chmod(gqLog, 0o666)
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "GUFI_BIN": wbin, "PW_CLI": filepath.Join(dir, "no-pw"),
		"STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1", "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "HOME": home,
		"PW_USER": "boss", "AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "STUDIO_CONFIG_FILE": filepath.Join(dir, "studio.env"),
		"STUDIO_HOME_CLUSTER": "pw://boss/home", "STUDIO_REMOTE_SPAWN": spawn, "PERSON_HOME": personHome, "PW_API_KEY": "studio-key"}
	if v := os.Getenv("STUDIO_LIBRARIES"); v != "" {
		env["STUDIO_LIBRARIES"] = v
	}
	for _, d := range []string{kbRoot, ix, home, env["STUDIO_WEB_DIST"]} {
		os.MkdirAll(d, 0o755)
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	files := map[string]string{
		"open/alpha.md":                        "# Alpha\n\nThe " + openWord + " is here for everyone.\n",
		"open/" + closedName + ".md":           "# Closed file\n\nThe " + closedFileWord + " is in a file only its owner reads.\n",
		"nolist/secret.md":                     "# Secret\n\nThe " + secretWord + " is in a closed folder.\n",
		"nolist/" + secretName + ".md":         "# Named\n\nNothing to see.\n",
		"nolist/deeper/" + secretName + "2.md": "# Deeper\n\nThe " + secretWord + " again.\n",
		"top.md":                               "# Top\n\nPlain words.\n",
	}
	for f, body := range files {
		p := filepath.Join(kbRoot, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	// Closed before the index is built, as the index with the folders'
	// permissions is: the file narrower than its folder keeps its name only.
	os.Chmod(filepath.Join(kbRoot, "open", closedName+".md"), 0o600)
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-n", "2", kbRoot, filepath.Dir(cfg.GufiIndex)).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: kbRoot, Index: cfg.GufiIndex, Cache: filepath.Join(dir, "extract"), Jobs: 1, Mirror: &posixaccess.Mirror{Src: kbRoot}}); err != nil {
		t.Fatal(err)
	}
	// The closed folder, in the files and in the index: the Studio's
	// account enters it, nobody does not.
	for _, p := range []string{filepath.Join(kbRoot, "nolist"), filepath.Join(cfg.GufiIndex, "nolist")} {
		os.Chmod(p, 0o700)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	s := NewWithApp(cfg, slog.New(slog.DiscardHandler), a, nil, nil)
	quietAtEnd(t, a)
	keys := map[string]string{"nob": "nob-key", "boss": "boss-key", "cut": "cut-key"}
	a.Providers.SignInKey = func(owner string) string { return keys[owner] }
	if !off {
		a.SetFolderState(app.FoldersOn)
	}
	saved := foldergate.Built
	if foldergate.Built < 3 {
		foldergate.Built = 3
	}
	t.Cleanup(func() { foldergate.Built = saved })
	return &twoAccountBed{t: t, s: s, a: a, kbRoot: kbRoot, ix: ix, personHome: personHome, gufiIndex: cfg.GufiIndex, gqLog: gqLog}
}

// get is who's GET of u: its status and body.
func (b *twoAccountBed) get(who, u string) (int, string) {
	r := httptest.NewRequest("GET", u, nil)
	r = auth.WithUser(r, &auth.User{ID: who, Username: who})
	w := httptest.NewRecorder()
	b.s.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

type searchHit struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Snippet string `json:"snippet"`
	Library struct {
		ID string `json:"id"`
	} `json:"library"`
}

type searchOut struct {
	Hits    []searchHit `json:"hits"`
	Omitted []struct {
		ID, Reason string
		Partial    bool
	} `json:"omitted"`
	Searched []string `json:"searched"`
	Error    string   `json:"error"`
}

// search is who's search for q, in the libraries asked for ("" for none).
func (b *twoAccountBed) search(who, q string, extra url.Values) (int, searchOut, string) {
	v := url.Values{"q": {q}}
	for k, x := range extra {
		v[k] = x
	}
	code, body := b.get(who, "/api/search?"+v.Encode())
	var out searchOut
	json.Unmarshal([]byte(body), &out)
	return code, out, body
}

func paths(hs []searchHit) string {
	var p []string
	for _, h := range hs {
		p = append(p, h.Kind+":"+h.Path)
	}
	return strings.Join(p, " ")
}

// While the shared library follows its folders' permissions, a search reads
// it as the person: words, snippets and names come only from folders they
// may enter, a file they may not read is found by its name alone (as ls
// shows it), and the Studio's own account, which reads everything, finds
// what they may not.
func TestSearchReadsTheSharedLibraryAsThePerson(t *testing.T) {
	b := newTwoAccountBed(t, false)
	// The Studio's account finds all of it: the bed holds what nob must not see.
	for _, q := range []string{secretWord, secretName} {
		code, out, body := b.search("boss", q, nil)
		if code != 200 || len(out.Hits) == 0 {
			t.Fatalf("boss %s: %d %s", q, code, body)
		}
	}
	code, out, body := b.search("nob", openWord, nil)
	if code != 200 || !strings.Contains(paths(out.Hits), "open/alpha.md") {
		t.Fatalf("nob %s: %d %s", openWord, code, body)
	}
	for _, q := range []string{secretWord, secretName, closedFileWord, secretName + "2"} {
		code, out, body := b.search("nob", q, nil)
		if code != 200 {
			t.Errorf("nob %s: %d %s", q, code, body)
			continue
		}
		if len(out.Hits) != 0 {
			t.Errorf("nob %s found what they may not open: %s", q, paths(out.Hits))
		}
		for _, w := range []string{"nolist", secretWord, secretName, closedFileWord} {
			if strings.Contains(body, w) && !strings.Contains(q, w) {
				t.Errorf("nob %s: %q in the answer: %.300s", q, w, body)
			}
		}
	}
	// Names follow the tree: the closed file in an open folder is found by
	// name, without its text.
	code, out, body = b.search("nob", closedName, nil)
	if code != 200 || !strings.Contains(paths(out.Hits), "open/"+closedName+".md") {
		t.Errorf("nob %s: %d %s", closedName, code, body)
	}
	if strings.Contains(body, closedFileWord) {
		t.Errorf("the closed file's text: %.300s", body)
	}
}

// While the setting is on, the words and names a person searches by are in
// no command line on the shared library's system, where every account may
// read them (ps), nor in the Studio's answer: they go in a file only the
// person may read, in their own home folder, gone when the search ends.
func TestSearchWordsAreInNoCommandLine(t *testing.T) {
	b := newTwoAccountBed(t, false)
	forms := []url.Values{
		{"q": {secretWord}},
		{"q": {"zqtwo zqwords"}},
		{"q": {`"zqphrase it's"`}},
		{"q": {"zq\nnewline"}},
		{"q": {"x", ""}, "name": {"zqbyname"}},
		{"q": {"x"}, "text": {"zqbytext"}, "match": {"all"}},
		{"q": {"x"}, "name": {"zqboth"}, "text": {"zqbothtext"}},
	}
	var words []string
	for _, who := range []string{"nob", "boss"} {
		for _, f := range forms {
			v := url.Values{}
			for k, x := range f {
				v.Set(k, x[0])
				if k != "match" && x[0] != "x" {
					words = append(words, strings.Trim(x[0], `"`))
				}
			}
			if code, body := b.get(who, "/api/search?"+v.Encode()); code != 200 {
				t.Errorf("%s %v: %d %s", who, v, code, body)
			}
		}
	}
	log, _ := os.ReadFile(b.gqLog)
	if !strings.Contains(string(log), "== argv") {
		t.Fatal("gufi_query was not run through the stand-in")
	}
	// The processes looked at are the test's: gufi_query's own line among
	// them shows the look found them.
	if ps, _, _ := strings.Cut(strings.SplitN(string(log), "== ps\n", 2)[1], "== files"); !strings.Contains(ps, "gufi_query") {
		t.Fatalf("none of the test's processes was seen: %q", ps)
	}
	for _, w := range words {
		for _, part := range strings.Fields(strings.NewReplacer("\\n", " ", "'", " ").Replace(w)) {
			if len(part) > 3 && strings.Contains(string(log), part) {
				t.Errorf("%q is in a command line on the system", part)
			}
		}
	}
	// The values file was there as gufi_query ran, the person's alone, in
	// a folder of their session's outside their home, and went after.
	var seen [][]string
	for _, sec := range strings.Split(string(log), "== files")[1:] {
		sec, _, _ = strings.Cut(sec, "== argv")
		for _, l := range strings.Split(strings.TrimSpace(sec), "\n") {
			if f := strings.Fields(l); len(f) == 4 {
				seen = append(seen, f)
			}
		}
	}
	nobs := 0
	for _, f := range seen {
		if f[0] != "600" || f[2] != "700" || strings.HasPrefix(f[3], b.personHome+"/") {
			t.Errorf("a values file: %v", f)
		}
		if f[1] == "nobody" {
			nobs++
		}
		if out, err := exec.Command("sudo", "-n", "test", "-e", f[3]).CombinedOutput(); err == nil {
			t.Errorf("%s outlived its search %s", f[3], out)
		}
	}
	if nobs == 0 {
		t.Errorf("no values file of nob's as gufi_query ran: %v", seen)
	}
}

// A word found only in folders the person may not open answers as a word
// found nowhere does, in what it says and in how long it takes, within the
// noise.
func TestSearchClosedWordTakesWhatAMissingWordTakes(t *testing.T) {
	b := newTwoAccountBed(t, false)
	timed := func(q string) (time.Duration, string) {
		t0 := time.Now()
		_, _, raw := b.search("nob", q, nil)
		return time.Since(t0), raw
	}
	median := func(ds []time.Duration) time.Duration {
		slices.Sort(ds)
		return ds[len(ds)/2]
	}
	// Warm both.
	for range 15 {
		timed("zqwarm")
	}
	// The two words in turn, so a machine that slows during the test slows
	// the searches of both alike.
	var cds, mds []time.Duration
	var cb, mb string
	for range 15 {
		d, raw := timed(secretWord)
		cds, cb = append(cds, d), raw
		d, raw = timed("zqmissingword")
		mds, mb = append(mds, d), raw
	}
	closed, missing := median(cds), median(mds)
	strip := func(s, w string) string { return strings.ReplaceAll(s, w, "W") }
	if strip(cb, secretWord) != strip(mb, "zqmissingword") {
		t.Errorf("a closed word answers otherwise than a missing one:\n%s\n%s", cb, mb)
	}
	diff := closed - missing
	if diff < 0 {
		diff = -diff
	}
	t.Logf("median closed %v, missing %v", closed, missing)
	if diff > max(missing/2, 40*time.Millisecond) {
		t.Errorf("a closed word takes %v, a missing one %v", closed, missing)
	}
}

// GUFI's common format is never read in the shared library read as the
// person, a leftover one included: the writer refuses it while the setting
// is on, and a tree written before is not read until the setting is off.
func TestSearchAsThePersonReadsNoLeftoverExtDatabase(t *testing.T) {
	b := newTwoAccountBed(t, true)
	if err := b.a.Settings.Update(map[string]any{"extdbPreview": true}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/extdb/kb/write", nil)
	r = auth.WithUser(r, &auth.User{ID: "boss", Username: "boss"})
	w := httptest.NewRecorder()
	b.s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("write: %d %s", w.Code, w.Body.String())
	}
	var ext bool
	for i := 0; i < 300 && !ext; i++ {
		_, body := b.get("boss", "/api/extdb")
		ext = strings.Contains(body, `"extOnly":true`) && strings.Contains(body, `"writing":false`)
		time.Sleep(100 * time.Millisecond)
	}
	if !ext {
		_, body := b.get("boss", "/api/extdb")
		t.Fatalf("not written in GUFI's format: %s", body)
	}
	// With the setting off the Studio finds the word in the shards.
	if code, out, body := b.search("boss", openWord, nil); code != 200 || !strings.Contains(paths(out.Hits), "open/alpha.md") {
		t.Fatalf("off, %s: %d %s", openWord, code, body)
	}
	b.a.SetFolderState(app.FoldersOn)
	os.WriteFile(b.gqLog, nil, 0o666)
	for _, who := range []string{"nob", "boss"} {
		code, out, body := b.search(who, openWord, nil)
		if code != 200 {
			t.Fatalf("%s on: %d %s", who, code, body)
		}
		for _, h := range out.Hits {
			if h.Kind != "" && h.Kind != "name" && h.Kind != "path" {
				t.Errorf("%s on: a hit read from GUFI's format: %+v", who, h)
			}
		}
		if strings.Contains(body, openWord) && len(out.Hits) > 0 {
			t.Errorf("%s on: the leftover's text: %.300s", who, body)
		}
	}
	log, _ := os.ReadFile(b.gqLog)
	n := 0
	for _, sec := range strings.Split(string(log), "== argv")[1:] {
		argv, _, _ := strings.Cut(sec, "== ps")
		if !strings.Contains(argv, "AS studio_q") {
			continue // the Studio's own reading, as itself
		}
		n++
		for _, l := range strings.Split(argv, "\n") {
			if strings.Contains(l, "ext_") || strings.HasPrefix(l, "--external") || l == "-Q" {
				t.Errorf("a person's reading attached GUFI's format: %.300s", l)
			}
		}
	}
	if n == 0 {
		t.Error("no reading as the person was run")
	}
}

// A search over several libraries keeps the others where the shared one
// refuses, and says why; a search of the shared library alone is refused
// with that sentence.
func TestSearchKeepsTheOthersWhereTheSharedLibraryRefuses(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other")
	os.MkdirAll(filepath.Join(other, "src"), 0o755)
	os.WriteFile(filepath.Join(other, "src", "note.md"), []byte("the zqotherword is here and "+openWord+"\n"), 0o644)
	gufi := os.Getenv("STUDIO_GUFI_BIN")
	if gufi == "" {
		gufi = "/opt/gufi/bin"
	}
	if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-n", "1", filepath.Join(other, "src"), filepath.Join(other, "ix")).CombinedOutput(); err != nil {
		t.Skipf("%v %s", err, out)
	}
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: filepath.Join(other, "src"), Index: filepath.Join(other, "ix", "src"), Cache: filepath.Join(other, "extract"), Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUDIO_LIBRARIES", `[{"id":"other","label":"Other","indexRoot":"`+filepath.Join(other, "ix", "src")+`","sourceRoot":"`+filepath.Join(other, "src")+`"}]`)
	b := newTwoAccountBed(t, false)
	both := url.Values{"library": {"kb", "other"}}
	all := url.Values{"library": {"all"}}
	code, out, body := b.search("nob", openWord, both)
	if code != 200 || !strings.Contains(paths(out.Hits), "open/alpha.md") || !strings.Contains(paths(out.Hits), "note.md") || len(left(out)) != 0 {
		t.Fatalf("nob, both read: %d %s", code, body)
	}
	refusedBy := map[string]func() func(){
		"no key":      func() func() { return func() {} },
		"unreachable": func() func() { return func() {} },
		"not known": func() func() {
			b.a.SetFolderState(app.FoldersNotKnown)
			return func() { b.a.SetFolderState(app.FoldersOn) }
		},
		"not built": func() func() {
			saved := foldergate.Built
			foldergate.Built = 2
			return func() { foldergate.Built = saved }
		},
	}
	whoFor := map[string]string{"no key": "nokey", "unreachable": "cut", "not known": "nob", "not built": "nob"}
	for why, set := range refusedBy {
		undo := set()
		who := whoFor[why]
		for _, scope := range []url.Values{both, all} {
			code, out, body := b.search(who, "zqotherword", scope)
			if code != 200 || !strings.Contains(paths(out.Hits), "note.md") {
				t.Errorf("%s, %v: the other library: %d %s", why, scope, code, body)
				continue
			}
			if l := left(out); len(l) != 1 || l[0] != "kb" {
				t.Errorf("%s, %v: the shared library is not said to be left out: %s", why, scope, body)
			}
			for _, w := range []string{b.kbRoot, b.ix, "Connection refused", "port 22"} {
				if strings.Contains(body, w) {
					t.Errorf("%s: %q in the answer: %.300s", why, w, body)
				}
			}
		}
		for _, scope := range []url.Values{nil, {"library": {"kb"}}} {
			code, out, body := b.search(who, "zqotherword", scope)
			if code == 200 && len(left(out)) == 0 {
				t.Errorf("%s, the shared library alone %v: %d %s", why, scope, code, body)
			}
		}
		undo()
	}
}

// left is the libraries out wholly left out of a search.
func left(o searchOut) []string {
	var ids []string
	for _, x := range o.Omitted {
		if !x.Partial {
			ids = append(ids, x.ID)
		}
	}
	return ids
}
