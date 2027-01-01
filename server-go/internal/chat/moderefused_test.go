package chat

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// What piko 0.17.0 (pw v8.6.0) gave as the result of a step its mode
// refused, read from a real session, and the other words piko's source has
// for the same refusal (0.9.0 to 0.18.1).
var pikoModeRefusals = map[string]string{
	"Error: WriteFile is not available in read-only mode":                                   "read-only",
	"Error: read-only mode allows only non-mutating shell commands (file write with touch)": "read-only",
	"Error: plan mode only allows edits to plan files (PLAN.md, plan.md, **/plans/**/*.md)": "plan",
	"Error: NotebookEdit is not available in plan mode":                                     "plan",
	"Error: plan mode allows only non-mutating shell commands (output redirection)":         "plan",
	"Error: mcp__studio__write_kb_file is not available in read-only mode":                  "read-only",
}

func TestModeRefusedReadsPikosWords(t *testing.T) {
	for result, want := range pikoModeRefusals {
		if got := modeRefused(result); got != want {
			t.Errorf("modeRefused(%q) = %q, want %q", result, got, want)
		}
	}
	for _, result := range []string{
		"",
		"Error: open notes.txt: permission denied",
		"Error: subagents not available in this mode",
		"Error: PermissionRequest hook denied WriteFile: not today",
		"Wrote notes.txt. The file is not available in read-only mode until it is saved.",
		"Error: the user denied this",
	} {
		if got := modeRefused(result); got != "" {
			t.Errorf("modeRefused(%q) = %q, want none", result, got)
		}
	}
}

func refusedPart(name, args, result string) conversations.Part {
	return conversations.Part{Kind: "tool_call", ID: name + args, Name: name, Args: args, Status: "error", Result: &result}
}

// A step the chat's own mode refused is not offered for a retry, which
// would be refused the same way; another failed step still is.
func TestAStepTheModeRefusedIsNotOfferedForARetry(t *testing.T) {
	for result := range pikoModeRefusals {
		for _, s := range suggestionTexts(t, refusedPart("WriteFile", `{"path":"notes.txt"}`, result)) {
			if strings.HasPrefix(s, "Retry") {
				t.Errorf("after %q: offered %q", result, s)
			}
		}
	}
	got := suggestionTexts(t,
		refusedPart("write_kb_file", `{"path":"notes.txt"}`, "Error: mcp__studio__write_kb_file is not available in read-only mode"),
		refusedPart("write_kb_file", `{"path":"other.xlsx"}`, "Error: the library is full"))
	if !hasText(got, "Retry the step that failed (writing other.xlsx) and explain what went wrong") {
		t.Errorf("the other failed step: %q", got)
	}
}
