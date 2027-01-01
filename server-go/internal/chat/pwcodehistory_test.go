package chat

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

func historyOf(t *testing.T, items ...map[string]any) []any {
	t.Helper()
	b, _ := json.Marshal(items)
	v, err := jsonv.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	return jsonv.Arr(v)
}

// Without piko's ids (a pw code that gives none), a message is named by its
// session, its turn and its place there: read again, it is the same; two
// that say the same are two. What the Studio added after the person's
// words is not theirs: the history is read without it.
func TestAMessageWithoutPikosIDIsNamedByItsPlace(t *testing.T) {
	m, _, _, _ := newTestModule(t, nil)
	history := historyOf(t,
		map[string]any{"kind": "user", "text": "go" + m.studioWords("the Studio's")},
		map[string]any{"kind": "user", "text": "continue"},
		map[string]any{"kind": "user", "text": "continue"},
		map[string]any{"kind": "assistant", "text": "Done."},
		map[string]any{"kind": "turn_end", "turnEnd": map[string]any{"durationMs": 5}},
		map[string]any{"kind": "user", "text": "with", "messageId": "msg-7", "replyId": "msg-7"},
		map[string]any{"kind": "turn_end"},
	)
	history = jsonv.Arr(m.cutToldOf(history))
	a, again := pikoTurns("s1", history, ""), pikoTurns("s1", history, "")
	if len(a) != 2 || len(a[0].users) != 3 || a[0].users[0].text != "go" || a[0].reply != "Done." || !a[0].ended || a[1].users[0].id != "pwm-msg-7" {
		t.Fatalf("%+v", a)
	}
	if a[0].users[1].id == a[0].users[2].id || a[0].users[1].id != again[0].users[1].id {
		t.Errorf("ids %q %q, read again %q", a[0].users[1].id, a[0].users[2].id, again[0].users[1].id)
	}
	if other := pikoTurns("s2", history, ""); other[0].users[1].id == a[0].users[1].id {
		t.Errorf("another session's message has the same id")
	}
}

// A turn's end, as piko's history shows it: a turn_end; an error, which
// names the turn (a turn_end follows it); the mark of a stop, which names
// the turn and has no turn_end after it. The reply a running turn is
// writing names that turn and does not end it, and a prompt it announced
// and has not recorded begins it. A stretch with no end shown is not ended.
func TestATurnsEndInPikosHistory(t *testing.T) {
	u := func(text, id string) map[string]any {
		return map[string]any{"kind": "user", "text": text, "messageId": id, "replyId": id}
	}
	history := historyOf(t,
		u("take 15s alpha one", "msg_A"),
		map[string]any{"kind": "assistant", "text": "first", "replyId": "msg_A"},
		u("bravo two", "msg_B"),
		u("charlie three", "msg_C"),
		map[string]any{"kind": "assistant", "text": "Hello.", "replyId": "msg_C"},
		map[string]any{"kind": "turn_end", "turnEnd": map[string]any{"durationMs": 15016}, "replyId": "msg_C"},
		u("model fails", "msg_D"),
		map[string]any{"kind": "notice", "text": "Retrying", "replyId": "msg_D"},
		map[string]any{"kind": "error", "text": "refused", "turnId": "tn-2", "replyId": "msg_D"},
		map[string]any{"kind": "turn_end", "replyId": "msg_D"},
		u("take 2s first", "msg_E"),
		map[string]any{"kind": "assistant", "text": "Answer", "replyId": "msg_E"},
		u("steered slow", "msg_F"),
		map[string]any{"kind": "assistant", "text": "[Request interrupted by the user.]", "turnId": "tn-3", "replyId": "msg_F"},
		u("running", "msg_G"),
		map[string]any{"kind": "assistant", "text": "writing", "turnId": "tn-4", "replyId": "msg_G"},
	)
	got := ""
	for _, tn := range pikoTurns("s1", history, "tn-4") {
		got += fmt.Sprintf("[%s %v %q", tn.id, tn.ended, tn.reply)
		for _, s := range tn.users {
			got += " " + s.piko
		}
		got += "]"
	}
	want := `[ true "Hello." msg_A msg_B msg_C][tn-2 true "" msg_D][tn-3 true "Answer" msg_E msg_F][ false "writing" msg_G]`
	if got != want {
		t.Errorf("turns\n%s\nwant\n%s", got, want)
	}
	// Read as it ended, the mark of the stop is not the reply of a turn
	// still running.
	announced := historyOf(t,
		u("one", "msg_1"),
		map[string]any{"kind": "user", "text": "two", "messageId": "msg_2", "turnId": "tn-9"},
	)
	if ts := pikoTurns("s1", announced, "tn-9"); len(ts) != 2 || ts[0].ended || ts[1].id != "tn-9" || ts[1].ended {
		t.Errorf("announced: %+v", ts)
	}
}
