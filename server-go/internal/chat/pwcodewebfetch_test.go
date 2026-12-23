package chat

import (
	"strings"
	"testing"
)

// A chat on an endpoint starts without WebFetch, its subagents too: piko
// fetches a page without asking, in every mode. A chat on ACTIVATE's
// models keeps it.
func TestAnEndpointChatStartsWithoutWebFetch(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	for i, c := range []struct {
		model string
		off   bool
	}{
		{"inference-server/lab/coder-32b", true},
		{"me:openai/gpt-5", false},
		{"", false},
	} {
		conv := m.Conv.Create(nil, "")
		chose := map[string]any{}
		if c.model != "" {
			chose["pwcodeModel"] = c.model
		}
		startMessage(t, base, conv.ID, "u1", chose)
		a := startAgents(f, i)
		if got := strings.Contains(a, `"disallowedTools":["WebFetch"]`); got != c.off {
			t.Errorf("%q: WebFetch off %v, want %v: %s", c.model, got, c.off, a)
		}
	}
}
