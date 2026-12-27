package pwcode

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// The key saved under Settings, Accounts, added or removed beside a chat on
// the person's endpoint, in either order: the endpoint daemon is never
// given it, never stopped for it, and the chat stays on its endpoint; a
// move of it to a platform's model, or a new one there, goes nowhere else.
func TestAnAccountsKeyLeavesTheEndpointDaemonAsItIs(t *testing.T) {
	for _, keyFirst := range []bool{false, true} {
		name := "endpoint first"
		if keyFirst {
			name = "key first"
		}
		t.Run(name, func(t *testing.T) {
			b := newEndpointBed(t, map[string]string{"PW_API_KEY": "", "OPENAI_API_KEY": "", "PW_CONTEXT": ""})
			madeHere(t, b.s, map[string]string{"lab": "https://lab.example.org/v1"})
			key := ""
			b.s.p.OwnKeys = func(_ *http.Request, owner string) (*platform.Cred, *platform.Cred) {
				if owner != platform.SingleOwner || key == "" {
					return nil, nil
				}
				return &platform.Cred{Key: key}, nil
			}
			ctx := context.Background()
			if keyFirst {
				key = keyFor(b.s.p.StudioHost())
				if AccountsKey(b.s.p) == "" {
					t.Fatalf("the key is not what turns piko on (studio %q)", b.s.p.StudioHost())
				}
			}
			if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
				t.Fatal(err)
			}
			ran := b.started()
			if strings.Contains(ran, "made-up-secret") || strings.Contains(ran, "PW_API_KEY") {
				t.Fatalf("the endpoint daemon was given the key:\n%s", ran)
			}
			// Added, or removed, while the endpoint's chat is there.
			if keyFirst {
				key = ""
			} else {
				key = keyFor(b.s.p.StudioHost())
				if AccountsKey(b.s.p) == "" {
					t.Fatal("the key is not what turns piko on")
				}
			}
			b.s.SettleOwnKey(ctx)
			if _, err := b.s.Endpoint().Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "hi"), 0); err != nil {
				t.Fatal(err)
			}
			got := b.stand.took()
			if !slices.Contains(got, "POST /v1/sessions/e1/messages") || slices.Contains(got, "POST /v1/shutdown") {
				t.Errorf("the endpoint's was sent %v", got)
			}
			if b.started() != ran {
				t.Error("the endpoint daemon was started again")
			}
			b.stand.mu.Lock()
			on := b.stand.models["e1"]
			b.stand.mu.Unlock()
			if on != "inference-server/lab/coder" {
				t.Errorf("the chat is on %q", on)
			}
			for _, c := range []Client{b.s.Local(), b.s.own} {
				if _, err := c.Call(ctx, "PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("model", "inference-server/lab/coder"), 0); err == nil {
					t.Errorf("%v took the endpoint's chat", c)
				}
				if _, err := c.Call(ctx, "POST", "/v1/sessions", endpointSession("inference-server/lab/coder"), 0); err == nil {
					t.Errorf("%v took a chat on the endpoint", c)
				}
			}
		})
	}
}
