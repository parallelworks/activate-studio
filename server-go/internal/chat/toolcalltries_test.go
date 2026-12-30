package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// heldCtx is the Studio's own tools, keeping the context each call ran
// with.
type heldCtx struct {
	goTools
	got chan context.Context
}

func (h heldCtx) Execute(r *http.Request, name, args string, ctx ToolCtx) (*Outcome, error) {
	h.got <- r.Context()
	return h.goTools.Execute(r, name, args, ctx)
}

// A tool call is no act of its own. A piko turn of five searches on the
// Studio's address (each request marked as a person's, as dispatch marks
// it) and five more over the relay try a computer that refused the
// sign-in once in all within ten minutes, and are told in between what the
// refusal said.
func TestToolCallsTryARefusedComputerOnceInTenMinutes(t *testing.T) {
	platformFromCLI(t)
	key := keyFor("platform.example")
	m := parityModule(t, relayPlatform(t, "platform.example", key))
	got := make(chan context.Context, 20)
	m.Tools = heldCtx{goTools{m}, got}

	var n atomic.Int64
	p := remote.New(remote.Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		n.Add(1)
		return exec.Command("bash", "-c", "echo 'me@box: Permission denied (publickey).' >&2; exit 255")
	}})
	t.Cleanup(p.Shutdown)
	site, err := remote.SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.RunOnce(remote.Auto(context.Background()), site, "", []string{"true"}, 10*time.Second, nil)
	search := func(got <-chan context.Context, what func() string) {
		t.Helper()
		var ctx context.Context
		select {
		case ctx = <-got:
		case <-time.After(10 * time.Second):
			t.Fatalf("the tool never ran: %s", what())
		}
		if _, err := p.RunOnce(ctx, site, "", []string{"true"}, 10*time.Second, nil); err == nil || !strings.Contains(err.Error(), "Permission denied") {
			t.Fatalf("a search after the refusal is told %v", err)
		}
	}
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_kb","arguments":{"query":"x"}}}`
	for range 5 {
		r := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(call))
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(remote.ActOfRequest(r.Context(), r.Header))
		w := httptest.NewRecorder()
		if err := m.mcpPost(w, r); err != nil {
			t.Fatal(err)
		}
		search(got, w.Body.String)
	}
	tr := &toolsRelay{m: m, who: localViewer}
	for range 5 {
		a := tr.answer([]byte(call))
		search(got, func() string { return a })
	}
	if n.Load() != 2 {
		t.Fatalf("ten tool calls after the refusal: %d logins in all, want 2 (the refusal and one try)", n.Load())
	}
}
