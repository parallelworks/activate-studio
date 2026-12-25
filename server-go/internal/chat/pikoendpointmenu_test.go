//go:build !windows

package chat

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
)

// piko on an endpoint of its own, on a Studio with no sign-in, is this
// Studio's whether its daemon answers, stalls or fails to start: the engine
// says so (onEndpoint), and the chat's menu keeps piko, greyed with why.
func TestPikoOnItsEndpointIsSaidAsTheStudiosWhetherItStartsOrNot(t *testing.T) {
	t.Run("answers", func(t *testing.T) {
		f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
		_, base, _, _ := endpointOnlyBed(t, f, e, "", true)
		if out := get(t, base+"/api/chat/engine"); out["pwcode"] != true || out["onEndpoint"] != true {
			t.Fatalf("piko answering on its endpoint: %v", out)
		}
	})
	t.Run("fails to start", func(t *testing.T) {
		cli, _ := brokenPW(t)
		f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
		m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
		t.Setenv("PW_CLI", cli)
		pwSites().Daemon.TestEndpointSocket(filepath.Join(filepath.Dir(cli), "no.sock"))
		m.forgetPWCodeAvailability("")
		out := get(t, base+"/api/chat/engine?last=pwcode")
		why, _ := out["reason"].(string)
		if out["pwcode"] != false || out["stalled"] != false || out["onEndpoint"] != true || !strings.Contains(why, "libfoo") {
			t.Fatalf("piko failing to start on its endpoint: %v", out)
		}
		// Asked again later, from what was kept: still so.
		if again := get(t, base+"/api/chat/engine"); again["onEndpoint"] != true || again["reason"] != why {
			t.Fatalf("read again: %v", again)
		}
		// Said once, in the menu and in the line under the Studio's reply.
		if want := "piko for your endpoint did not start: pw: cannot load libfoo"; why != want {
			t.Errorf("reason = %q, want %q", why, want)
		}
		c := m.Conv.Create(nil, "")
		post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
		if note := lastNote(m, c.ID); strings.Count(note, "piko for your endpoint") != 1 || !strings.Contains(note, "libfoo") {
			t.Errorf("the line under the reply: %q", note)
		}
	})
}

// A Studio piko answers through an ACTIVATE sign-in does not say it is on
// an endpoint, answering or not.
func TestPikoThroughASignInIsNotSaidOnAnEndpoint(t *testing.T) {
	cli, _ := brokenPW(t)
	f := &fakePW{script: helloTurn}
	_, base, _ := pwModuleGW(t, f, map[string]string{"PW_CODE_SOCKET": filepath.Join(filepath.Dir(cli), "no.sock"), "PW_CLI": cli})
	if out := get(t, base+"/api/chat/engine"); out["onEndpoint"] != false || out["pwcode"] != false {
		t.Fatalf("a signed-in Studio whose pw fails to start: %v", out)
	}
}

// pw not on this computer, on a Studio with no sign-in and piko's install
// on: piko is not installed, which is what is said, with Install piko
// offered by the chat; nothing about ACTIVATE.
func TestAMissingPWWithNoSignInSaysPikoIsNotInstalled(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	pk := pikoinstall.Of(m.A)
	pk.FindPW = func() string { return "" }
	pk.Choose = nil
	if o := pk.State(httpReq(t)); o.State != pikoinstall.StateMissing {
		t.Fatalf("the bed's pw is not missing: %q", o.State)
	}
	m.forgetPWCodeAvailability("")
	out := get(t, base+"/api/chat/engine?last=pwcode")
	if out["reason"] != pikoNotInstalled || out["pwcode"] != false || out["onEndpoint"] != false {
		t.Fatalf("engine with pw missing: %v", out)
	}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"engine": "pwcode", "model": "m"}))
	if !strings.Contains(sse, pikoNotInstalled) || !strings.Contains(sse, `"install":true`) {
		t.Fatalf("a message for piko with pw missing:\n%s", sse)
	}
	if strings.Contains(sse, "ACTIVATE") {
		t.Errorf("ACTIVATE named where pw is missing:\n%s", sse)
	}
	if studioAsked(gw) != 0 || len(e.created) != 0 || len(f.created) != 0 {
		t.Errorf("asked: Studio %d, endpoint's %d, account's %d", studioAsked(gw), len(e.created), len(f.created))
	}
	// A new chat whose last choice was piko: the Studio answers in its
	// place, and its note says piko is not installed, with Install piko.
	c2 := m.Conv.Create(nil, "")
	sse = post(t, base, hello(c2.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
	if studioAsked(gw) != 1 || !strings.Contains(sse, "event: engine_fallback") || !strings.Contains(sse, pikoNotInstalled) || !strings.Contains(sse, `"install":true`) {
		t.Fatalf("a new chat for piko with pw missing:\n%s", sse)
	}
	if strings.Contains(sse, "ACTIVATE") {
		t.Errorf("ACTIVATE named where pw is missing:\n%s", sse)
	}
}
