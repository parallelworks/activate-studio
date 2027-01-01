//go:build !windows

package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// whoBed is an endpoint-only bed whose piko list has lab, the entry the
// Studio handed piko, and mine, one the person added in a terminal, both
// with model coder and their key kept as key says: "variable"
// (apiKeyEnv), "file" (apiKeyFile), "keychain" or "none" (nothing in the
// list; the Studio's record says which for lab). signedIn: ACTIVATE lets
// the account's piko answer.
func whoBed(t *testing.T, f, e *fakePW, key string, signedIn bool) (*Module, string) {
	t.Helper()
	entry := func(u string) map[string]any {
		v := map[string]any{"url": u, "models": []any{map[string]any{"id": "coder"}}}
		switch key {
		case "variable":
			v["apiKeyEnv"] = "PIKO_KEY"
		case "file":
			v["apiKeyFile"] = "/k/" + strings.TrimPrefix(u, "https://")
		}
		return v
	}
	list, _ := json.Marshal(map[string]any{"lab": entry("https://lab.example.org/v1"), "mine": entry("https://mine.example.net/v1")})
	m, base, _, _ := endpointOnlyBed(t, f, e, string(list), true)
	token := map[string]string{"file": "file", "keychain": "keychain"}[key]
	rec, _ := json.Marshal(map[string]any{"lab": map[string]any{"url": "https://lab.example.org/v1", "token": token, "studio": true, "at": "2026-12-01T00:00:00Z"}})
	os.WriteFile(filepath.Join(m.A.Cfg.IndexBase, "piko", "endpoints.json"), rec, 0o600)
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return signedIn }
	if m.chatSignedIn(httpReq(t)) != signedIn {
		t.Fatalf("signed in %v, want %v", !signedIn, signedIn)
	}
	return m, base
}

// Which piko answers a new chat's first message on an endpoint's model,
// for each way the entry keeps its key, signed in to ACTIVATE or not, on
// the entry the Studio handed piko or one the person made. The endpoint
// daemon answers only on the Studio's entry, or where no sign-in lets the
// account's piko answer; an entry of the person's own, signed in, is the
// account's daemon's, as in v1.236. A key in a variable, which the
// endpoint daemon is not given, is said in the Studio's words, and piko is
// sent nothing.
//
// v1.236 is what v1.236 did with the same message: "account" (its daemon
// answered), "studio" (no piko without a sign-in: the Studio assistant
// answered), "" where the cell did not exist (v1.236 made no entry of its
// own in piko's list).
func TestWhichPikoAnswersAnEndpointChat(t *testing.T) {
	for _, key := range []string{"variable", "file", "keychain", "none"} {
		for _, signedIn := range []bool{true, false} {
			for _, ours := range []bool{true, false} {
				name, v1236 := "mine", "account"
				if !signedIn {
					v1236 = "studio"
				}
				if ours {
					name, v1236 = "lab", ""
				}
				want := "account"
				if ours || !signedIn {
					want = "endpoint"
					if key == "variable" {
						want = "said"
					}
				}
				t.Run(fmt.Sprintf("%s/signedIn=%v/ours=%v", key, signedIn, ours), func(t *testing.T) {
					model := "inference-server/" + name + "/coder"
					f, e := &fakePW{script: helloTurn, model: model}, &fakePW{script: helloTurn, model: model}
					m, base := whoBed(t, f, e, key, signedIn)
					c := m.Conv.Create(nil, "")
					sse := post(t, base, hello(c.ID, map[string]any{"pwcodeModel": model, "newChatEngine": "pwcode"}))
					got := "none"
					switch {
					case len(e.created) == 1 && len(f.created) == 0:
						got = "endpoint"
					case len(f.created) == 1 && len(e.created) == 0:
						got = "account"
					case len(e.created) == 0 && len(f.created) == 0 && strings.Contains(sse, pwcode.KeyInVariable(name, "PIKO_KEY")):
						got = "said"
					}
					if got != want {
						t.Fatalf("answered by %s, want %s (v1.236: %q); endpoint's made %d, account's made %d\n%s", got, want, v1236, len(e.created), len(f.created), sse)
					}
					if l := m.Conv.Get(c.ID).PWCode; got == "endpoint" && (l == nil || l.Endpoint != name) || got == "account" && (l == nil || l.Endpoint != "") {
						t.Errorf("link %+v", l)
					}
					if strings.Contains(sse, "PIKO_KEY is not set") {
						t.Errorf("piko's own words about the variable:\n%s", sse)
					}
				})
			}
		}
	}
}

