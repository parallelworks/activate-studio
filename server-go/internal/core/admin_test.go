package core

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// doAs is do for a signed-in person.
func (e *env) doAs(who, method, url string, body any) resp {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, url, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r = auth.WithUser(r, &auth.User{ID: who, Username: who})
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	out := resp{status: w.Code, header: w.Header(), raw: w.Body.Bytes()}
	json.Unmarshal(out.raw, &out.body)
	return out
}

func signedIn(t *testing.T) *env {
	t.Setenv("PW_USER", "boss")
	t.Setenv("STUDIO_ADMINS", "deputy")
	return newEnv(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "STUDIO_CONFIG_FILE": filepath.Join(t.TempDir(), "studio.env")})
}

// deploymentChanges is a change to each of the Studio's settings.
var deploymentChanges = map[string]any{
	"customTools":          []any{map[string]any{"name": "greet", "description": "Says hi", "command": "echo hi"}},
	"mcpServers":           []any{map[string]any{"name": "tools", "url": "https://mcp.example.com/mcp"}},
	"agentExecution":       "both",
	"pwcodePermissionMode": "accept-edits",
	"disabledTools":        []any{"search_kb"},
	"updates":              map[string]any{"install": "auto"},
	"aiEnabled":            false,
	"ragEndpointName":      "lab-model",
	"chatEngine":           "studio",
	"mainLibraryAdders":    "admins",
	"mainLibraryEditors":   "admins",
	"bannerText":           "NOTICE",
	"theme":                "dark",
	"navWidth":             300,
	"accent":               "custom:#123456",
	"sections":             []any{"chat", "library", "settings"},
	"workflowCollection":   []any{"marketplace/hello"},
	"extdbPreview":         true,
	"voicePreview":         true,
	"voiceService":         "http://127.0.0.1:8771",
	"ursaPreview":          true,
	"ursaDashboard":        "/opt/ursa/bin/ursa-dashboard",
	"appName":              "Lab",
	"kbMission":            "Our lab.",
	"claudeCodeAccounts":   "on",
	"mcpEnabled":           false,
	"ragProxyEnabled":      false,
	"maxToolRounds":        60,
	"serveWorkflows":       `{}`,
}

func TestOnlyAdministratorsChangeTheStudiosSettings(t *testing.T) {
	e := signedIn(t)
	file := filepath.Join(e.ix, "settings.json")
	before, _ := os.ReadFile(file)

	s := e.doAs("sam", "GET", "/api/settings", nil)
	if s.body["locked"] != SettingsAdminOnly {
		t.Fatalf("locked: %v", s.body["locked"])
	}
	for k, v := range deploymentChanges {
		if r := e.doAs("sam", "PUT", "/api/settings", map[string]any{k: v}); r.status != 403 {
			t.Errorf("%s: %d %s", k, r.status, r.raw)
		}
	}
	// One forbidden field refuses the whole request.
	if r := e.doAs("sam", "PUT", "/api/settings", map[string]any{"bannerText": "", "customTools": deploymentChanges["customTools"]}); r.status != 403 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	// The form sent back as it stands is no change, and nothing is written.
	if r := e.doAs("sam", "PUT", "/api/settings", s.body["effective"]); r.status != 200 {
		t.Fatalf("form as it stands: %d %s", r.status, r.raw)
	}
	if after, _ := os.ReadFile(file); !bytes.Equal(before, after) {
		t.Fatalf("a refused save wrote: %s", after)
	}
	// Nobody signed in changes nothing either.
	if r := e.do("PUT", "/api/settings", map[string]any{"appName": "Lab"}); r.status != 403 {
		t.Fatalf("anonymous: %d", r.status)
	}

	// The owner and STUDIO_ADMINS change each.
	for _, who := range []string{"boss", "deputy"} {
		if r := e.doAs(who, "GET", "/api/settings", nil); r.body["locked"] != nil {
			t.Fatalf("%s locked: %v", who, r.body["locked"])
		}
	}
	for k, v := range deploymentChanges {
		if r := e.doAs("boss", "PUT", "/api/settings", map[string]any{k: v}); r.status != 200 {
			t.Errorf("admin %s: %d %s", k, r.status, r.raw)
		}
	}
	if r := e.doAs("deputy", "GET", "/api/settings", nil); r.body["customToolsApproved"] != true {
		t.Fatalf("custom tools saved by an administrator: %v", r.body["customToolsApproved"])
	}
}

