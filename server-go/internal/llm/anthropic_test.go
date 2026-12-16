package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
)

const anthropicKey = "sk-ant-api03-test-0001"

var anthropicEP = &modelkeys.Endpoint{Auth: "x-api-key", Protocol: "anthropic"}

const searchTool = `{"type":"function","function":{"name":"search_kb","description":"Search the knowledge base.","parameters":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}}`

// staleThinking is a thinking block whose conversation has since changed.
const staleThinking = `{"type":"thinking","thinking":"The user wants the 2019 survey.","signature":"EqQBCkYIBxgCKkBstale"}`

type seenRequest struct {
	path, query string
	header      http.Header
	body        map[string]any
	raw         string
}

// fakeAnthropic answers /v1/messages and /v1/models the way the API does,
// and keeps every request.
type fakeAnthropic struct {
	mu   sync.Mutex
	seen []seenRequest
	srv  *httptest.Server
}

func newFakeAnthropic(t *testing.T) *fakeAnthropic {
	f := &fakeAnthropic{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAnthropic) requests() []seenRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seenRequest(nil), f.seen...)
}

func apiError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{"type": typ, "message": msg}})
	_, _ = w.Write(b)
}

func sseEvents(w http.ResponseWriter, events ...map[string]any) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		b, _ := json.Marshal(e)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], b)
	}
}

// streamed is a whole answer as the API streams it: thinking, text in two
// pieces, then any tool calls.
func streamed(w http.ResponseWriter, model, thinking, text string, calls [][2]string, cacheRead int) {
	ev := []map[string]any{{"type": "message_start", "message": map[string]any{"id": "msg_01XFDUDYJgAACzvnptvVoYEL", "type": "message", "role": "assistant", "model": model, "content": []any{}, "usage": map[string]any{"input_tokens": 410, "cache_creation_input_tokens": 1200, "cache_read_input_tokens": cacheRead, "output_tokens": 1}}}}
	i := 0
	if thinking != "" {
		ev = append(ev,
			map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}},
			map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "thinking_delta", "thinking": thinking}},
			map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "signature_delta", "signature": "EqQBCkYIBxgCKkB" + model}},
			map[string]any{"type": "content_block_stop", "index": i})
		i++
	}
	if text != "" {
		half := len(text) / 2
		ev = append(ev,
			map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "text", "text": ""}},
			map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": text[:half]}},
			map[string]any{"type": "ping"},
			map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": text[half:]}},
			map[string]any{"type": "content_block_stop", "index": i})
		i++
	}
	stop := "end_turn"
	for n, c := range calls {
		stop = "tool_use"
		ev = append(ev, map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_01A09q90qw90lq917835lq9%d", n), "name": c[0], "input": map[string]any{}}})
		if c[1] != "" {
			ev = append(ev, map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": c[1]}})
		}
		ev = append(ev, map[string]any{"type": "content_block_stop", "index": i})
		i++
	}
	ev = append(ev,
		map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop, "stop_sequence": nil}, "usage": map[string]any{"output_tokens": 96}},
		map[string]any{"type": "message_stop"})
	sseEvents(w, ev...)
}

