//go:build !windows

package chat

import (
	"strings"
	"testing"
)

// A reply on an endpoint's model that the endpoint does not serve says so
// first, in the chat's record as the page says it, with the endpoint's
// answer as it came behind the reply's details: on the Studio's own entry
// with a fixed list, where in the Studio to change it; on one made in a
// terminal, piko's commands with its name and address; on one whose
// models are read from its endpoint, nothing more. A 404 about the path
// keeps piko's words.
func TestAModelTheEndpointDoesNotServeIsSaidFirst(t *testing.T) {
	gone := `stream error: API error 404 Not Found: {"object": "error", "message": "The model ` + "`%s`" + ` does not exist.", "type": "NotFoundError", "param": null, "code": 404}`
	list := `{"mine": {"url": "https://mine.example.net/v1", "apiKeyFile": "/k/mine key", "models": [{"id": "tiny"}]},
 "lab": {"url": "https://lab.example.org/v1", "apiKeyFile": "/k/lab", "models": [{"id": "coder"}, {"id": "big"}]},
 "disc": {"url": "https://disc.example.com/v1", "apiKeyFile": "/k/disc"}}`
	const pick = "coder is no longer served by lab. Pick another model under the message box, then send your message again."
	for _, c := range []struct{ model, said, want string }{
		{"inference-server/lab/coder", strings.ReplaceAll(gone, "%s", "coder"),
			pick + "\n\nIts model list is fixed by Model names under Settings, Accounts, OpenAI-compatible endpoint, Advanced: change it there, and piko is given the new list."},
		{"inference-server/mine/tiny", strings.ReplaceAll(gone, "%s", "tiny"),
			"tiny is no longer served by mine. Pick another model under the message box, then send your message again.\n\nIts model list is fixed in piko's entry. To change it, run pw piko inference-servers remove mine, then pw piko inference-servers add mine --url https://mine.example.net/v1 --api-key-file '/k/mine key' --model <model> (one --model for each model to add)."},
		{"inference-server/disc/big-coder", strings.ReplaceAll(gone, "%s", "big-coder"),
			"big-coder is no longer served by disc. Pick another model under the message box, then send your message again."},
		{"inference-server/disc/big-coder", `stream error: API error 404 Not Found: {"detail":"Not Found"}`,
			`piko did not finish this reply: stream error: API error 404 Not Found: {"detail":"Not Found"}`},
		// As pw v8.6.0 says vLLM's, Ollama's and OpenAI's answers now: the
		// message with piko's advice after it, no status and no JSON.
		{"inference-server/disc/big-coder", "The model `big-coder` does not exist.. Fix the connection, or pick another model with `/model`",
			"big-coder is no longer served by disc. Pick another model under the message box, then send your message again."},
		{"inference-server/disc/big-coder", "model 'big-coder' not found. Fix the connection, or pick another model with `/model`",
			"big-coder is no longer served by disc. Pick another model under the message box, then send your message again."},
		{"inference-server/disc/big-coder", "The model `big-coder` does not exist or you do not have access to it.. Fix the connection, or pick another model with `/model`",
			"big-coder is no longer served by disc. Pick another model under the message box, then send your message again."},
		// A wrong path, said so: piko's words as they are.
		{"inference-server/disc/big-coder", "Not Found. Fix the connection, or pick another model with `/model`",
			"piko did not finish this reply: Not Found. Fix the connection, or pick another model with `/model`"},
	} {
		// Whichever daemon answers the chat, piko says the same.
		failing := func() *fakePW {
			return &fakePW{script: []map[string]any{{"type": "error", "content": c.said}}, model: c.model}
		}
		m, base, _, _ := endpointOnlyBed(t, failing(), failing(), list, true)
		chat := m.Conv.Create(nil, "")
		post(t, base, map[string]any{"conversationId": chat.ID, "userMessageId": "u1", "pwcodeModel": c.model, "newChatEngine": "pwcode",
			"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
		got := replyOf(m, chat.ID)
		if body := deref(got.Content); body != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.model, body, c.want)
		}
		if strings.HasPrefix(c.want, "piko did not finish") {
			continue
		}
		answered := strings.TrimSuffix(c.said, ". Fix the connection, or pick another model with `/model`")
		if !strings.Contains(got.Reasoning, "What the endpoint answered: "+answered) {
			t.Errorf("%s: the endpoint's answer is not behind the details: %q", c.model, got.Reasoning)
		}
		if strings.Contains(got.Reasoning, "/model") || strings.Contains(got.Reasoning, "..") {
			t.Errorf("%s: the details keep piko's advice: %q", c.model, got.Reasoning)
		}
	}
}
