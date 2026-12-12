package llm

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A turn the API pauses, to be sent back and continued, is not a finished
// answer: it ends as length, streamed or whole.
func TestAPausedTurnIsNotAFinishedAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		sseEvents(w,
			map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_01Paused", "type": "message", "role": "assistant", "model": "claude-opus-5-5", "content": []any{}, "usage": map[string]any{"input_tokens": 30, "output_tokens": 1}}},
			map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}},
			map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "The survey covers four stations; "}},
			map[string]any{"type": "content_block_stop", "index": 0},
			map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "pause_turn", "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 12}},
			map[string]any{"type": "message_stop"})
	}))
	defer srv.Close()
	c := newTestClient()
	for _, stream := range []bool{false, true} {
		b := fmt.Sprintf(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"Which stations does the survey cover?"}],"stream":%v}`, stream)
		req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/v1/chat/completions", strings.NewReader(b))
		req.Header = Headers(anthropicKey, anthropicEP)
		res, err := c.Do(req, anthropicEP)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.Contains(string(out), "four stations") || !strings.Contains(string(out), `"finish_reason":"length"`) || strings.Contains(string(out), `"finish_reason":"stop"`) {
			t.Errorf("stream %v: a paused turn reads as finished: %s", stream, out)
		}
	}
}
