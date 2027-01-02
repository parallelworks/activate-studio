package chat

import (
	"encoding/json"
	"strings"
	"testing"
)

// phases are the "model" events of a stream, in order.
func phases(sse string) string {
	var out []string
	for _, b := range strings.Split(sse, "\n\n") {
		if d, ok := strings.CutPrefix(b, "event: model\ndata: "); ok {
			var v struct {
				Phase string `json:"phase"`
			}
			json.Unmarshal([]byte(d), &v)
			out = append(out, v.Phase)
		}
	}
	return strings.Join(out, " ")
}

// The page hears when the model is asked, and what came of it, also where
// it is a tool call, whose text the page is shown only once it is whole.
func TestTheStreamSaysWhatTheModelDoes(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, nil)
	call := []any{map[string]any{"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": "list_kb_dir", "arguments": `{"path":""}`}}}
	gw.load([]reply{
		{frames: []any{delta(map[string]any{"role": "assistant", "content": ""}), delta(map[string]any{"reasoning_content": "Where is it?"}), delta(map[string]any{"tool_calls": call}), finish("tool_calls")}},
		text("Here."),
	})
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c-says", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "list my files"}}})
	// The empty first piece many endpoints send at once is not an answer.
	if got := phases(sse); got != "asked thinks writes asked writes" {
		t.Errorf("phases: %q in %q", got, sse)
	}
	if i, j := strings.Index(sse, `"phase":"writes"`), strings.Index(sse, `"phase":"call"`); i < 0 || j < i {
		t.Errorf("the call is said to be written before it is whole: %d %d", i, j)
	}
}

// A page that opens the chat while the model is silent reads the same.
func TestGeneratingSaysHowLongTheModelWasSilent(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, nil)
	release := make(chan struct{})
	defer close(release)
	gw.load([]reply{{frames: []any{delta(map[string]any{"role": "assistant", "content": ""}), delta(map[string]any{"content": "Late."}), finish("stop")}, wait: release}})
	leave, gone := startReply(t, srv.URL, "c-silent", release)
	var model map[string]any
	ask := func() bool {
		g := generatingOf(t, srv.URL, "c-silent")
		model, _ = g["model"].(map[string]any)
		return model["phase"] == "asked"
	}
	until(t, "the model to be asked", ask)
	leave()
	<-gone
	until(t, "300 ms of silence", func() bool {
		ask()
		ms, _ := model["heardMs"].(float64)
		return ms >= 300
	})
	if began, _ := model["beganMs"].(float64); model["spoke"] != false || began < model["heardMs"].(float64) {
		t.Errorf("%v", model)
	}
}

// A model that stops sending is said to have, not called an internal error.
func TestAModelThatStopsSendingIsNamedAsTheReason(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, map[string]string{"STUDIO_STREAM_IDLE_MS": "1000"})
	release := make(chan struct{})
	defer close(release)
	gw.load([]reply{{frames: []any{delta(map[string]any{"role": "assistant", "content": ""}), delta(map[string]any{"content": "Late."}), finish("stop")}, wait: release}})
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c-stops", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	if !strings.Contains(sse, "The model sent nothing for 1 seconds, so the reply was stopped.") || strings.Contains(sse, "internal error") {
		t.Errorf("%q", sse)
	}
}