func (f *fakeAnthropic) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.seen = append(f.seen, seenRequest{path: r.URL.Path, query: r.URL.RawQuery, header: r.Header.Clone(), body: body, raw: string(raw)})
	f.mu.Unlock()
	if r.Header.Get("x-api-key") != anthropicKey || r.Header.Get("anthropic-version") == "" {
		apiError(w, 401, "authentication_error", "invalid x-api-key")
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"type":"model","id":"claude-opus-5-5","display_name":"Claude Opus 5.5","created_at":"2026-10-01T00:00:00Z"},{"type":"model","id":"claude-haiku-4-5-20251001","display_name":"Claude Haiku 4.5","created_at":"2025-10-01T00:00:00Z"}],"has_more":false,"first_id":"claude-opus-5-5","last_id":"claude-haiku-4-5-20251001"}`)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
		apiError(w, 404, "not_found_error", "Not found")
		return
	}
	model, _ := body["model"].(string)
	if _, has := body["thinking"]; has && model == "claude-haiku-4-5-20251001" {
		apiError(w, 400, "invalid_request_error", "thinking.type.adaptive: Adaptive thinking is not supported on this model.")
		return
	}
	if mt, _ := body["max_tokens"].(float64); model == "claude-3-haiku-20240307" && mt > 4096 {
		apiError(w, 400, "invalid_request_error", fmt.Sprintf("max_tokens: %d > 4096, which is the maximum allowed number of output tokens for claude-3-haiku-20240307", int(mt)))
		return
	}
	if strings.Contains(string(raw), "EqQBCkYIBxgCKkBstale") {
		apiError(w, 400, "invalid_request_error", "messages.1.content.0: Invalid `signature` in `thinking` block. The block is bound to a different conversation. Remove the block, or set `thinking.block_binding.prefix_mismatch_behavior` to \"drop_block\".")
		return
	}
	if strings.Contains(string(raw), `"tool_result"`) {
		streamed(w, model, "The survey PDF answers it.", "The 2019 tide gauge survey recalibrated all four stations in March.", nil, 1610)
		return
	}
	if _, has := body["tools"]; has {
		streamed(w, model, "I should search the knowledge base for the survey.", "Let me search the library.", [][2]string{{"search_kb", `{"query":"tide gauge calibration"}`}}, 0)
		return
	}
	streamed(w, model, "", "pong", nil, 0)
}

func newTestClient() *Client {
	return New(func() string { return "https://gw.test/api/openai/v1" }, func() string { return "" })
}

func TestAnthropicRequestShape(t *testing.T) {
	body := `{"model":"claude-opus-5-5","messages":[` +
		`{"role":"system","content":"You answer from the knowledge base."},` +
		`{"role":"user","content":"When were the tide gauges last calibrated?"},` +
		`{"role":"assistant","content":"Searching.","tool_calls":[` +
		`{"id":"toolu_1","type":"function","function":{"name":"search_kb","arguments":"{\"query\":\"tide gauge calibration\"}"}},` +
		`{"id":"toolu_2","type":"function","function":{"name":"search_kb","arguments":""}}],` +
		`"thinking_blocks":[{"type":"thinking","thinking":"Two searches <first>.","signature":"EqQBsig"}]},` +
		`{"role":"tool","tool_call_id":"toolu_1","content":"tide-gauges/2019-survey.pdf: recalibrated in March"},` +
		`{"role":"tool","tool_call_id":"toolu_2","content":""}],` +
		`"tools":[` + searchTool + `],"tool_choice":"auto","max_tokens":8192,"reasoning_effort":"high","stream":false}`
	call, err := toAnthropic([]byte(body), anthropicQuirks{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := call.body()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"model":"claude-opus-5-5","max_tokens":8192,` +
		`"system":[{"type":"text","text":"You answer from the knowledge base.","cache_control":{"type":"ephemeral"}}],` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"When were the tide gauges last calibrated?"}]},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"Two searches <first>.","signature":"EqQBsig"},` +
		`{"type":"text","text":"Searching."},` +
		`{"type":"tool_use","id":"toolu_1","name":"search_kb","input":{"query":"tide gauge calibration"}},` +
		`{"type":"tool_use","id":"toolu_2","name":"search_kb","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"tide-gauges/2019-survey.pdf: recalibrated in March"},` +
		`{"type":"tool_result","tool_use_id":"toolu_2","cache_control":{"type":"ephemeral"}}]}],` +
		`"tools":[{"name":"search_kb","description":"Search the knowledge base.","input_schema":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}}],` +
		`"tool_choice":{"type":"auto"},"thinking":{"type":"adaptive","display":"summarized"},"output_config":{"effort":"high"},"stream":true}`
	if string(b) != want {
		t.Fatalf("request\n got %s\nwant %s", b, want)
	}
	if !call.req.Stream || call.clientStream {
		t.Fatal("the API is always streamed to; the client asked for one piece")
	}
	again, _ := call.body()
	if string(again) != string(b) {
		t.Fatal("the same request renders the same bytes, so the prefix caches")
	}
}

