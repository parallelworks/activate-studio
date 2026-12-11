package chat

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
)

func commandsModule(t *testing.T) *Module {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": dir, "KB_ROOT": filepath.Join(dir, "kb"), "STUDIO_WEB_DIST": filepath.Join(dir, "web")}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	return New(app.New(cfg, slog.New(slog.DiscardHandler), nil))
}

// Slash commands resolve before the model sees the message, so the names
// people guess at matter as much as the ones that were designed.
func TestSlashCommands(t *testing.T) {
	m := commandsModule(t)
	req := httptest.NewRequest(http.MethodPost, "/api/chat/stream", nil)
	for _, name := range []string{"help", "commands", "skills", "tools", "agents", "personas", "list", "Help"} {
		if _, listing := m.expandSlashCommand(req, "/"+name); listing == nil || !strings.Contains(*listing, "Slash commands resolve before the model sees the message") {
			t.Errorf("/%s does not list the commands", name)
		}
	}

	text, listing := m.expandSlashCommand(req, "/search_kb federation strategy")
	if listing != nil || !strings.Contains(text, "Call the search_kb tool now with arguments derived from: federation strategy") {
		t.Errorf("a built-in tool by name: %q %v", text, listing)
	}

	if _, listing := m.expandSlashCommand(req, "/nosuchthing"); listing == nil || !strings.Contains(*listing, "There is no /nosuchthing command") ||
		!strings.Contains(*listing, "Slash commands resolve before the model sees the message") {
		t.Errorf("an unknown bare command: %v", listing)
	}

	// The leading segment of a pasted path parses as a command name, so
	// anything with more after it reaches the model unchanged.
	for _, msg := range []string{"/shared/corpus/notes.md", "/etc/hosts is the file", "/shared/corpus/file.md is where it lives",
		"what is in this knowledge base?", "use 3/4 of the nodes", "plain text"} {
		if text, listing := m.expandSlashCommand(req, msg); text != "" || listing != nil {
			t.Errorf("%q was taken as a command: %q %v", msg, text, listing)
		}
	}
}

func TestSuggestNext(t *testing.T) {
	conv := func(msgs ...conversations.Message) *conversations.Conversation {
		return &conversations.Conversation{ID: "c", CreatedAt: "x", UpdatedAt: "x", Messages: msgs}
	}
	user := func(id, content string) conversations.Message {
		return conversations.Message{ID: id, Role: "user", Content: llm.Str(content), Timestamp: "x"}
	}
	asst := func(content string, parts ...conversations.Part) conversations.Message {
		return conversations.Message{ID: "a1", Role: "assistant", Content: llm.Str(content), Timestamp: "x", Parts: parts}
	}
	call := func(name, args, result string) conversations.Part {
		return conversations.Part{Kind: "tool_call", ID: "t", Name: name, Args: args, Status: "ok", Result: llm.Str(result)}
	}
	type answer struct {
		After       *string `json:"after"`
		Suggestions []struct {
			Text string `json:"text"`
		} `json:"suggestions"`
	}
	suggest := func(c *conversations.Conversation) answer {
		t.Helper()
		b, err := json.Marshal(SuggestNext(c))
		if err != nil {
			t.Fatal(err)
		}
		var a answer
		if err := json.Unmarshal(b, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	texts := func(a answer) []string {
		out := []string{}
		for _, s := range a.Suggestions {
			out = append(out, s.Text)
		}
		return out
	}

	a := suggest(conv(user("u", "run it"), asst("Launched.", call("run_workflow", `{"name":"activatebatch","dry_run":false}`, `{"run":{"slug":"activatebatch-00013"}}`))))
	if a.After == nil || *a.After != "a1" || !reflect.DeepEqual(texts(a), []string{"Follow run activatebatch-00013 until it finishes and tell me the outcome", "Show me the output of run activatebatch-00013"}) {
		t.Errorf("after a launch: %+v", a)
	}

	if got := texts(suggest(conv(asst("Validated.", call("run_workflow", `{"name":"hellobatch","dry_run":true}`, "ok"))))); len(got) == 0 || got[0] != "Launch hellobatch for real now" {
		t.Errorf("after a dry run: %q", got)
	}
	if got := texts(suggest(conv(asst("Done.", call("watch_run", `{"run":"x-00001"}`, "x-00001: completed"))))); len(got) == 0 || !strings.HasPrefix(got[0], "Summarize the results of x-00001") {
		t.Errorf("after a completed watch: %q", got)
	}
	if got := texts(suggest(conv(asst("It failed.", call("workflow_run_detail", `{"run":"x-00002"}`, "Run x-00002 of w: error"))))); len(got) == 0 || !strings.HasPrefix(got[0], "Explain why x-00002 failed") {
		t.Errorf("after a failure: %q", got)
	}

	// A reply that asks the user something offers nothing.
	for _, c := range []*conversations.Conversation{
		conv(asst("Which partition should I use?", call("hpc_environments", `{"cluster":"vega"}`, "..."))),
		conv(asst("Status.\nNEEDS DECISION: proceed?")),
	} {
		if got := texts(suggest(c)); len(got) != 0 {
			t.Errorf("a question offers %q", got)
		}
	}

	cited := asst("See [proposals/x.md](#open=file:proposals/x.md) for detail.", call("search_kb", `{"query":"x"}`, "hits"))
	if got := texts(suggest(conv(cited))); len(got) == 0 || got[0] != "Open proposals/x.md and summarize it" {
		t.Errorf("after a cited search: %q", got)
	}
	if got := texts(suggest(conv(asst(strings.Repeat("a", 500))))); len(got) == 0 || !strings.Contains(got[0], "sources behind that") {
		t.Errorf("after a long plain answer: %q", got)
	}
	if got := texts(suggest(conv(cited, user("u2", "ok")))); len(got) != 0 {
		t.Errorf("the user spoke last: %q", got)
	}
	if a := suggest(conv()); a.After != nil {
		t.Errorf("an empty conversation: %+v", a)
	}
}
