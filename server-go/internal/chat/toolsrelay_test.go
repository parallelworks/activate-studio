package chat

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// keyFor is an ACTIVATE API key made on host.
func keyFor(host string) string {
	return "pwt_" + base64.RawURLEncoding.EncodeToString([]byte(host)) + ".abc"
}

// relayPlatform is the environment of a Studio on host, signed in with key,
// beside a pw CLI whose current context is another platform's.
func relayPlatform(t *testing.T, host, key string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "credentials"), []byte("current-context: elsewhere\ncontexts:\n- name: elsewhere\n  server: https://other.example\n"), 0o600)
	return map[string]string{"OPENAI_BASE_URL": "https://" + host + "/api/openai/v1", "PW_API_KEY": key,
		"PW_CREDENTIALS_DIR": dir, "PW_CONTEXT": "elsewhere", "PW_PLATFORM_HOST": "other.example"}
}

// The relay's pw ssh goes to the Studio's own ACTIVATE platform with the
// viewer's credential, whatever the pw CLI's current context, PW_CONTEXT
// and PW_PLATFORM_HOST are; with no credential, with one made on another
// platform, or where the Studio has no platform, it is not opened, and the
// person is told why in plain words.
func TestARelayGoesToTheStudiosPlatform(t *testing.T) {
	platformFromCLI(t)
	key := keyFor("platform.example")
	m := parityModule(t, relayPlatform(t, "platform.example", key))
	if h := m.pf.StudioHost(); h != "platform.example" {
		t.Fatalf("the Studio is on %q", h)
	}
	cmd, err := m.toolsRelayCmd("workspace", key, []string{"sh", "-c", "true"})
	if err != nil {
		t.Fatal(err)
	}
	if a := cmd.Args; len(a) != 6 || !slices.Equal(a[1:5], []string{"ssh", "--platform-host", "platform.example", "workspace"}) {
		t.Errorf("runs %q", a)
	}
	// The last of a name in the environment is the one a process sees.
	got := map[string]string{}
	for _, kv := range cmd.Env {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	if got["PW_API_KEY"] != key || got["PW_PLATFORM_HOST"] != "platform.example" || got["PW_CONTEXT"] != "" {
		t.Errorf("PW_API_KEY %q PW_PLATFORM_HOST %q PW_CONTEXT %q", got["PW_API_KEY"], got["PW_PLATFORM_HOST"], got["PW_CONTEXT"])
	}
	for _, c := range []struct{ key, why string }{
		{"", "has none for you"},
		{keyFor("other.example"), "is for other.example, and the Studio uses platform.example"},
	} {
		if cmd, err := m.toolsRelayCmd("workspace", c.key, nil); err == nil || cmd != nil || !strings.Contains(apiMessage(err), c.why) {
			t.Errorf("%q: %v", c.key, err)
		}
	}
	// With a key of another platform's, the tools are not offered at all.
	m = parityModule(t, relayPlatform(t, "platform.example", keyFor("other.example")))
	r := httptest.NewRequest("GET", "/api/mcp/bridge", nil)
	if url, why := m.bridgeReach(r); url != "" || !strings.Contains(why, "opens nothing on your machines") {
		t.Errorf("%q %q", url, why)
	}
	// And with no platform.
	m = parityModule(t, map[string]string{"OPENAI_BASE_URL": "http://127.0.0.1:9/v1"})
	if _, err := m.toolsRelayPin(key); err == nil || !strings.Contains(apiMessage(err), "not connected to an ACTIVATE platform") {
		t.Errorf("%v", err)
	}
}

// A Studio with sign-in off is one person's: their machines, their relays
// and the sessions seen from them are kept under one name, and a call over
// a relay runs on the ACTIVATE credential the Studio works with. A request
// that did not come over a relay is not theirs.
func TestAStudioWithSignInOffHasOneViewer(t *testing.T) {
	platformFromCLI(t)
	key := keyFor("platform.example")
	m := parityModule(t, relayPlatform(t, "platform.example", key))
	m.Tools = goTools{m}
	r := httptest.NewRequest("POST", "/api/mcp", nil)
	if who := m.toolsWho(r); who != localViewer {
		t.Errorf("the viewer is %q", who)
	}
	if m.toolsKey(r) != key {
		t.Errorf("their credential is %q", m.toolsKey(r))
	}
	url, why := m.bridgeReach(r)
	if why != "" || !strings.HasPrefix(url, relayScheme) || toolsEntry(url) != relayEntry {
		t.Fatalf("%q %q", url, why)
	}
	// The address is the Studio's for good: it is kept, for a later run.
	m.toolsStudioID = ""
	if again, _ := m.bridgeReach(r); again != url {
		t.Errorf("%q then %q", url, again)
	}
	if m.personGrant(r, "") {
		t.Error("a request that came over no relay is the person's")
	}
	tr := &toolsRelay{m: m, who: localViewer}
	over := tr.request(r.Context())
	if !m.personGrant(over, "") || m.personGrant(over, "a-bearer") {
		t.Error("a relay's request is not the person's")
	}
	if tc := m.personCtx(over); deref(tc.UserKey) != key || tc.UserID != nil {
		t.Errorf("the call runs as %+v", tc)
	}
	var out struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal([]byte(tr.answer([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))), &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range out.Result.Tools {
		names = append(names, x.Name)
	}
	for _, n := range []string{"search_kb", "list_libraries", "greet", "list_workflows"} {
		if !slices.Contains(names, n) {
			t.Errorf("%s is not listed: %v", n, names)
		}
	}
	if a := tr.answer([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); a != "" {
		t.Errorf("a notification is answered %q", a)
	}
	if v := m.bridgeVisits[localViewer]; v.Method != "tools/list" {
		t.Errorf("seen: %+v", m.bridgeVisits)
	}
	// Signed out, a relay runs nothing.
	m = parityModule(t, relayPlatform(t, "platform.example", ""))
	tr = &toolsRelay{m: m, who: localViewer}
	if a := tr.answer([]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"greet","arguments":{}}}`)); !strings.Contains(a, "no ACTIVATE sign-in of yours") {
		t.Errorf("signed out: %s", a)
	}
}

// A viewer who signed in to the Studio itself (OIDC) gets the tools over a
// relay too, at an address of their own; one the session proxy vouches for
// keeps the Studio's address.
func TestWhoGetsTheToolsOverARelay(t *testing.T) {
	platformFromCLI(t)
	key := keyFor("platform.example")
	m := parityModule(t, relayPlatform(t, "platform.example", ""))
	m.A.Cfg.Auth.JWKSURL = "https://platform.example/api/platform/keys"
	m.A.Cfg.FrontAuth = true
	as := func(u *auth.User) string {
		r := httptest.NewRequest("GET", "/", nil)
		if u != nil {
			r = platform.WithViewer(auth.WithUser(r, u), &platform.Viewer{AuthEnabled: true, SignIn: key, User: &platform.User{ID: u.ID, Username: u.Username}})
		}
		url, why := m.bridgeReach(r)
		return url + why
	}
	bob, cy := as(bobOIDC), as(&auth.User{ID: "cy", Username: "cy", Source: "oidc"})
	if !strings.HasPrefix(bob, relayScheme) || !strings.HasPrefix(cy, relayScheme) || bob == cy {
		t.Errorf("bob %q, cy %q", bob, cy)
	}
	if got, why := m.bridgeReach(setupReq(bobProxy)); got != "https://platform.example/me/session/ada/studio/api/mcp" {
		t.Errorf("%q %q", got, why)
	}
	if got := as(nil); !strings.Contains(got, "Sign in to this Studio") {
		t.Errorf("no one: %q", got)
	}
	// A machine the Studio reaches by no pw ssh is told of plainly.
	for _, mach := range []bridgeMach{{ID: "m1", Kind: "local", Name: "adas-laptop"}, {ID: "m2", Kind: "odd", Name: "x"}} {
		if why := relayByHand(mach); !strings.Contains(why, "pw ssh") || strings.Contains(why, "yourself") {
			t.Errorf("%+v: %q", mach, why)
		}
	}
}

// Each viewer holds at most toolsRelaysEach, the one used longest ago
// closed first.
func TestAViewersRelaysAreCapped(t *testing.T) {
	p := &toolsRelays{m: map[string]*toolsRelay{}}
	for i := range toolsRelaysEach + 2 {
		id := string(rune('a' + i))
		p.m[id] = &toolsRelay{id: id, who: localViewer, used: time.Unix(int64(i), 0)}
	}
	p.m["other"] = &toolsRelay{id: "other", who: "bob"}
	out := p.over(localViewer, toolsRelaysEach)
	if len(out) != 2 || out[0].id != "a" || out[1].id != "b" || len(p.m) != toolsRelaysEach+1 {
		t.Errorf("%d closed, %d left", len(out), len(p.m))
	}
}

// The Studio's tools are known by either entry's name.
func TestTheToolsOfEitherEntry(t *testing.T) {
	for name, want := range map[string]string{"mcp__studio__search_kb": "search_kb", "mcp__studio-relay__search_kb": "search_kb", "mcp__other__x": "", "Read": ""} {
		if got, ok := studioTool(name); ok != (want != "") || ok && got != want {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
	e := &bridgeEntry{}
	e.Config.Command, e.Config.Args = "sh", []string{"-c", bridgeShim, bridgeShimName, "relay:aa-bb", "/x/pw"}
	if at, ours, current := e.target(); at != "relay:aa-bb" || !ours || !current || e.relay() != "relay:aa-bb" {
		t.Errorf("%q %v %v", at, ours, current)
	}
	e.Config.Args = append(e.Config.Args, testToolsURL)
	if at, ours, _ := e.target(); at != testToolsURL || !ours || e.relay() != "relay:aa-bb" {
		t.Errorf("%q %v", at, ours)
	}
}
