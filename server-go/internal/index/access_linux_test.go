package index

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// again is the Studio started again on f's folders.
func (f *fixture) again() *fixture { return f.startOn(f.a.Cfg.Auth.JWKSURL) }

// againSignedIn is again for a fixture with no Studio yet, of one people
// sign in to.
func (f *fixture) againSignedIn() *fixture { return f.startOn(signIn) }

func (f *fixture) startOn(jwks string) *fixture {
	f.t.Helper()
	env := map[string]string{"KB_ROOT": f.kb, "INDEX_BASE": f.base, "GUFI_BIN": gufiBin, "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0"}
	for k, v := range testEnv {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		f.t.Fatal(err)
	}
	cfg.Auth.JWKSURL = jwks
	n := &fixture{t: f.t, kb: f.kb, base: f.base, a: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil), mux: http.NewServeMux()}
	Register(n.mux, n.a)
	n.ix = Of(n.a)
	n.ix.removeLeftover()
	// Registered after the folders, so this Studio writes nothing more in
	// them once the test has ended, as the first one (fixtureOf).
	f.t.Cleanup(n.quiet)
	return n
}

// access is what getfacl says of an index path, the owner's entry left out.
func access(t *testing.T, p string) string {
	t.Helper()
	b, err := exec.Command("getfacl", "-cpEn", "--", p).Output()
	if err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	var out []string
	for _, l := range strings.Fields(string(b)) {
		if !strings.HasPrefix(l, "user::") {
			out = append(out, l)
		}
	}
	return strings.Join(out, " ")
}

func (f *fixture) setAccess(on bool, place string) {
	f.t.Helper()
	f.switchAccess(on, place)
	*f = *f.started()
}

// switchAccess turns it on (at place, or one beside the library) or off,
// and waits for the build; it is in use from the next start.
func (f *fixture) switchAccess(on bool, place string) {
	f.t.Helper()
	if on && place == "" {
		place = f.place()
	}
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": on, "place": place, "confirm": true})
	if code != 200 {
		f.t.Fatalf("%d %s", code, raw)
	}
	if job, _ := body["job"].(map[string]any); job != nil {
		if j := f.finished(int(job["id"].(float64))); j.State != "done" {
			f.t.Fatal(*j.Error)
		}
	}
}

// place is the folder beside the library the tests keep the index in.
func (f *fixture) place() string { return filepath.Join(filepath.Dir(f.kb), "index-place") }

// started is the Studio started again, with what a start does.
func (f *fixture) started() *fixture {
	f.t.Helper()
	g := f.again()
	// As the process that holds the index lock starts.
	g.ix.beginLooking()
	g.ix.openAtStart(context.Background())
	return g
}

const closed = "group::--- other::---"