func TestAnthropicRequestDefaults(t *testing.T) {
	call, err := toAnthropic([]byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"ping"}],"max_tokens":256,"temperature":0.2}`), anthropicQuirks{})
	if err != nil {
		t.Fatal(err)
	}
	if call.req.MaxTokens != anthropicMinTokens {
		t.Fatalf("a cap below the floor is raised: %d", call.req.MaxTokens)
	}
	if call.req.Temperature == nil || *call.req.Temperature != 0.2 {
		t.Fatal("temperature goes through until a model refuses it")
	}
	call, _ = toAnthropic([]byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"ping"}]}`), anthropicQuirks{})
	if call.req.MaxTokens != anthropicMaxTokens || call.req.Tools != nil || call.req.ToolChoice != nil {
		t.Fatalf("no cap asked for is the default, and no tools means no tool choice: %+v", call.req)
	}
	b, _ := call.body()
	if !strings.Contains(string(b), `"messages":[{"role":"user","content":[{"type":"text","text":"ping","cache_control":{"type":"ephemeral"}}]}]`) {
		t.Fatalf("without a system prompt or tools the last message still gets a breakpoint: %s", b)
	}
	// History with calls and no tools offered now declares them, uncallable.
	call, _ = toAnthropic([]byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":null,"tool_calls":[{"id":"toolu_1","type":"function","function":{"name":"search_kb","arguments":"{}"}}]},{"role":"tool","tool_call_id":"toolu_1","content":"none"},{"role":"user","content":"answer now"}],"tool_choice":"required"}`), anthropicQuirks{})
	if len(call.req.Tools) != 1 || call.req.Tools[0].Name != "search_kb" || call.req.ToolChoice.Type != "none" {
		t.Fatalf("tools from history: %+v %+v", call.req.Tools, call.req.ToolChoice)
	}
	if n := len(call.req.Messages); n != 3 || len(call.req.Messages[2].Content) != 2 {
		t.Fatalf("the tool result and the next words are one user turn: %+v", call.req.Messages)
	}
	// A forced tool runs without thinking, which the API refuses beside it.
	call, _ = toAnthropic([]byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],"tools":[`+searchTool+`],"tool_choice":{"type":"function","function":{"name":"search_kb"}},"parallel_tool_calls":false}`), anthropicQuirks{})
	if call.req.Thinking != nil || *call.req.ToolChoice != (aToolChoice{Type: "tool", Name: "search_kb", DisableParallelToolUse: true}) {
		t.Fatalf("forced tool: %+v %+v", call.req.Thinking, call.req.ToolChoice)
	}
}

func TestAnthropicToolLoopThroughStreamTurn(t *testing.T) {
	f := newFakeAnthropic(t)
	c := newTestClient()
	base := f.srv.URL + "/v1"
	msgs := []Message{
		{Role: "system", Content: Str("You answer from the knowledge base.")},
		{Role: "user", Content: Str("When were the tide gauges last calibrated?")},
	}
	body := func() *jsonobj.Object {
		o := jsonobj.New()
		_ = o.SetValue("model", "claude-opus-5-5")
		_ = o.SetValue("messages", msgs)
		o.Set("tools", json.RawMessage("["+searchTool+"]"))
		_ = o.SetValue("tool_choice", "auto")
		_ = o.SetValue("max_tokens", 8192)
		return o
	}
	var reasoning, content strings.Builder
	cb := Callbacks{OnContent: func(s string) { content.WriteString(s) }, OnReasoning: func(s string) { reasoning.WriteString(s) }}
	turn, err := c.StreamTurn(t.Context(), body(), "", cb, anthropicKey, base, anthropicEP)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Content != "Let me search the library." || content.String() != turn.Content {
		t.Fatalf("content %q / %q", turn.Content, content.String())
	}
	if turn.Reasoning != "I should search the knowledge base for the survey." || reasoning.String() != turn.Reasoning {
		t.Fatalf("reasoning %q", turn.Reasoning)
	}
	if len(turn.ToolCalls) != 1 || turn.ToolCalls[0].Function.Name != "search_kb" || turn.ToolCalls[0].Function.Arguments != `{"query":"tide gauge calibration"}` || turn.ToolCalls[0].ID != "toolu_01A09q90qw90lq917835lq90" {
		t.Fatalf("tool calls %+v", turn.ToolCalls)
	}
	if turn.FinishReason == nil || *turn.FinishReason != "tool_calls" {
		t.Fatalf("finish %v", turn.FinishReason)
	}
	wantThinking := `[{"type":"thinking","thinking":"I should search the knowledge base for the survey.","signature":"EqQBCkYIBxgCKkBclaude-opus-5-5"}]`
	if string(turn.Thinking) != wantThinking {
		t.Fatalf("thinking blocks %s", turn.Thinking)
	}
	first := f.requests()[0]
	if first.path != "/v1/messages" || first.header.Get("anthropic-version") != AnthropicVersion || first.header.Get("Authorization") != "" {
		t.Fatalf("request %s %v", first.path, first.header)
	}

	msgs = append(msgs, Message{Role: "assistant", Content: Str(turn.Content), ToolCalls: turn.ToolCalls, Thinking: turn.Thinking},
		Message{Role: "tool", ToolCallID: turn.ToolCalls[0].ID, Content: Str("tide-gauges/2019-survey.pdf: all four stations recalibrated in March 2019")})
	final, err := c.StreamTurn(t.Context(), body(), "", Callbacks{}, anthropicKey, base, anthropicEP)
	if err != nil {
		t.Fatal(err)
	}
	if final.Content != "The 2019 tide gauge survey recalibrated all four stations in March." || *final.FinishReason != "stop" {
		t.Fatalf("final %q %v", final.Content, final.FinishReason)
	}
	if final.Usage == nil || *final.Usage.PromptTokens != 410+1200+1610 || *final.Usage.CompletionTokens != 96 {
		t.Fatalf("usage counts cached input: %+v", final.Usage)
	}
	second := f.requests()[1]
	if !strings.Contains(second.raw, `{"role":"assistant","content":[`+wantThinking[1:len(wantThinking)-1]+`,{"type":"text","text":"Let me search the library."}`) {
		t.Fatalf("the thinking block goes back unchanged ahead of the turn: %s", second.raw)
	}
	// The prefix the first request cached is the second's prefix.
	if !strings.HasPrefix(second.raw, strings.SplitN(first.raw, `"messages"`, 2)[0]) {
		t.Fatal("the system prompt and tools render the same each turn")
	}
}

func TestAnthropicRetriesWhatTheModelRefuses(t *testing.T) {
	f := newFakeAnthropic(t)
	c := newTestClient()
	base := f.srv.URL + "/v1"
	send := func(model string, stream bool) *http.Response {
		b := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}],"stream":%v}`, model, stream)
		req, _ := http.NewRequestWithContext(t.Context(), "POST", base+"/chat/completions", strings.NewReader(b))
		req.Header = Headers(anthropicKey, anthropicEP)
		res, err := c.Do(req, anthropicEP)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	res := send("claude-haiku-4-5-20251001", false)
	var full struct {
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(res.Body).Decode(&full); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || full.Object != "chat.completion" || full.Choices[0].Message.Content != "pong" || full.Choices[0].FinishReason != "stop" {
		t.Fatalf("%d %+v", res.StatusCode, full)
	}
	seen := f.requests()
	if len(seen) != 2 || seen[0].body["thinking"] == nil || seen[1].body["thinking"] != nil {
		t.Fatalf("a model without adaptive thinking gets the request again without it: %d requests", len(seen))
	}
	send("claude-haiku-4-5-20251001", true)
	if seen = f.requests(); len(seen) != 3 || seen[2].body["thinking"] != nil {
		t.Fatal("and the model keeps going without it")
	}

	res = send("claude-3-haiku-20240307", true)
	b, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(b), `"delta":{"content":"po"}`) || !strings.Contains(string(b), `"delta":{"content":"ng"}`) || !strings.HasSuffix(string(b), "data: [DONE]\n\n") {
		t.Fatalf("stream %s", b)
	}
	seen = f.requests()
	if got := seen[len(seen)-1].body["max_tokens"]; got != float64(4096) {
		t.Fatalf("a cap above the model's is sent again at its cap: %v", got)
	}
}

