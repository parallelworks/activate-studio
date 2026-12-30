package chat

import (
	"fmt"
	"strings"
	"testing"
)

// A piko step that failed is failed, and one that went through is ok,
// though its file or its command's output begins with the word Error. piko
// sends no isError for a call of its own tools that failed, and its history
// has none: the results below are those a real piko gave, built from its
// source and run with a model of the test's own, word for word.

var stepsFailed = [][2]string{
	{"WriteFile", "Error executing WriteFile: path is required"},
	{"EditFile", "Error executing EditFile: path is required"},
	{"WriteFiles", `Error: unknown tool "WriteFiles"`},
	{"ReadFile", "Error executing ReadFile: open file: openat nofolder/x.txt: no such file or directory"},
	{"WriteFile", "Error executing WriteFile: create directories: mkdir /w/keep.txt: not a directory"},
	{"WriteFile", "Error executing WriteFile: open /usr/lib/.denied.txt.pw-tmp-1781024418: permission denied"},
	{"WriteFile", "Error executing WriteFile: open /w/ro/.x.txt.pw-tmp-647258019: read-only file system"},
	{"WriteFile", "Error executing WriteFile: write /w/full/.x.txt.pw-tmp-1275768617: no space left on device"},
	{"EditFile", "Error: old_string not found in file. Make sure the string matches exactly, including whitespace and indentation."},
	{"Bash", "Exit code: 3"},
	{"Bash", "STDERR:\nls: cannot access '/nofolder': No such file or directory\n\nExit code: 2"},
	{"Bash", "Error executing Bash: command is required"},
	{"Bash", `Error: invalid workdir "/w/nofolder": stat /w/nofolder: no such file or directory`},
	{"Bash", "Exit code: -1"},
	{"WebFetch", `Error fetching URL: Get "http://192.0.2.4:9/": dial tcp 192.0.2.4:9: connect: connection refused`},
	{"WebFetch", "HTTP 404: 404 File not found"},
	{"WebFetch", "Error executing WebFetch: url must start with http:// or https://"},
	{"GrepSearch", "ripgrep error (exit 2): rg: /w/nofolder: No such file or directory (os error 2)\n"},
	{"search_kb", "Tool error: ext is read only here."},
}

var stepsThrough = [][2]string{
	{"WriteFile", "Wrote 39 bytes to /w/err.txt"},
	{"ReadFile", "     1\tError: this line is the file's content\n"},
	{"Bash", "Error: printed by a command that succeeded\n"},
	{"Bash", "Error: printed by a command that succeeded\n\n(OS sandbox selected: landlock: file creation, removal and content writes limited to allowed folders; metadata and protected paths within those folders not locked; pw state not hidden; new sockets blocked)"},
	{"Bash", "Error: one\nError: two\n"},
	{"Bash", "STDERR:\nError: on stderr\n"},
	{"Bash", "Error executing WriteFile: path is required\n"},
	{"Bash", "(no output)"},
	{"WebFetch", "HTTP 200\n\nError: served by the page\n"},
	{"GrepSearch", "Found 1 file\nerr.txt"},
	{"search_kb", "notes/error.md\nmore"},
}

func TestPikosWordsSayWhetherAStepFailed(t *testing.T) {
	for _, s := range stepsFailed {
		if !stepFailed(s[0], s[1]) {
			t.Errorf("%s %q is not failed", s[0], s[1])
		}
	}
	for _, s := range stepsThrough {
		if stepFailed(s[0], s[1]) {
			t.Errorf("%s %q is failed", s[0], s[1])
		}
	}
}

const (
	writeArgs = `{"file_path":"/home/alex/notes/plan.txt","content":"written by the model\n"}`
	echoArgs  = `{"command":"echo 'Error: printed by a command that succeeded'"}`
)

// While the reply streams and in the chat's record: the write piko could
// not do is failed, the command that printed Error is ok.
func TestAPikoStepIsFailedByItsWordsWhileItStreams(t *testing.T) {
	f := &fakePW{script: []map[string]any{
		{"type": "tool_start", "name": "WriteFile", "args": writeArgs, "callId": "c1"},
		{"type": "tool_end", "name": "WriteFile", "result": "Error executing WriteFile: path is required", "callId": "c1"},
		{"type": "tool_start", "name": "Bash", "args": echoArgs, "callId": "c2"},
		{"type": "tool_end", "name": "Bash", "result": "Error: printed by a command that succeeded\n", "callId": "c2"},
		{"type": "chunk", "content": "Done."},
		{"type": "done", "content": "Done.", "turn": map[string]any{"model": "m1"}},
	}}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "write plan.txt"}}})
	for _, want := range []string{
		`"phase":"result","id":"c1","name":"WriteFile","summary":"Error executing WriteFile: path is required","error":true`,
		`"phase":"result","id":"c2","name":"Bash","summary":"Error: printed by a command that succeeded","error":false`,
	} {
		if !strings.Contains(sse, want) {
			t.Errorf("missing %q in\n%s", want, sse)
		}
	}
	got := m.Conv.Get(c.ID)
	last := got.Messages[len(got.Messages)-1]
	status := ""
	for _, p := range last.Parts {
		status += fmt.Sprintf("[%s %s]", p.ID, p.Status)
	}
	if status != "[c1 error][c2 ok]" {
		t.Errorf("recorded: %s", status)
	}
}

// A turn the chat keeps from piko's history reads its steps the same way.
func TestAKeptTurnsStepIsFailedByItsWords(t *testing.T) {
	history := historyOf(t,
		userItem("msg_A", "write plan.txt"),
		map[string]any{"kind": "tool_call", "toolName": "WriteFile", "toolArgs": writeArgs, "callId": "call_1", "replyId": "msg_A"},
		map[string]any{"kind": "tool_result", "text": "Error executing WriteFile: path is required", "callId": "call_1", "replyId": "msg_A"},
		map[string]any{"kind": "tool_call", "toolName": "Bash", "toolArgs": echoArgs, "callId": "call_2", "replyId": "msg_A"},
		map[string]any{"kind": "tool_result", "text": "Error: printed by a command that succeeded\n", "callId": "call_2", "replyId": "msg_A"},
		lostItemText("msg_A", "Done."),
		turnEnd("msg_A"),
	)
	ts := pikoEndedTurns(history, "")
	if len(ts) != 1 {
		t.Fatalf("turns: %+v", ts)
	}
	status := ""
	for _, p := range ts[0].tools {
		status += fmt.Sprintf("[%s %s]", p.ID, p.Status)
	}
	if status != "[call_1 error][call_2 ok]" {
		t.Errorf("kept: %s", status)
	}
}