func TestTheIndexWithItsFoldersPermissions(t *testing.T) {
	f := newSignedIn(t)
	for _, tool := range []string{"setfacl", "getfacl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	dir := filepath.Dir(f.kb)
	// The test's own folders, as a system's: passed by everyone.
	for d := dir; strings.HasPrefix(d, filepath.Clean(os.TempDir())+"/"); d = filepath.Dir(d) {
		if err := os.Chmod(d, 0o755); err != nil {
			break
		}
	}
	write(t, filepath.Join(f.kb, "alpha", "mine.md"), "the wallaby is for its owner\n")
	for p, m := range map[string]fs.FileMode{"": 0o755, "alpha": 0o755, "alpha/note.md": 0o644, "alpha/mine.md": 0o600, "beta": 0o755, "beta/inner": 0o700} {
		if err := os.Chmod(filepath.Join(f.kb, p), m); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := exec.Command("setfacl", "-m", "u:54321:rx", filepath.Join(f.kb, "beta", "inner")).CombinedOutput(); err != nil {
		t.Skipf("no access lists here: %s", b)
	}
	f.build()
	old := f.ix.P.GufiIndex
	names := func(db string) string {
		s := ""
		for _, w := range words(t, db) {
			s += w[1] + " "
		}
		return s
	}
	// Left as GUFI makes it until an administrator asks.
	if got := access(t, filepath.Join(old, "beta", "inner")); got != "group::r-x other::---" {
		t.Errorf("before: %s", got)
	}
	if got := names(filepath.Join(old, "alpha", "db.db")); !strings.Contains(got, "mine.md") {
		t.Errorf("before: %s", got)
	}

	// Asked by someone who does not administer the Studio.
	admin := kb.MainAdmin
	kb.MainAdmin = func(*http.Request) (bool, string) { return false, "" }
	for _, m := range []string{"GET", "POST"} {
		if code, _, raw := f.do(m, "/api/index/access", map[string]any{"on": true, "confirm": true}); code != 403 {
			t.Errorf("%s: %d %s", m, code, raw)
		}
	}
	kb.MainAdmin = admin

	// Places it is not kept in.
	at := func(p string) string { return filepath.Join(dir, p) }
	os.Mkdir(at("loose"), 0o755)
	os.Chmod(at("loose"), 0o777)
	os.Mkdir(at("taken"), 0o755)
	write(t, filepath.Join(at("taken"), "kb", "theirs"), "")
	write(t, at("file"), "")
	os.Symlink(f.base, at("link"))
	for _, p := range []string{"relative", f.kb, filepath.Join(f.kb, "alpha"), f.base, filepath.Join(f.base, "x"), dir, at("link"), filepath.Join(at("link"), "x"), at("loose"),
		filepath.Join(at("loose"), "x"), at("taken"), at("file"), filepath.Join(at("file"), "x"), at("a\nb"), "/proc/none"} {
		for _, confirm := range []bool{false, true} {
			if code, _, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": p, "confirm": confirm}); code != 400 {
				t.Errorf("%q: %d %s", p, code, raw)
			}
		}
	}

	// What it would change, and nothing changed by asking.
	place := at("shared/index")
	os.MkdirAll(filepath.Dir(place), 0o755)
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": place})
	check, _ := body["check"].(map[string]any)
	rep, _ := check["report"].(map[string]any)
	if code != 200 || rep["folders"] != 4.0 || rep["open"] != 1.0 || check["tree"] != filepath.Join(place, "kb") {
		t.Fatalf("%d %s", code, raw)
	}
	if exists(place) || f.ix.FollowsFiles() || access(t, filepath.Join(old, "beta", "inner")) != "group::r-x other::---" {
		t.Error("asking changed something")
	}

	f.switchAccess(true, place)
	tree := filepath.Join(place, "kb")
	inner := filepath.Join(tree, "beta", "inner")
	for p, want := range map[string]string{
		// No sync keeps it in step until the next start: closed until then.
		tree: closed, filepath.Join(tree, "alpha"): "group::r-x other::r-x", filepath.Join(tree, "alpha", "db.db"): "group::r-- other::r--",
		inner: fmt.Sprintf("user:54321:r-x group::--- group:%d:--- mask::r-x other::---", os.Getgid()),
	} {
		if got := access(t, p); got != want {
			t.Errorf("%s: %s, not %s", p, got, want)
		}
	}
	if got := names(filepath.Join(tree, "alpha", "db.db")); got != "note.md " {
		t.Errorf("the text of a file narrower than its folder is in the index: %s", got)
	}
	if st, _ := os.Stat(place); st.Mode().Perm() != 0o755 {
		t.Errorf("the place: %o", st.Mode().Perm())
	}
	if e, _ := os.ReadDir(place); len(e) != 1 {
		t.Errorf("left in the place: %v", e)
	}
	// The one it replaced is there until the next start, for the Studio alone.
	if st, err := os.Stat(old); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the earlier index: %v %v", st, err)
	}
	// Built where this process does not read it: nothing more until a start.
	if code, _, raw := f.do("POST", "/api/index/build", nil); code != 409 {
		t.Errorf("a build after the move: %d %s", code, raw)
	}

	// Started again it is read there, and the earlier one is gone once it
	// opened.
	f = f.started()
	if f.ix.P.GufiIndex != tree || exists(old) {
		t.Fatalf("index at %s, the earlier one there %v", f.ix.P.GufiIndex, exists(old))
	}
	// With a folder closed in between, which the index does not open with.
	os.Chmod(filepath.Join(f.kb, "alpha"), 0o700)
	f.ix.openAtStart(context.Background())
	if got := access(t, tree) + ", " + access(t, filepath.Join(tree, "alpha")); got != "group::r-x other::r-x, "+closed {
		t.Errorf("started, the index and alpha: %s", got)
	}
	os.Chmod(filepath.Join(f.kb, "alpha"), 0o755)
	// One a stop left between the swap and its removal goes; what is not
	// the Studio's stays.
	write(t, filepath.Join(tree+".old-12-34", "db.db"), "x")
	write(t, filepath.Join(tree+".old-mine", "x"), "x")
	if f = f.again(); f.ix.P.GufiIndex != tree || !exists(filepath.Join(tree, "db.db")) {
		t.Fatal("a second start lost the index")
	}
	if exists(tree+".old-12-34") || !exists(tree+".old-mine") {
		t.Error("the replaced index, or another folder, after a start")
	}
	os.RemoveAll(tree + ".old-mine")
	ctx := context.Background()
	sync := func() { f.t.Helper(); f.ix.Sweep(ctx, func(string) {}) }

	// Changes the sync sees: a folder closed, the one lent taken back, a
	// file made its owner's alone, and a new folder.
	os.Chmod(filepath.Join(f.kb, "beta"), 0o700)
	exec.Command("setfacl", "-b", filepath.Join(f.kb, "beta", "inner")).Run()
	os.Chmod(filepath.Join(f.kb, "beta", "inner"), 0o700)
	os.Chmod(filepath.Join(f.kb, "alpha", "note.md"), 0o600)
	write(t, filepath.Join(f.kb, "gamma", "deep", "g.md"), "a walrus\n")
	os.Chmod(filepath.Join(f.kb, "gamma"), 0o711)
	os.Chmod(filepath.Join(f.kb, "gamma", "deep"), 0o755)
	sync()
	for p, want := range map[string]string{"beta": closed, "beta/db.db": closed, "beta/inner": closed, "gamma": "group::--x other::--x", "gamma/db.db": closed, "gamma/deep/db.db": "group::r-- other::r--"} {
		if got := access(t, filepath.Join(tree, p)); got != want {
			t.Errorf("after a sync, %s: %s, not %s", p, got, want)
		}
	}
	if got := names(filepath.Join(tree, "alpha", "db.db")); got != "" {
		t.Errorf("after a sync alpha's text: %s", got)
	}
	// A folder opened, a file in it still its owner's: its database opens
	// once it was read again, without that file's text, and not before.
	os.Chmod(filepath.Join(f.kb, "beta", "note.md"), 0o600)
	sync()
	if got := names(filepath.Join(tree, "beta", "db.db")); got != "note.md " {
		t.Errorf("beta's text: %q", got)
	}
	os.Chmod(filepath.Join(f.kb, "beta"), 0o755)
	if st := f.ix.mirrorAll(ctx, func(string) {}); !st["beta"] || len(st) != 1 || access(t, filepath.Join(tree, "beta", "db.db")) != closed {
		t.Errorf("opened before it was read again: %v %s", st, access(t, filepath.Join(tree, "beta", "db.db")))
	}
	sync()
	if got := access(t, filepath.Join(tree, "beta", "db.db")); got != "group::r-- other::r--" || names(filepath.Join(tree, "beta", "db.db")) != "" {
		t.Errorf("read again: %s, %q", got, names(filepath.Join(tree, "beta", "db.db")))
	}
	os.Chmod(filepath.Join(f.kb, "beta"), 0o700)
	sync()

	// A pass that cannot go over all of it closes the index, and one that
	// can opens it again.
	os.Rename(f.kb, f.kb+".away")
	if st := f.ix.mirrorAll(ctx, func(string) {}); st != nil || access(t, tree) != closed || f.ix.accessAnswer().Failed == "" {
		t.Errorf("a pass that failed: %v, the index %s", st, access(t, tree))
	}
	os.Rename(f.kb+".away", f.kb)
	if sync(); access(t, tree) != "group::r-x other::r-x" || f.ix.accessAnswer().Failed != "" {
		t.Errorf("the next pass: the index %s, %q", access(t, tree), f.ix.accessAnswer().Failed)
	}

	// One no sync sees: the folder above the library closed.
	os.Chmod(dir, 0o700)
	f.ix.P.GufiIndex = tree
	sync()
	if got := access(t, tree); got != closed {
		t.Errorf("below a closed folder the top is %s", got)
	}
	os.Chmod(dir, 0o755)
	sync()
	if got := access(t, filepath.Join(tree, "db.db")); got != "group::r-- other::r--" {
		t.Errorf("the folder above open again, the top's database is %s", got)
	}
	// A new depth, applied by a sync.
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "names"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "text"}); err != nil {
		t.Fatal(err)
	}
	sync()
	if got := access(t, filepath.Join(tree, "beta")); got != closed || access(t, filepath.Join(tree, "db.db")) != "group::r-- other::r--" {
		t.Errorf("rebuilt, beta: %s", got)
	}
	if code, body, raw := f.do("GET", "/api/index/access", nil); code != 200 || body["on"] != true || body["place"] != place || body["report"] == nil {
		t.Errorf("%d %s", code, raw)
	}

	// What a stop cut off, beside the index and in a place not in use yet.
	half := at("half")
	for _, d := range []string{filepath.Join(place, ".inc-7-1"), filepath.Join(place, ".gufi.staging-7"), filepath.Join(half, "kb"), filepath.Join(half, ".gufi.staging-8")} {
		write(t, filepath.Join(d, "db.db"), "")
	}
	write(t, filepath.Join(half, "theirs"), "")
	was := readAccess(t, f.base)
	was.Pending = filepath.Join(half, "kb")
	if err := config.SaveIndexAccess(f.base, was); err != nil {
		t.Fatal(err)
	}
	f = f.again()
	f.ix.removeStaging()
	f.ix.removals.wg.Wait()
	if e, _ := os.ReadDir(place); len(e) != 1 || !exists(filepath.Join(tree, "db.db")) {
		t.Errorf("after a stop, in the place: %v", e)
	}
	if e, _ := os.ReadDir(half); len(e) != 1 || e[0].Name() != "theirs" {
		t.Errorf("after a stop, in the place not in use: %v", e)
	}

	// Off again: back with the Studio's other data, as GUFI makes it.
	f.setAccess(false, "")
	f = f.again()
	if f.ix.P.GufiIndex != old || f.ix.FollowsFiles() || exists(tree) || !exists(filepath.Join(old, "db.db")) {
		t.Errorf("off: index at %s, the other there %v", f.ix.P.GufiIndex, exists(tree))
	}
	if code, _, _ := f.do("POST", "/api/index/access", map[string]any{"on": false, "confirm": true}); code != 409 {
		t.Errorf("off twice: %d", code)
	}
}