func TestAnthropicDropsThinkingBlocksTheAPINoLongerAccepts(t *testing.T) {
	f := newFakeAnthropic(t)
	c := newTestClient()
	o := jsonobj.New()
	_ = o.SetValue("model", "claude-opus-5-5")
	_ = o.SetValue("messages", []Message{
		{Role: "user", Content: Str("Find the 2019 survey.")},
		{Role: "assistant", Content: Str("Searching."), ToolCalls: []ToolCall{{ID: "toolu_1", Type: "function", Function: Function{Name: "search_kb", Arguments: `{"query":"2019 survey"}`}}}, Thinking: json.RawMessage("[" + staleThinking + "]")},
		{Role: "tool", ToolCallID: "toolu_1", Content: Str("[trimmed]")},
	})
	o.Set("tools", json.RawMessage("["+searchTool+"]"))
	turn, err := c.StreamTurn(t.Context(), o, "", Callbacks{}, anthropicKey, f.srv.URL+"/v1", anthropicEP)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(turn.Content, "The 2019 tide gauge survey") {
		t.Fatalf("content %q", turn.Content)
	}
	seen := f.requests()
	if len(seen) != 2 || strings.Contains(seen[1].raw, `"thinking","thinking"`) {
		t.Fatalf("the retry has no thinking blocks: %d requests", len(seen))
	}
}