func TestCustomToolsWaitForAnAdministratorsSave(t *testing.T) {
	e := signedIn(t)
	// A list written by an earlier release, by anyone.
	os.MkdirAll(e.ix, 0o755)
	os.WriteFile(filepath.Join(e.ix, "settings.json"), []byte(`{"customTools":[{"name":"greet","description":"","command":"echo hi"}]}`), 0o644)
	if r := e.doAs("sam", "GET", "/api/settings", nil); r.body["customToolsApproved"] != false {
		t.Fatalf("%v", r.body["customToolsApproved"])
	}
	// Someone else sending it back approves nothing.
	eff := e.doAs("sam", "GET", "/api/settings", nil).body["effective"]
	e.doAs("sam", "PUT", "/api/settings", eff)
	if r := e.doAs("sam", "GET", "/api/settings", nil); r.body["customToolsApproved"] != false {
		t.Fatal("a non-administrator's save approved the tools")
	}
	// An administrator's save, unchanged, does.
	if r := e.doAs("boss", "PUT", "/api/settings", eff); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	if r := e.doAs("sam", "GET", "/api/settings", nil); r.body["customToolsApproved"] != true {
		t.Fatal("an administrator's save did not approve the tools")
	}
}

func TestWithoutSignInSettingsSaveAsBefore(t *testing.T) {
	e := newEnv(t, nil)
	if r := e.do("GET", "/api/settings", nil); r.body["locked"] != nil || r.body["customToolsApproved"] != true {
		t.Fatalf("%s", r.raw)
	}
	for k, v := range deploymentChanges {
		if r := e.do("PUT", "/api/settings", map[string]any{k: v}); r.status != 200 {
			t.Errorf("%s: %d %s", k, r.status, r.raw)
		}
	}
	saved, _ := os.ReadFile(filepath.Join(e.ix, "settings.json"))
	if bytes.Contains(saved, []byte("customToolsApproved")) {
		t.Error("a Studio without sign-in keeps no approval")
	}
	if r := e.do("POST", "/api/extensions/skill", map[string]any{"name": "Deploy", "body": "Run it."}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
}

func TestOnlyAdministratorsAddSkillsAndPersonas(t *testing.T) {
	e := signedIn(t)
	for _, c := range []struct {
		url  string
		body map[string]any
	}{
		{"/api/extensions/skill", map[string]any{"name": "Deploy", "body": "Run it."}},
		{"/api/extensions/persona", map[string]any{"name": "Reviewer", "body": "Be strict.", "shared": false}},
		{"/api/extensions/persona", map[string]any{"name": "Reviewer", "body": "Be strict."}},
	} {
		if r := e.doAs("sam", "POST", c.url, c.body); r.status != 403 {
			t.Errorf("%s %v: %d %s", c.url, c.body, r.status, r.raw)
		}
	}
	if r := e.doAs("boss", "POST", "/api/extensions/skill", map[string]any{"name": "Deploy", "body": "Run it."}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	if r := e.doAs("boss", "POST", "/api/extensions/persona", map[string]any{"name": "Reviewer", "body": "Be strict.", "shared": false}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
}

// Saving Settings sends the whole form back: only a change of the shared
// history switch is kept, as an administrator's choice.
func TestOnlyAChangeOfSharedHistoryIsKept(t *testing.T) {
	e := signedIn(t)
	file := filepath.Join(e.ix, "settings.json")
	saved := func() map[string]any {
		var m map[string]any
		b, _ := os.ReadFile(file)
		json.Unmarshal(b, &m)
		return m
	}
	shared := func() any {
		return e.doAs("sam", "GET", "/api/settings", nil).body["effective"].(map[string]any)["chatSharedHistory"]
	}
	save := func(change map[string]any) {
		t.Helper()
		form := e.doAs("boss", "GET", "/api/settings", nil).body["effective"].(map[string]any)
		for k, v := range change {
			form[k] = v
		}
		if r := e.doAs("boss", "PUT", "/api/settings", form); r.status != 200 {
			t.Fatalf("%d %s", r.status, r.raw)
		}
	}
	if shared() != false {
		t.Fatal("on with sign-in and nothing set")
	}
	save(map[string]any{"appName": "Lab"})
	if m := saved(); m["appName"] != "Lab" || m["chatSharedHistory"] != nil || m["chatSharedHistoryChosen"] != nil {
		t.Errorf("saving another setting kept: %v %v", m["chatSharedHistory"], m["chatSharedHistoryChosen"])
	}
	if r := e.doAs("sam", "PUT", "/api/settings", map[string]any{"chatSharedHistory": true}); r.status != 403 || shared() != false {
		t.Errorf("sam: %d", r.status)
	}
	save(map[string]any{"chatSharedHistory": true})
	save(map[string]any{"appName": "Lab two"})
	if m := saved(); shared() != true || m["chatSharedHistory"] != true || m["chatSharedHistoryChosen"] != true {
		t.Errorf("turned on: %v %v", shared(), m)
	}
	save(map[string]any{"chatSharedHistory": false})
	if shared() != false || saved()["chatSharedHistory"] != false {
		t.Error("turned off again")
	}

	// A file v1.203.39 wrote: the form saved, the switch as it was.
	form := `{"appName":"Lab","ragAdvertiseRagModel":false,"ragEndpointAutoStart":false,"requirePersonalKey":false,"chatSharedHistory":true}`
	os.WriteFile(file, []byte(form), 0o644)
	if shared() != false {
		t.Error("an untouched default stayed on")
	}
	save(map[string]any{"appName": "Lab three"})
	if shared() != false {
		t.Error("a save of another setting turned it on")
	}
	save(map[string]any{"chatSharedHistory": true})
	if shared() != true {
		t.Error("could not be turned on")
	}
}

// The app is told when an ACTIVATE sign-in of each person's own comes
// first: with sign-in on, REQUIRE_PERSONAL_KEY set, and personal keys on.
func TestConfigSignInFirst(t *testing.T) {
	jwks := "http://127.0.0.1:9/keys"
	for _, c := range []struct {
		env  map[string]string
		want any
	}{
		{map[string]string{"AUTH_JWKS_URL": jwks, "REQUIRE_PERSONAL_KEY": "1"}, true},
		{map[string]string{"AUTH_JWKS_URL": jwks}, nil},
		{map[string]string{"AUTH_JWKS_URL": jwks, "REQUIRE_PERSONAL_KEY": "1", "DISABLE_PERSONAL_KEYS": "1"}, nil},
		{map[string]string{"REQUIRE_PERSONAL_KEY": "1"}, nil},
	} {
		t.Setenv("REQUIRE_PERSONAL_KEY", c.env["REQUIRE_PERSONAL_KEY"])
		e := newEnv(t, c.env)
		if got := e.doAs("ada", "GET", "/api/config", nil).body["signInFirst"]; got != c.want {
			t.Fatalf("%v: %v", c.env, got)
		}
	}
}

// The app is told of someone who has not signed in, and of the Studio's own
// sign-in page.
func TestConfigSignedOut(t *testing.T) {
	jwks := map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/keys"}
	oidc := map[string]string{"OIDC_ISSUER": "http://127.0.0.1:9", "OIDC_CLIENT_ID": "studio"}
	for _, c := range []struct {
		env       map[string]string
		who       string
		out, page any
	}{
		{jwks, "", true, nil},
		{jwks, "ada", nil, nil},
		{oidc, "", true, "/api/auth/login"},
		{oidc, "ada", nil, "/api/auth/login"},
		{nil, "", nil, nil},
	} {
		e := newEnv(t, c.env)
		b := e.do("GET", "/api/config", nil).body
		if c.who != "" {
			b = e.doAs(c.who, "GET", "/api/config", nil).body
		}
		if b["signedOut"] != c.out || b["signInUrl"] != c.page {
			t.Errorf("%v %q: %v %v", c.env, c.who, b["signedOut"], b["signInUrl"])
		}
	}
}

// voiceOn is whether /api/config offers the person the Voice button.
func voiceOn(t *testing.T, b map[string]any) bool {
	t.Helper()
	voice, _ := b["features"].(map[string]any)["voice"].(map[string]any)
	if _, ok := voice["url"]; ok {
		t.Errorf("the page is given the voice service's address: %v", voice)
	}
	return voice["enabled"] == true
}

// Voice mode puts the person's words into their chat and the chat's own
// replies into speech, through the chat as theirs, so it is offered to
// everyone who may chat: on a Studio with sign-in, those signed in. It
// needs the preview; the address defaults to Speakrail's page port here.
func TestVoiceIsOfferedToEveryoneWhoChats(t *testing.T) {
	on := map[string]string{"VOICE_PREVIEW": "1"}
	if !voiceOn(t, newEnv(t, on).do("GET", "/api/config", nil).body) {
		t.Error("a Studio without sign-in, the default address: not offered")
	}
	if voiceOn(t, newEnv(t, map[string]string{"VOICE_PREVIEW": "", "VOICE_SERVICE_URL": "http://127.0.0.1:8770"}).do("GET", "/api/config", nil).body) {
		t.Error("offered with the preview off")
	}
	for k, v := range on {
		t.Setenv(k, v)
	}
	e := signedIn(t)
	for _, who := range []string{"boss", "deputy", "ada"} {
		if !voiceOn(t, e.doAs(who, "GET", "/api/config", nil).body) {
			t.Errorf("%s: not offered", who)
		}
	}
	jwks := map[string]string{"VOICE_PREVIEW": "1", "AUTH_JWKS_URL": "http://127.0.0.1:9/keys"}
	if voiceOn(t, newEnv(t, jwks).do("GET", "/api/config", nil).body) {
		t.Error("offered to someone not signed in")
	}
}

// URSA is off until it is switched on, and its setting names no program but
// its own.
func TestUrsaPreviewSaved(t *testing.T) {
	e := newEnv(t, nil)
	effective := func() map[string]any {
		return e.do("GET", "/api/settings", nil).body["effective"].(map[string]any)
	}
	if eff := effective(); eff["ursaPreview"] == true {
		t.Fatal("on before anyone switched it on")
	}
	for _, bad := range []string{"/bin/sh", "ursa-dashboard --host 0.0.0.0", "ftp://ursa.example"} {
		if r := e.do("PUT", "/api/settings", map[string]any{"ursaDashboard": bad}); r.status != 400 {
			t.Errorf("%q: %d %s", bad, r.status, r.raw)
		}
	}
	for _, good := range []string{"~/ursa/venv/bin/ursa-dashboard", "http://127.0.0.1:8765", ""} {
		if r := e.do("PUT", "/api/settings", map[string]any{"ursaPreview": true, "ursaDashboard": " " + good}); r.status != 200 {
			t.Fatalf("%q: %d %s", good, r.status, r.raw)
		}
		if eff := effective(); eff["ursaPreview"] != true || eff["ursaDashboard"] != good {
			t.Errorf("after a save of %q: %v %v", good, eff["ursaPreview"], eff["ursaDashboard"])
		}
	}
}

// The preview is saved from Settings, Feature previews; the address loses
// a trailing slash and must be http(s). The Unmute preview's saved
// voiceEnabled and voiceUrl, which it replaced, are not read.
func TestVoicePreviewSaved(t *testing.T) {
	e := newEnv(t, nil)
	os.MkdirAll(e.ix, 0o755)
	os.WriteFile(filepath.Join(e.ix, "settings.json"), []byte(`{"voiceEnabled":true,"voiceUrl":"https://voice.example"}`), 0o644)
	if voiceOn(t, e.do("GET", "/api/config", nil).body) {
		t.Fatal("the Unmute preview's saved settings turned voice on")
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"voiceService": "ftp://voice.example"}); r.status != 400 {
		t.Fatalf("an ftp address: %d %s", r.status, r.raw)
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"voicePreview": true, "voiceService": " http://127.0.0.1:8770/ "}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	eff := e.do("GET", "/api/settings", nil).body["effective"].(map[string]any)
	if eff["voicePreview"] != true || eff["voiceService"] != "http://127.0.0.1:8770" {
		t.Fatalf("after a save: %v %v", eff["voicePreview"], eff["voiceService"])
	}
	if _, ok := eff["voiceUrl"]; ok {
		t.Fatal("voiceUrl is still in the effective settings")
	}
	if !voiceOn(t, e.do("GET", "/api/config", nil).body) {
		t.Fatal("not offered after the save")
	}
}

// STUDIO_CUSTOM_TOOLS=0: Settings says so, keeps the saved tools, and
// takes no change to them; the rest of a save goes through.
func TestCustomToolsOffInSettings(t *testing.T) {
	t.Setenv("STUDIO_CUSTOM_TOOLS", "0")
	e := signedIn(t)
	os.MkdirAll(e.ix, 0o755)
	os.WriteFile(filepath.Join(e.ix, "settings.json"), []byte(`{"customTools":[{"name":"greet","description":"","command":"echo hi"}]}`), 0o644)
	got := e.doAs("boss", "GET", "/api/settings", nil)
	if got.body["customToolsOff"] != true {
		t.Fatalf("customToolsOff: %v", got.body["customToolsOff"])
	}
	add := map[string]any{"customTools": []any{map[string]any{"name": "greet", "description": "", "command": "echo hi"}, map[string]any{"name": "cat_all", "description": "", "command": "cat"}}}
	if r := e.doAs("boss", "PUT", "/api/settings", add); r.status != 403 || !strings.Contains(string(r.raw), "STUDIO_CUSTOM_TOOLS=0") {
		t.Fatalf("a change to custom tools: %d %s", r.status, r.raw)
	}
	// The form sends them back unchanged with another change: saved, and
	// the list an administrator cannot see is not approved by it.
	eff := got.body["effective"].(map[string]any)
	eff["kbMission"] = "Support the design team."
	if r := e.doAs("boss", "PUT", "/api/settings", eff); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	after := e.doAs("boss", "GET", "/api/settings", nil)
	if after.body["customToolsApproved"] != false {
		t.Error("a save with custom tools off approved the hidden list")
	}
	if tools := after.body["effective"].(map[string]any)["customTools"].([]any); len(tools) != 1 {
		t.Errorf("the saved tools were not kept: %v", tools)
	}
}

func TestCustomToolsOnBySettingsDefault(t *testing.T) {
	e := signedIn(t)
	if r := e.doAs("boss", "GET", "/api/settings", nil); r.body["customToolsOff"] != nil {
		t.Fatalf("customToolsOff: %v", r.body["customToolsOff"])
	}
}

// Who adds files to the main library is everyone signed in until an
// administrator says otherwise; only administrators change it, to one of
// its two values.
func TestWhoAddsToTheMainLibraryIsAnAdministratorsSetting(t *testing.T) {
	e := signedIn(t)
	eff := func() any {
		return e.doAs("boss", "GET", "/api/settings", nil).body["effective"].(map[string]any)["mainLibraryAdders"]
	}
	if got := eff(); got != "everyone" {
		t.Fatalf("default: %v", got)
	}
	if r := e.doAs("sam", "PUT", "/api/settings", map[string]any{"mainLibraryAdders": "admins"}); r.status != 403 {
		t.Fatalf("sam: %d %s", r.status, r.raw)
	}
	if r := e.doAs("boss", "PUT", "/api/settings", map[string]any{"mainLibraryAdders": "anyone"}); r.status != 400 {
		t.Fatalf("an unknown value: %d %s", r.status, r.raw)
	}
	if r := e.doAs("boss", "PUT", "/api/settings", map[string]any{"mainLibraryAdders": "admins"}); r.status != 200 || eff() != "admins" {
		t.Fatalf("admins: %d %s %v", r.status, r.raw, eff())
	}
	if r := e.doAs("deputy", "PUT", "/api/settings", map[string]any{"mainLibraryAdders": "everyone"}); r.status != 200 || eff() != "everyone" {
		t.Fatalf("everyone: %d %s %v", r.status, r.raw, eff())
	}
}

// While the shared library follows its folders' permissions, or it is not
// known whether it does, only administrators change it, whatever Settings
// says: a save that names another choice for who adds or changes files is
// refused, one that names the saved choice again is not, and the saved
// choice is in force again once the setting is off.
func TestWhoChangesTheMainLibraryStaysWhileItFollowsItsFolders(t *testing.T) {
	e := signedIn(t)
	eff := func(k string) any {
		return e.doAs("boss", "GET", "/api/settings", nil).body["effective"].(map[string]any)[k]
	}
	for _, s := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		e.a.SetFolderState(s)
		for _, k := range []string{"mainLibraryAdders", "mainLibraryEditors"} {
			for _, v := range []string{"admins", "everyone"} {
				if v == "everyone" {
					// The saved choice, named again, as a page saving its whole form does.
					if r := e.doAs("boss", "PUT", "/api/settings", map[string]any{k: v}); r.status != 200 {
						t.Fatalf("%v %s=%s (unchanged): %d %s", s, k, v, r.status, r.raw)
					}
					continue
				}
				r := e.doAs("boss", "PUT", "/api/settings", map[string]any{k: v})
				if r.status != 409 || !strings.Contains(string(r.raw), "folders' permissions") {
					t.Fatalf("%v %s=%s: %d %s", s, k, v, r.status, r.raw)
				}
				if got := eff(k); got != "everyone" {
					t.Fatalf("%v %s: the refused save was kept: %v", s, k, got)
				}
			}
		}
	}
	e.a.SetFolderState(app.FoldersOff)
	for _, k := range []string{"mainLibraryAdders", "mainLibraryEditors"} {
		if r := e.doAs("boss", "PUT", "/api/settings", map[string]any{k: "admins"}); r.status != 200 || eff(k) != "admins" {
			t.Fatalf("off %s: %d %s %v", k, r.status, r.raw, eff(k))
		}
	}
}

// Who changes what is in the main library is everyone signed in until an
// administrator leaves it to adding only; only administrators set it, to
// one of its two values (or MAIN_LIBRARY_EDITORS in the environment).
func TestWhoChangesTheMainLibraryIsAnAdministratorsSetting(t *testing.T) {
	e := signedIn(t)
	eff := func() any {
		return e.doAs("boss", "GET", "/api/settings", nil).body["effective"].(map[string]any)["mainLibraryEditors"]
	}
	if got := eff(); got != "everyone" {
		t.Fatalf("default: %v", got)
	}
	if r := e.doAs("sam", "PUT", "/api/settings", map[string]any{"mainLibraryEditors": "admins"}); r.status != 403 {
		t.Fatalf("sam: %d %s", r.status, r.raw)
	}
	if r := e.doAs("boss", "PUT", "/api/settings", map[string]any{"mainLibraryEditors": "anyone"}); r.status != 400 {
		t.Fatalf("an unknown value: %d %s", r.status, r.raw)
	}
	if r := e.doAs("boss", "PUT", "/api/settings", map[string]any{"mainLibraryEditors": "admins"}); r.status != 200 || eff() != "admins" {
		t.Fatalf("admins: %d %s %v", r.status, r.raw, eff())
	}
	if r := e.doAs("deputy", "PUT", "/api/settings", map[string]any{"mainLibraryEditors": "everyone"}); r.status != 200 || eff() != "everyone" {
		t.Fatalf("everyone: %d %s %v", r.status, r.raw, eff())
	}
}