// v1236Link is a chat's link as v1.236 wrote it, on an endpoint's model in
// the account's daemon: v1.236 had no endpoint daemon, and no Endpoint in
// its record. Its createdAt is recent, so its MCP token still holds.
const v1236Link = `{"site":"local","session":"s1","model":"inference-server/%s/coder","createdAt":%q,"lastMessage":"pwc-1"}`

// A chat keeps the daemon it began on. One made by v1.236 on an endpoint's
// model, on the person's entry or on one the Studio has since made, goes on
// in the account's daemon; once the sign-in ends it says what it says now.
func TestAChatMadeByV1236StaysOnTheAccountsDaemon(t *testing.T) {
	for _, name := range []string{"mine", "lab"} {
		t.Run(name, func(t *testing.T) {
			model := "inference-server/" + name + "/coder"
			f, e := &fakePW{script: helloTurn, model: model, mcp: "ok"}, &fakePW{script: helloTurn, model: model}
			m, base := whoBed(t, f, e, "file", true)
			var l conversations.PWCodeLink
			if err := json.Unmarshal([]byte(fmt.Sprintf(v1236Link, name, m.Conv.Now())), &l); err != nil {
				t.Fatal(err)
			}
			c := m.Conv.Create(nil, "")
			m.Conv.SetPWCode(c.ID, &l)
			sse := post(t, base, hello(c.ID, map[string]any{"userMessageId": "u2", "pwcodeModel": model}))
			if len(f.messages) != 1 || len(f.created) != 0 || len(e.created) != 0 || len(e.messages) != 0 {
				t.Fatalf("account's: %d sent, %d made; endpoint's: %d made, %d sent\n%s", len(f.messages), len(f.created), len(e.created), len(e.messages), sse)
			}
			if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Session != "s1" || l.Endpoint != "" {
				t.Errorf("link %+v", l)
			}
			m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
			sse = post(t, base, hello(c.ID, map[string]any{"userMessageId": "u3", "pwcodeModel": model}))
			if len(f.messages) != 1 || len(e.messages) != 0 || !strings.Contains(sse, "This chat's piko session was made with ACTIVATE") {
				t.Fatalf("signed out: account's %d sent, endpoint's %d\n%s", len(f.messages), len(e.messages), sse)
			}
		})
	}
}

// A chat begun on the person's own entry stays where it began: in the
// account's daemon when it began signed in, in the endpoint daemon when it
// began without, whatever the sign-in becomes.
func TestAChatOnThePersonsEntryKeepsItsDaemon(t *testing.T) {
	model := "inference-server/mine/coder"
	f, e := &fakePW{script: helloTurn, model: model}, &fakePW{script: helloTurn, model: model}
	m, base := whoBed(t, f, e, "file", false)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"pwcodeModel": model, "newChatEngine": "pwcode"}))
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	sse := post(t, base, hello(c.ID, map[string]any{"userMessageId": "u2", "pwcodeModel": model}))
	if len(e.created) != 1 || len(e.messages) != 2 || len(f.created) != 0 || len(f.messages) != 0 {
		t.Fatalf("begun without a sign-in: endpoint's %d made, %d sent; account's %d made, %d sent\n%s", len(e.created), len(e.messages), len(f.created), len(f.messages), sse)
	}
	d := m.Conv.Create(nil, "")
	post(t, base, hello(d.ID, map[string]any{"pwcodeModel": model, "newChatEngine": "pwcode"}))
	if len(f.created) != 1 || len(f.messages) != 1 || len(e.created) != 1 {
		t.Fatalf("begun signed in: account's %d made, %d sent; endpoint's %d made", len(f.created), len(f.messages), len(e.created))
	}
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	sse = post(t, base, hello(d.ID, map[string]any{"userMessageId": "u2", "pwcodeModel": model}))
	if len(f.messages) != 1 || len(e.messages) != 2 || !strings.Contains(sse, "This chat's piko session was made with ACTIVATE") {
		t.Fatalf("signed out: account's %d sent, endpoint's %d\n%s", len(f.messages), len(e.messages), sse)
	}
}
