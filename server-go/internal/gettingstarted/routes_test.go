package gettingstarted

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

type bed struct {
	t     *testing.T
	a     *app.App
	m     *Module
	mux   *http.ServeMux
	kb    string
	chats []*conversations.Conversation
	xfers map[string][]transfers.Transfer
}

// newBed is a Studio with this route alone, with sign-in on or off, its
// chats and transfers given by the test.
func newBed(t *testing.T, signIn bool) *bed {
	b := &bed{t: t, kb: t.TempDir(), mux: http.NewServeMux(), xfers: map[string][]transfers.Transfer{}}
	ix := t.TempDir()
	env := map[string]string{"KB_ROOT": b.kb, "INDEX_BASE": ix, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(ix, "no-gufi"), "HOME": t.TempDir()}
	if signIn {
		env["AUTH_JWKS_URL"] = "http://127.0.0.1:9/keys"
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	b.a = app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	old := kb.Added
	t.Cleanup(func() { kb.Added = old })
	Register(b.mux, b.a)
	b.m = Of(b.a)
	b.m.Chats = func() []*conversations.Conversation { return b.chats }
	b.m.Transfers = func(owner string, _ bool) []transfers.Transfer { return b.xfers[owner] }
	return b
}

func (b *bed) get(who string) Checklist {
	b.t.Helper()
	r := httptest.NewRequest("GET", "/api/me/getting-started", nil)
	if who != "" {
		r = auth.WithUser(r, &auth.User{ID: "id-" + who, Username: who})
	}
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r)
	if w.Code != 200 {
		b.t.Fatalf("%s: %d %s", who, w.Code, w.Body.String())
	}
	var c Checklist
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
		b.t.Fatal(err)
	}
	return c
}

func stateOf(c Checklist, id string) string {
	for _, s := range c.Steps {
		if s.ID == id {
			return s.State
		}
	}
	return "missing"
}

// Where people sign in, each step is found from that person's own
// records and nobody else's: a file they added (kept when the file routes
// say so), a transfer of theirs into a library, a library they added, a
// bucket library of theirs, and a chat of theirs with a pw code session.
func TestEachPersonsStepsAreTheirOwn(t *testing.T) {
	b := newBed(t, true)
	for _, who := range []string{"ann", "bob"} {
		if got := states(b.get(who)); got != "signin=todo data=todo index=todo:"+WhySignInFirst+" pwcode=todo:"+WhySignInFirst {
			t.Fatalf("%s, new: %s", who, got)
		}
	}

	// A file Ann adds from the browser.
	r := auth.WithUser(httptest.NewRequest("POST", "/api/kb/upload", nil), &auth.User{ID: "id-ann", Username: "ann"})
	kb.Added(r)
	if c := b.get("ann"); stateOf(c, StepData) != Done || c.Steps[1].At == "" {
		t.Fatalf("ann after an upload: %+v", c.Steps[1])
	}
	if s := stateOf(b.get("bob"), StepData); s != Todo {
		t.Fatalf("bob after ann's upload: %s", s)
	}
	info, err := os.Stat(filepath.Join(b.a.Cfg.IndexBase, "users", libraries.OwnerHash("id-ann"), "getting-started.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the mark: %v %v", info, err)
	}

	// Bob's transfer: one into a folder that is no library does not count.
	b.xfers["id-bob"] = []transfers.Transfer{{Destination: transfers.End{Location: "saved:scratch"}, Files: transfers.Count{Done: 4}}}
	if s := stateOf(b.get("bob"), StepData); s != Todo {
		t.Fatalf("bob after a transfer to a saved location: %s", s)
	}
	b.xfers["id-bob"] = append(b.xfers["id-bob"], transfers.Transfer{Destination: transfers.End{Location: "library:u-bob-space"}, Files: transfers.Count{Done: 1}})
	if s := stateOf(b.get("bob"), StepData); s != Done {
		t.Fatalf("bob after a transfer into a library: %s", s)
	}

	// A library Ann adds, then Bob's My library with files in it.
	users := libraries.Of(b.a).Users()
	if err := users.Save("id-ann", []libraries.UserDef{{ID: "u-ann-scratch", Label: "scratch", Site: "cluster-a", State: "ready"}}); err != nil {
		t.Fatal(err)
	}
	if c := b.get("ann"); stateOf(c, StepIndex) != Done {
		t.Fatalf("ann after adding a library: %s", states(c))
	}
	if s := stateOf(b.get("bob"), StepIndex); s != Todo {
		t.Fatalf("bob after ann's library: %s", s)
	}

	// A chat of Bob's that pw code answers; one of Ann's that the Studio
	// answers, and one of Ann's whose session never started, do not count.
	b.chats = []*conversations.Conversation{
		{Owner: ptr("bob"), PWCode: &conversations.PWCodeLink{Session: "s-1"}},
		{Owner: ptr("ann")},
		{Owner: ptr("ann"), PWCode: &conversations.PWCodeLink{}},
	}
	if s := stateOf(b.get("bob"), StepPWCode); s != Done {
		t.Fatalf("bob after a piko chat: %s", s)
	}
	if s := stateOf(b.get("ann"), StepPWCode); s != Todo {
		t.Fatalf("ann with no piko session: %s", s)
	}
}