func TestAnthropicListingAndHealth(t *testing.T) {
	f := newFakeAnthropic(t)
	c := newTestClient()
	base := f.srv.URL + "/v1"
	l, err := c.ListModels(t.Context(), anthropicKey, base, anthropicEP)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Items) != 2 || ObjString(l.Items[0], "id") != "claude-opus-5-5" {
		t.Fatalf("listing %v", l.Items)
	}
	if q := f.requests()[0].query; q != "limit=1000" {
		t.Fatalf("the whole listing is asked for: %q", q)
	}
	h := c.Health(t.Context(), anthropicKey, base, false, anthropicEP)
	if h.Status != "ok" {
		t.Fatalf("health %+v", h)
	}
	typed := &modelkeys.Endpoint{Auth: "x-api-key", Protocol: "anthropic", Models: []string{"claude-opus-5-5"}}
	if h := c.Health(t.Context(), anthropicKey, base, false, typed); h.Status != "ok" || h.Checked != "completion" {
		t.Fatalf("health by completion %+v", h)
	}
	seen := f.requests()
	if last := seen[len(seen)-1]; last.path != "/v1/messages" {
		t.Fatalf("the completion check goes to /messages: %s", last.path)
	}
	bad := c.Health(t.Context(), "sk-ant-wrong", base, false, anthropicEP)
	if bad.Status != "auth" {
		t.Fatalf("a refused key reads as auth: %+v", bad)
	}
}

func TestAnthropicToolProbe(t *testing.T) {
	f := newFakeAnthropic(t)
	c := newTestClient()
	p := c.ProbeToolCalling(t.Context(), "claude-opus-5-5", anthropicKey, f.srv.URL+"/v1", anthropicEP, true, nil)
	if p.Kind != "calls" {
		t.Fatalf("probe %+v", p)
	}
}
