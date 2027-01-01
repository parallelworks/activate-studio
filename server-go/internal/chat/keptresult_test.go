package chat

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// A chat keeps 4,000 characters of a piko step's result: of a shell
// command, its start and its end, so its exit code and what it wrote to
// STDERR last are kept; of another tool, its start, as before.
func TestAKeptCommandKeepsItsEnd(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 3000; i++ {
		b.WriteString("línea\n")
	}
	long := "starting\n" + b.String() + "\nSTDERR:\nmake: *** [all] Error 2\n\nExit code: 2"
	got := keptResult("Bash", long)
	if n := utf8.RuneCountInString(got); n != keptRunes {
		t.Errorf("kept %d runes, want %d", n, keptRunes)
	}
	if !strings.HasPrefix(got, "starting\nlínea\n") || !strings.HasSuffix(got, "\nSTDERR:\nmake: *** [all] Error 2\n\nExit code: 2") {
		t.Errorf("start or end not kept: %q ... %q", got[:40], got[len(got)-60:])
	}
	if !strings.Contains(got, " characters left out ...\n\n") {
		t.Errorf("no word of what was left out")
	}
	if got := keptResult("ReadFile", long); got != sliceRunes(long, keptRunes) {
		t.Errorf("another tool's result is not kept from its start")
	}
	if got := keptResult("Bash", "Exit code: 3"); got != "Exit code: 3" {
		t.Errorf("a short result is not kept whole: %q", got)
	}
}

// A command's end is kept in a turn read back from piko's history too.
func TestAKeptTurnKeepsACommandsEnd(t *testing.T) {
	long := strings.Repeat("1\n", 3000) + "last line\n\nExit code: 3"
	history := historyOf(t,
		userItem("msg_A", "count"),
		map[string]any{"kind": "tool_call", "toolName": "Bash", "toolArgs": `{"command":"seq"}`, "callId": "call_1", "replyId": "msg_A"},
		map[string]any{"kind": "tool_result", "text": long, "callId": "call_1", "replyId": "msg_A"},
		lostItemText("msg_A", "It failed."),
		turnEnd("msg_A"),
	)
	ts := pikoEndedTurns(history, "")
	if len(ts) != 1 || ts[0].tools[0].Result == nil || !strings.HasSuffix(*ts[0].tools[0].Result, "last line\n\nExit code: 3") || ts[0].tools[0].Status != "error" {
		t.Errorf("kept: %+v", ts)
	}
}

// A Studio tool that failed, summed up only as "error", says its own
// words, the first line of its result; another summary stays as it is.
func TestAFailedStudioToolSaysItsOwnWords(t *testing.T) {
	cases := []struct {
		summary, result string
		failed          bool
		want            string
	}{
		{"error", "Tool error: pw workflows list: unknown command \"workflows\" for \"pw\"\nRun 'pw --help' for usage.", true, "pw workflows list: unknown command \"workflows\" for \"pw\""},
		{"failed", "Tool error: no such place: lab-07", true, "no such place: lab-07"},
		{"error", "Tool error: 2026-12-30T10:34:45Z [ERROR] executing request: Get \"https://platform.example/api/workflows/sweep\": dial tcp: lookup platform.example: no such host\n", true, "executing request: Get \"https://platform.example/api/workflows/sweep\": dial tcp: lookup platform.example: no such host"},
		{"error", "path and content are required", true, "path and content are required"},
		{"error", "", true, "error"},
		{"not available", "list_clusters is not available in this Studio, so it did not run.", true, "not available"},
		{"10 hits in 3 of 5 libraries searched", "…", false, "10 hits in 3 of 5 libraries searched"},
		{"error", "an ok tool summed up oddly", false, "error"},
	}
	for _, c := range cases {
		if got := shownSummary(c.summary, c.result, c.failed); got != c.want {
			t.Errorf("shownSummary(%q, %q, %v) = %q, want %q", c.summary, c.result, c.failed, got, c.want)
		}
	}
}