// Files counted in a person's own space finish the data step: what they
// put there from a cluster, outside the Studio, is theirs too.
func TestFilesInMyLibraryCount(t *testing.T) {
	b := newBed(t, true)
	n := int64(12)
	libraries.Of(b.a).Users().Save("id-cy", []libraries.UserDef{{ID: "u-cy-space", Label: "My library", Space: &libraries.SpaceInfo{}, Files: &n}})
	if c := b.get("cy"); stateOf(c, StepData) != Done || stateOf(c, StepIndex) != Done {
		t.Fatalf("cy: %s", states(c))
	}
}

// Signed out on a Studio with sign-in, nothing counts as theirs.
func TestSignedOut(t *testing.T) {
	b := newBed(t, true)
	if got := states(b.get("")); got != "signin=todo data=todo:"+WhyNotSignedIn+" index=todo:"+WhyNotSignedIn+" pwcode=todo:"+WhyNotSignedIn {
		t.Fatal(got)
	}
}

// On a Studio of one, the main library's files are the person's own, and
// with no ACTIVATE pw code cannot apply.
func TestAStudioOfOneFromItsFolder(t *testing.T) {
	b := newBed(t, false)
	if got := states(b.get("")); got != "signin=todo(optional) data=todo index=todo pwcode=unavailable:"+WhyNoPWCode {
		t.Fatalf("empty: %s", got)
	}
	os.MkdirAll(filepath.Join(b.kb, ".hidden"), 0o755)
	os.WriteFile(filepath.Join(b.kb, ".hidden", "x"), []byte("x"), 0o644)
	if s := stateOf(b.get(""), StepData); s != Todo {
		t.Fatalf("a hidden file only: %s", s)
	}
	os.MkdirAll(filepath.Join(b.kb, "notes"), 0o755)
	os.WriteFile(filepath.Join(b.kb, "notes", "a.md"), []byte("# A\n"), 0o644)
	if s := stateOf(b.get(""), StepData); s != Done {
		t.Fatalf("a file: %s", s)
	}
	// While the shared library follows its folders' permissions, whether it
	// holds a file is not looked at.
	b.a.SetFolderState(app.FoldersOn)
	if s := stateOf(b.get(""), StepData); s != Todo {
		t.Errorf("setting on: %s", s)
	}
}

// With piko's offer turned off (STUDIO_PIKO_OFFER=off), a Studio of one
// without ACTIVATE does not say that piko runs under ACTIVATE, which is
// not why: it says that this Studio does not offer piko. Turned on, the
// reason is as before.
func TestPikoTurnedOffSaysSo(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"STUDIO_PIKO_OFFER": "off"}, WhyPikoOff},
		{map[string]string{"STUDIO_PIKO_SETUP": "off"}, WhyPikoOff},
		{map[string]string{}, WhyNoPWCode},
	} {
		b := newBed(t, false)
		pk := pikoinstall.Of(b.a)
		pk.Getenv = func(k string) string { return c.env[k] }
		if got := states(b.get("")); got != "signin=todo(optional) data=todo index=todo pwcode=unavailable:"+c.want {
			t.Errorf("%v: %s", c.env, got)
		}
	}
	if WhyPikoOff != "This Studio does not offer piko." {
		t.Errorf("%q", WhyPikoOff)
	}
}

func ptr(s string) *string { return &s }

// pw on this computer signed in only to another platform still gives the
// Code page this computer (LocalCode), but no ACTIVATE sign-in here: Sign
// in with ACTIVATE is not ticked. The platform available to the person is.
func TestASignInElsewhereIsNotTicked(t *testing.T) {
	b := newBed(t, false)
	b.a.Providers.LocalCode = func(*http.Request) bool { return true }
	b.a.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	if s := stateOf(b.get(""), StepSignIn); s == Done {
		t.Fatalf("ticked: %s", s)
	}
	b.a.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	if s := stateOf(b.get(""), StepSignIn); s != Done {
		t.Fatalf("not ticked with the platform: %s", s)
	}
}
