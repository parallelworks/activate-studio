package chat

import (
	"encoding/json"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// Without piko's ids (a pw code that gives none), a message is named by its
// session, its turn and its place there: read again, it is the same; two
// that say the same are two. What the Studio added after the person's
// words is not theirs.
func TestAMessageWithoutPikosIDIsNamedByItsPlace(t *testing.T) {
	b, _ := json.Marshal([]any{
		map[string]any{"kind": "user", "text": "go" + relayInstructionsHead + "the Studio's", "turnId": "tn-1"},
		map[string]any{"kind": "user", "text": "continue", "turnId": "tn-1"},
		map[string]any{"kind": "user", "text": "continue", "turnId": "tn-1"},
		map[string]any{"kind": "assistant", "text": "Done.", "turnId": "tn-1"},
		map[string]any{"kind": "user", "text": "with", "turnId": "tn-2", "messageId": "msg-7"},
	})
	v, err := jsonv.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	history := jsonv.Arr(v)
	a, again := pikoTurns("s1", history), pikoTurns("s1", history)
	if len(a) != 2 || len(a[0].users) != 3 || a[0].users[0].text != "go" || a[0].reply != "Done." || a[1].users[0].id != "pwm-msg-7" {
		t.Fatalf("%+v", a)
	}
	if a[0].users[1].id == a[0].users[2].id || a[0].users[1].id != again[0].users[1].id {
		t.Errorf("ids %q %q, read again %q", a[0].users[1].id, a[0].users[2].id, again[0].users[1].id)
	}
	if other := pikoTurns("s2", history); other[0].users[1].id == a[0].users[1].id {
		t.Errorf("another session's message has the same id")
	}
}
