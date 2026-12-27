//go:build !windows

package chat

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// sayOnEndpoint posts a named message to session s1 as the page does, and
// gives the answer's status and body.
func sayOnEndpoint(t *testing.T, base, text, sendID string) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"text": text, "sendId": sendID})
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", string(b))
	return code, out
}

// A chat on the endpoint, whose daemon (this computer's piko on the
// Studio's endpoint) took a message and then answered nothing, as SIGSTOP
// leaves it: the page is answered that piko gave no answer, and holds the
// message (keptUntilAnswer.ts). Once the daemon answers again, the page
// sends it again under the same name: the daemon took it once, and the
// chat keeps it once.
func TestAnEndpointChatsMessageSentAgainAfterItsPikoWasSilentIsTakenOnce(t *testing.T) {
	t.Cleanup(pwcode.TestWaits(1500*time.Millisecond, 3*time.Second))
	f, e := &fakePW{}, &fakePW{model: labModel}
	m, base, _ := activateDownBed(t, f, e, nil)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w", Endpoint: "lab", EndpointURL: "https://lab.example.org/v1", Model: labModel})
	hold := make(chan struct{})
	namedDaemon(e, hold)
	const name = "1766600000010-0.5"
	code, out := sayOnEndpoint(t, base, "kept while piko was silent", name)
	if code != http.StatusBadGateway {
		t.Fatalf("while silent: %d %v", code, out)
	}
	e.mu.Lock()
	reached := len(e.posts)
	e.mu.Unlock()
	if reached != 1 {
		t.Fatalf("the message did not reach the endpoint's daemon before it went silent (%d posts)", reached)
	}
	// The daemon answers again: what it held, it takes; then the page's repeat.
	close(hold)
	until(t, "the daemon to take the held message", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.messages) == 1 })
	code, again := sayOnEndpoint(t, base, "kept while piko was silent", name)
	if code != http.StatusOK || again["turnId"] != "tn1" {
		t.Fatalf("the repeat: %d %v", code, again)
	}
	e.mu.Lock()
	posts, taken := len(e.posts), len(e.messages)
	e.mu.Unlock()
	if posts != 2 || taken != 1 {
		t.Errorf("the endpoint's daemon got %d posts and took %d messages", posts, taken)
	}
	if n := keptAs(m, c.ID, "kept while piko was silent"); n != 1 {
		t.Errorf("the chat kept it %d times", n)
	}
}

// The same, with the daemon silent before the message: it never reached
// it, and the repeat once it answers is taken, once.
func TestAnEndpointChatsMessageThatNeverReachedItsSilentPikoGoesOnceItAnswers(t *testing.T) {
	t.Cleanup(pwcode.TestWaits(1500*time.Millisecond, 3*time.Second))
	f, e := &fakePW{}, &fakePW{model: labModel}
	m, base, _ := activateDownBed(t, f, e, nil)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w", Endpoint: "lab", EndpointURL: "https://lab.example.org/v1", Model: labModel})
	namedDaemon(e, nil)
	thaw := freeze(t, e, "")
	defer thaw()
	const name = "1766600000011-0.5"
	if code, out := sayOnEndpoint(t, base, "sent once it answers", name); code != http.StatusBadGateway {
		t.Fatalf("while silent: %d %v", code, out)
	}
	thaw()
	// What the frozen daemon held of the first try's asks goes on now.
	time.Sleep(200 * time.Millisecond)
	e.mu.Lock()
	early := len(e.posts)
	e.mu.Unlock()
	if early != 0 {
		t.Fatalf("the message reached the daemon while it was silent (%d posts)", early)
	}
	if code, out := sayOnEndpoint(t, base, "sent once it answers", name); code != http.StatusOK {
		t.Fatalf("the repeat: %d %v", code, out)
	}
	e.mu.Lock()
	taken := len(e.messages)
	e.mu.Unlock()
	if taken != 1 {
		t.Errorf("the endpoint's daemon took %d messages", taken)
	}
	if n := keptAs(m, c.ID, "sent once it answers"); n != 1 {
		t.Errorf("the chat kept it %d times", n)
	}
}
