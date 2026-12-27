package chat

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// A kept turn's tool calls as piko's history gives them: a tool_call item
// with its arguments under toolArgs, and its result as a tool_result item
// of its own, paired by callId (a result can come before an earlier
// call's). History carries no isError, so a failed call is known by its
// result's first word, as for a turn the Studio follows. A call with no
// result in a turn that ended is not ok, as the Studio's own end of a turn
// marks one still running.
func TestAKeptTurnsToolsAreAsPikosHistoryGivesThem(t *testing.T) {
	history := historyOf(t,
		userItem("msg_A", "look around"),
		map[string]any{"kind": "tool_call", "toolName": "GlobSearch", "toolArgs": `{"pattern": "*"}`, "callId": "call_1", "replyId": "msg_A"},
		map[string]any{"kind": "tool_call", "toolName": "ReadFile", "toolArgs": `{"path": "."}`, "callId": "call_2", "replyId": "msg_A"},
		map[string]any{"kind": "tool_call", "toolName": "Bash", "toolArgs": `{"command": "sleep 99"}`, "callId": "call_3", "replyId": "msg_A"},
		map[string]any{"kind": "tool_result", "text": "Error: read /tmp/w/.: is a directory", "callId": "call_2", "replyId": "msg_A"},
		map[string]any{"kind": "tool_result", "text": "No files matched the pattern.", "callId": "call_1", "replyId": "msg_A"},
		lostItemText("msg_A", "Nothing there."),
		turnEnd("msg_A"),
	)
	ts := pikoEndedTurns(history, "")
	if len(ts) != 1 || ts[0].answers() != "msg_A" {
		t.Fatalf("turns: %+v", ts)
	}
	got := ""
	for _, p := range ts[0].tools {
		r := "<none>"
		if p.Result != nil {
			r = *p.Result
		}
		got += fmt.Sprintf("[%s %s %s %s %q]", p.ID, p.Name, p.Args, p.Status, r)
	}
	want := `[call_1 GlobSearch {"pattern": "*"} ok "No files matched the pattern."]` +
		`[call_2 ReadFile {"path": "."} error "Error: read /tmp/w/.: is a directory"]` +
		`[call_3 Bash {"command": "sleep 99"} error "<none>"]`
	if got != want {
		t.Errorf("tools\n%s\nwant\n%s", got, want)
	}
}

// Opened, the chat keeps that turn's reply with its calls' arguments and
// results in the record, as a turn sent from the page has them.
func TestAReplyKeptOnOpenHasItsToolsArgsAndResults(t *testing.T) {
	sent := time.Now().Add(-10 * time.Minute)
	f := &fakePW{detail: idleDetail(sent.Add(time.Minute),
		userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f"),
		userItem("msg-a", "alpha"),
		map[string]any{"kind": "tool_call", "toolName": "GrepSearch", "toolArgs": `{"pattern": "alpha"}`, "callId": "call_1", "replyId": "msg-a"},
		map[string]any{"kind": "tool_result", "text": "notes.md:3: alpha", "callId": "call_1", "replyId": "msg-a"},
		lostItemText("msg-a", "Found it."), turnEnd("msg-a"))}
	m, base := pwModule(t, f, nil)
	conv := catchUpChat(m, sent, true)
	if code, _, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s1", ""); code != 200 {
		t.Fatalf("the view's read: %d", code)
	}
	settle(m)
	got := repliesOf(m, conv, "u2")
	if len(got) != 1 || len(got[0].Parts) != 1 {
		t.Fatalf("replies %+v", got)
	}
	p := got[0].Parts[0]
	if p.ID != "call_1" || p.Name != "GrepSearch" || p.Args != `{"pattern": "alpha"}` || p.Status != "ok" || p.Result == nil || *p.Result != "notes.md:3: alpha" {
		t.Errorf("the kept call: %+v", p)
	}
}
