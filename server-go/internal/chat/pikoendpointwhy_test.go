//go:build !windows

package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// setPW puts a pw program at a new path for piko to find, and marks it as
// the Studio's own install where ours.
func setPW(t *testing.T, m *Module, script string, mode os.FileMode, ours bool) string {
	t.Helper()
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte(script), mode); err != nil {
		t.Fatal(err)
	}
	pikoinstall.Of(m.A).FindPW = func() string { return pw }
	receipt := filepath.Join(m.A.Cfg.IndexBase, "piko-install.json")
	if ours {
		b, _ := json.Marshal(map[string]any{"pw": pw, "at": "2026-12-01T00:00:00Z"})
		os.WriteFile(receipt, b, 0o600)
	} else {
		os.Remove(receipt)
	}
	m.forgetPWCodeAvailability("")
	return pw
}

func studioEngine(m *Module) {
	m.A.Settings.Update(map[string]any{"chatEngine": engineStudio})
	m.forgetPWCodeAvailability("")
}

func reasonOf(out map[string]any) string { s, _ := out["reason"].(string); return s }

// With Engine set to the Studio, a status read starts no daemon, piko is
// not in a new chat's menu, nothing is offered, and no notice is asked for;
// a chat that already has a piko session on the endpoint goes on with piko,
// and its message is what starts the daemon.
func TestEngineStudioStartsAndOffersNothing(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode"}))
	if m.Conv.Get(c.ID).PWCode == nil || m.Conv.Get(c.ID).PWCode.Endpoint == "" {
		t.Fatalf("the chat has no endpoint session: %+v", m.Conv.Get(c.ID).PWCode)
	}
	studioEngine(m)
	before, _ := e.took()
	out := get(t, base+"/api/chat/engine")
	if out["pwcode"] == true || out["install"] != nil || reasonOf(out) != engineStudioWhy {
		t.Fatalf("engine: %v", out)
	}
	if o := pikoinstall.Of(m.A).State(httpReq(t)); o.State != pikoinstall.StateHidden {
		t.Fatalf("offered: %+v", o)
	}
	if n, paths := e.took(); n != before {
		t.Fatalf("a status read asked the endpoint daemon: %v", paths[before:])
	}
	// A new chat is the Studio's, and starts nothing.
	n := m.Conv.Create(nil, "")
	sse := post(t, base, hello(n.ID, map[string]any{"model": "m"}))
	if strings.Contains(sse, `"install":true`) || studioAsked(gw) == 0 {
		t.Fatalf("new chat: %.400s", sse)
	}
	if k, paths := e.took(); k != before {
		t.Fatalf("a new chat asked the endpoint daemon: %v", paths[before:])
	}
	// The chat with a piko session goes on with piko.
	msgs := len(e.messages)
	asked := studioAsked(gw)
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "messages": []any{map[string]any{"role": "user", "content": "And?"}}})
	if len(e.messages) != msgs+1 || studioAsked(gw) != asked {
		t.Fatalf("the piko chat: endpoint messages %d -> %d, Studio asked %d -> %d", msgs, len(e.messages), asked, studioAsked(gw))
	}
}

// What is wrong with piko on this computer is said, on either setting, and
// the daemon is not asked: a pw older than this Studio needs, and one that
// cannot run. Settings, piko is named only where piko is offered and the pw
// is the Studio's; a pw of the person's own is named by its path and left
// as it is.
func TestEndpointSaysWhatIsWrongWithPiko(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	type tc struct {
		name, script string
		mode         os.FileMode
		ours         bool
		want, mend   string
	}
	cases := []tc{
		{"too old, ours", "#!/bin/sh\necho 'pw version v8.0.0'\n", 0o755, true,
			"This Studio needs pw " + pikoinstall.Oldest.PW + " or newer for piko; %s is v8.0.0.", " Update it in Settings, piko."},
		{"too old, theirs", "#!/bin/sh\necho 'pw version v8.0.0'\n", 0o755, false,
			"This Studio needs pw " + pikoinstall.Oldest.PW + " or newer for piko; %s is v8.0.0. This pw is not one the Studio installed, so the Studio leaves it as it is.", ""},
		{"stops, ours", "#!/bin/sh\necho 'pw: cannot load libfoo' >&2\nexit 3\n", 0o755, true,
			"piko cannot start on this computer: the pw at %s stops as it starts: pw: cannot load libfoo.", " Remove piko in Settings, piko, then Install piko again."},
		{"not executable, theirs", "#!/bin/sh\necho 'pw version v8.5.0'\n", 0o644, false,
			"piko cannot start on this computer: the pw at %s is not marked as a program this computer may run. This pw is not one the Studio installed, so the Studio leaves it as it is.", ""},
		{"not a program, theirs", "\x7fELF\x02\x01\x01garbage", 0o755, false,
			"piko cannot start on this computer: the pw at %s is not a program for this computer. This pw is not one the Studio installed, so the Studio leaves it as it is.", ""},
	}
	for _, studio := range []bool{false, true} {
		if studio {
			studioEngine(m)
		}
		for _, c := range cases {
			pw := setPW(t, m, c.script, c.mode, c.ours)
			before, _ := e.took()
			want := strings.Replace(c.want, "%s", pw, 1)
			if !studio {
				want += c.mend
			}
			out := get(t, base+"/api/chat/engine")
			if got := reasonOf(out); got != want || out["pwcode"] == true {
				t.Errorf("studio=%v %s:\n got %q\nwant %q", studio, c.name, got, want)
			}
			if n, paths := e.took(); n != before {
				t.Errorf("studio=%v %s: the endpoint daemon was asked: %v", studio, c.name, paths[before:])
			}
			if b, _ := os.ReadFile(pw); string(b) != c.script {
				t.Errorf("%s: the pw was changed", c.name)
			}
			if fi, _ := os.Stat(pw); fi.Mode().Perm() != c.mode {
				t.Errorf("%s: the pw's mode is %v", c.name, fi.Mode().Perm())
			}
		}
	}
}