// Where it stays, and for another main folder.
func TestTheIndexWithPermissionsInPlace(t *testing.T) {
	f := newSignedIn(t)
	f.build()
	f.setAccess(true, "")
	if f.ix.movedAway() || !f.ix.FollowsFiles() {
		t.Fatal("it moved")
	}
	f.build()
	if st, _ := os.Stat(f.ix.P.GufiIndex); st.Mode().Perm()&0o022 != 0 {
		t.Errorf("the top is %o", st.Mode().Perm())
	}
	f.ix.Hooks.OtherFormat = func() bool { return true }
	if code, _, raw := f.do("POST", "/api/index/access", map[string]any{"on": true}); code != 409 {
		t.Errorf("in GUFI's common format: %d %s", code, raw)
	}
	a := readAccess(t, f.base)
	if same, err := config.SameRoot(a.Root, f.kb); !a.On || !same || err != nil || a.Root != config.RootOf(f.kb) {
		t.Errorf("%+v", a)
	}
	if st, _ := os.Stat(filepath.Join(f.base, "index-access.json")); st.Mode().Perm() != 0o600 {
		t.Errorf("the choice is %o", st.Mode().Perm())
	}
}

// A build that fails, and one stopped halfway: the index in use is as it
// was, and nothing of the other stays.
func TestTheIndexWithPermissionsNotBuilt(t *testing.T) {
	f := newSignedIn(t)
	f.build()
	dir := filepath.Dir(f.kb)
	for d := dir; strings.HasPrefix(d, filepath.Clean(os.TempDir())+"/"); d = filepath.Dir(d) {
		if os.Chmod(d, 0o755) != nil {
			break
		}
	}
	old, place := f.ix.P.GufiIndex, filepath.Join(dir, "place")
	before := access(t, old)
	asItWas := func(when string) {
		t.Helper()
		if e, _ := os.ReadDir(place); len(e) != 0 {
			t.Errorf("%s: left in the place: %v", when, e)
		}
		a := readAccess(t, f.base)
		if f.ix.FollowsFiles() || f.ix.movedAway() || a.Pending != "" || a.Tree != "" || access(t, old) != before || len(words(t, filepath.Join(old, "db.db"))) != 1 {
			t.Errorf("%s: %+v, the index in use %s", when, a, access(t, old))
		}
	}
	start := func() int {
		t.Helper()
		code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": place, "confirm": true})
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		return int(body["job"].(map[string]any)["id"].(float64))
	}

	// Held as it reads the text: what is built is closed to others.
	hold := filepath.Join(dir, "hold")
	write(t, hold, "")
	f.ix.holdFile = hold
	id := start()
	var stage []string
	for range 400 {
		if stage, _ = filepath.Glob(filepath.Join(place, ".gufi.staging-*", "kb", "alpha", "db.db")); len(stage) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(stage) != 1 {
		t.Fatal("no staging copy")
	}
	if st, _ := os.Stat(filepath.Dir(filepath.Dir(filepath.Dir(stage[0])))); st.Mode().Perm() != 0o700 {
		t.Errorf("the staging copy is %o", st.Mode().Perm())
	}
	if exists(filepath.Join(place, "kb")) || access(t, old) != before || readAccess(t, f.base).Pending != filepath.Join(place, "kb") {
		t.Error("something is in place before it is whole")
	}
	f.do("POST", fmt.Sprintf("/api/index/job/%d/cancel", id), nil)
	os.Remove(hold)
	if j := f.finished(id); j.State == "done" {
		t.Fatal("it was not stopped")
	}
	asItWas("stopped")

	// The choice cannot be kept, with the tree whole and in place.
	f.ix.accessStep = func(s string) error {
		if s == "built" {
			return errors.New("the disk is full")
		}
		return nil
	}
	if j := f.finished(start()); j.State != "error" || !strings.Contains(*j.Error, "disk is full") {
		t.Fatalf("%+v", j)
	}
	asItWas("not saved")
}

// With another main folder in use, the index of the first is closed, since
// no sync keeps it in step.
func TestTheIndexOfAnotherFolderIsClosed(t *testing.T) {
	f := newSignedIn(t)
	f.build()
	dir := filepath.Dir(f.kb)
	for d := dir; strings.HasPrefix(d, filepath.Clean(os.TempDir())+"/"); d = filepath.Dir(d) {
		if os.Chmod(d, 0o755) != nil {
			break
		}
	}
	place := filepath.Join(dir, "place")
	f.setAccess(true, place)
	f = f.again()
	f.ix.openAtStart(context.Background())
	tree, kb := filepath.Join(place, "kb"), f.kb
	if st, _ := os.Stat(tree); st.Mode().Perm() != 0o755 {
		t.Fatalf("the tree is %o", st.Mode().Perm())
	}
	f.kb = filepath.Join(dir, "other")
	write(t, filepath.Join(f.kb, "x.md"), "x\n")
	g := f.again()
	if g.ix.P.GufiIndex == tree || g.ix.FollowsFiles() {
		t.Fatal("the other folder uses it")
	}
	if st, _ := os.Stat(tree); st.Mode().Perm() != 0o700 {
		t.Errorf("the first folder's index is %o", st.Mode().Perm())
	}
	g.kb = kb
	g = g.again()
	g.ix.Sweep(context.Background(), func(string) {})
	if st, _ := os.Stat(tree); g.ix.P.GufiIndex != tree || st.Mode().Perm() != 0o755 {
		t.Errorf("the main one again, its index is %o", st.Mode().Perm())
	}
}

// readAccess is the choice saved in base.
func readAccess(t *testing.T, base string) config.IndexAccess {
	t.Helper()
	a, err := config.ReadIndexAccess(base)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