// pw missing: Install piko where piko is offered, and a plain line (no
// install) where Engine is set to the Studio.
func TestMissingPWSaysInstallOnlyWhereOffered(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	pikoinstall.Of(m.A).FindPW = func() string { return "" }
	m.forgetPWCodeAvailability("")
	if got := reasonOf(get(t, base+"/api/chat/engine")); got != pikoNotInstalled {
		t.Fatalf("offered: %q", got)
	}
	studioEngine(m)
	if got := reasonOf(get(t, base+"/api/chat/engine")); got != "piko is not installed on this computer." {
		t.Fatalf("engine set to the Studio: %q", got)
	}
	c := m.Conv.Create(nil, "")
	if sse := post(t, base, hello(c.ID, map[string]any{"model": "m"})); strings.Contains(sse, `"install":true`) {
		t.Fatalf("a notice was asked for: %.400s", sse)
	}
}

// A pw that did not answer in time is not barred: the endpoint's daemon is
// asked, as it was, with its own limits and words.
func TestASlowPWIsNotCalledOneThatCannotRun(t *testing.T) {
	o := pikoinstall.Offer{State: pikoinstall.StateReady, SignIn: "endpoint", Installed: &pikoinstall.Found{Path: "/opt/pw/bin/pw", Kind: "pw"}}
	for _, shown := range []bool{true, false} {
		if why := pikoHereWhy(o, shown); why != "" {
			t.Fatalf("shown=%v: %q", shown, why)
		}
	}
}

// The setting's sentence is said only where the setting hides piko; with
// the assistant's AI off, the reason is that.
func TestNotShownSaysWhyItIsNotShown(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	m.A.Settings.Update(map[string]any{"aiEnabled": false})
	m.forgetPWCodeAvailability("")
	before, _ := e.took()
	out := get(t, base+"/api/chat/engine")
	if r := reasonOf(out); strings.Contains(r, "Engine is set") || out["pwcode"] == true {
		t.Fatalf("AI off: %v", out)
	}
	if m.notShownWhy() != AIOff {
		t.Fatalf("AI off: %q", m.notShownWhy())
	}
	if n, paths := e.took(); n != before {
		t.Fatalf("AI off asked the endpoint daemon: %v", paths[before:])
	}
	m.A.Settings.Update(map[string]any{"aiEnabled": true})
	studioEngine(m)
	if m.notShownWhy() != engineStudioWhy {
		t.Fatalf("Engine set to the Studio: %q", m.notShownWhy())
	}
}

// Someone with an endpoint of their own and no sign-in, where piko for an
// endpoint is off here, is told why piko cannot use their endpoint, not to
// sign in to ACTIVATE. Without an endpoint of their own the ACTIVATE
// sentence stays.
func TestEndpointOffSaysWhyNotActivate(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	t.Setenv("STUDIO_PIKO_SETUP", "off")
	m.forgetPWCodeAvailability("")
	want := "piko cannot answer with your endpoint here: an administrator turned it off (STUDIO_PIKO_SETUP=off or STUDIO_PIKO_OFFER=off)."
	if got := reasonOf(get(t, base+"/api/chat/engine")); got != want {
		t.Fatalf("engine: %q", got)
	}
	c := m.Conv.Create(nil, "")
	if sse := post(t, base, hello(c.ID, map[string]any{"engine": "pwcode", "model": "m"})); strings.Contains(sse, "ACTIVATE") {
		t.Fatalf("the message asked for ACTIVATE: %.400s", sse)
	}
	// No endpoint of their own: as before.
	os.WriteFile(pikoinstall.Of(m.A).ListFile(), []byte("{}"), 0o600)
	pikoinstall.Of(m.A).StudioEndpoint = nil
	m.forgetPWCodeAvailability("")
	if got := reasonOf(get(t, base+"/api/chat/engine")); !strings.HasPrefix(got, "piko needs ACTIVATE") {
		t.Fatalf("no endpoint of their own: %q", got)
	}
}

func TestEndpointOffWhy(t *testing.T) {
	for _, c := range []struct{ off, goos, want string }{
		{platform.PikoOffContainer, "linux", "piko cannot answer with your endpoint here: the Studio runs in a Docker or Podman container. It does where the Studio runs as your own account, outside a container."},
		{platform.PikoOffRoot, "linux", "piko cannot answer with your endpoint here: the Studio runs as the system's administrator (root). It does where the Studio runs as your own account, outside a container."},
		{"", "windows", "On Windows piko does not answer with an endpoint of its own yet, so it cannot use your endpoint here."},
		{"", "linux", ""},
	} {
		if got := endpointOffWhy(c.off, c.goos); got != c.want {
			t.Errorf("%q on %s: %q", c.off, c.goos, got)
		}
	}
}
