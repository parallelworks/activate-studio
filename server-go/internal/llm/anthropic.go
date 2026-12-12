package llm

// An endpoint whose protocol is "anthropic" speaks Anthropic's Messages API.
// The Studio still builds every request as a chat completion and reads every
// answer as one: Do turns a POST to .../chat/completions into a POST to
// .../messages and the answer back into a chat completion (streamed or not,
// as asked), so the turn parser, the tool loop and the /v1 proxy stay as
// they are. Anthropic's own OpenAI-compatible endpoint would do without any
// of this, but it has no prompt caching and returns no thinking.
//
// What the conversion adds over a plain mapping:
//   - cache breakpoints on the system prompt (or the tools) and on the last
//     message, so each turn of a chat reads the turns before it from cache;
//   - thinking blocks, returned in a thinking_blocks field beside the
//     message and sent back unchanged with the assistant turn that made
//     them, as Claude requires within a tool loop;
//   - retries for what one model takes and another refuses (thinking,
//     effort, sampling, a forced tool, an output cap above the model's), and
//     for thinking blocks the API no longer accepts. What a model refused is
//     remembered for it until the Studio restarts.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
)

// AnthropicVersion is the anthropic-version header sent when the endpoint's
// own headers name none.
const AnthropicVersion = "2023-06-01"

// anthropicMaxTokens is the output cap when the request names none: the
// Messages API requires one. A model with a lower ceiling says so, and the
// request is sent again at its ceiling.
const anthropicMaxTokens = 32000

// anthropicMinTokens is the least output cap sent with thinking: thinking
// counts against it, and a smaller cap can end a turn before its first word.
const anthropicMinTokens = 1024

// IsAnthropic is whether requests to the endpoint go out in Anthropic's
// format.
func IsAnthropic(ep *modelkeys.Endpoint) bool { return ep != nil && ep.Protocol == "anthropic" }

// Do sends a request to a model endpoint, converting it for an endpoint
// that speaks Anthropic's format. ep is nil for the platform gateway.
func (c *Client) Do(req *http.Request, ep *modelkeys.Endpoint) (*http.Response, error) {
	if ep != nil && len(ep.Headers) > 0 {
		req = req.WithContext(context.WithValue(req.Context(), endpointKey{}, ep))
	}
	if !IsAnthropic(ep) {
		return c.HTTP.Do(req)
	}
	p := req.URL.Path
	switch {
	case req.Method == http.MethodGet && strings.HasSuffix(p, "/models"):
		r := req.Clone(req.Context())
		u := *req.URL
		if !hasQueryKey(u.RawQuery, "limit") {
			// The listing pages at 20 by default.
			u.RawQuery = joinQuery(u.RawQuery, "limit=1000")
		}
		r.URL = &u
		return c.HTTP.Do(r)
	case req.Method == http.MethodPost && strings.HasSuffix(p, "/chat/completions"):
		return c.anthropicChat(req)
	}
	return c.HTTP.Do(req)
}

func hasQueryKey(raw, key string) bool {
	for _, kv := range strings.Split(raw, "&") {
		if kv == key || strings.HasPrefix(kv, key+"=") {
			return true
		}
	}
	return false
}

func joinQuery(raw, kv string) string {
	if raw == "" {
		return kv
	}
	return raw + "&" + kv
}

/* ---- the request ---- */

type oaiRequest struct {
	Model               string          `json:"model"`
	Messages            []oaiMessage    `json:"messages"`
	Tools               []oaiTool       `json:"tools"`
	ToolChoice          json.RawMessage `json:"tool_choice"`
	MaxTokens           *float64        `json:"max_tokens"`
	MaxCompletionTokens *float64        `json:"max_completion_tokens"`
	Stream              bool            `json:"stream"`
	Temperature         *float64        `json:"temperature"`
	TopP                *float64        `json:"top_p"`
	Stop                json.RawMessage `json:"stop"`
	ReasoningEffort     string          `json:"reasoning_effort"`
	ParallelToolCalls   *bool           `json:"parallel_tool_calls"`
}

type oaiMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCallID string          `json:"tool_call_id"`
	ToolCalls  []struct {
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
	ThinkingBlocks []json.RawMessage `json:"thinking_blocks"`
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type aCache struct {
	Type string `json:"type"`
}

var ephemeral = &aCache{Type: "ephemeral"}

type aSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

// aBlock is one content block. raw is a thinking block as the API sent it,
// which goes back byte for byte.
type aBlock struct {
	raw          json.RawMessage
	Type         string          `json:"type"`
	Text         *string         `json:"text,omitempty"`
	ID           string          `json:"id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Input        json.RawMessage `json:"input,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	Content      *string         `json:"content,omitempty"`
	Source       *aSource        `json:"source,omitempty"`
	CacheControl *aCache         `json:"cache_control,omitempty"`
}

func (b aBlock) MarshalJSON() ([]byte, error) {
	if b.raw != nil {
		return b.raw, nil
	}
	type plain aBlock
	return marshalPlain(plain(b))
}

type aMessage struct {
	Role    string   `json:"role"`
	Content []aBlock `json:"content"`
}

type aTool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"input_schema"`
	CacheControl *aCache         `json:"cache_control,omitempty"`
}

type aToolChoice struct {
	Type                   string `json:"type"`
	Name                   string `json:"name,omitempty"`
	DisableParallelToolUse bool   `json:"disable_parallel_tool_use,omitempty"`
}

type aThinking struct {
	Type    string `json:"type"`
	Display string `json:"display,omitempty"`
}

type aOutputConfig struct {
	Effort string `json:"effort"`
}

type aRequest struct {
	Model         string         `json:"model"`
	MaxTokens     int            `json:"max_tokens"`
	System        []aBlock       `json:"system,omitempty"`
	Messages      []aMessage     `json:"messages"`
	Tools         []aTool        `json:"tools,omitempty"`
	ToolChoice    *aToolChoice   `json:"tool_choice,omitempty"`
	Thinking      *aThinking     `json:"thinking,omitempty"`
	OutputConfig  *aOutputConfig `json:"output_config,omitempty"`
	StopSequences []string       `json:"stop_sequences,omitempty"`
	Temperature   *float64       `json:"temperature,omitempty"`
	TopP          *float64       `json:"top_p,omitempty"`
	Stream        bool           `json:"stream"`
}

// marshalPlain is json.Marshal without HTML escaping, so text goes as typed.
func marshalPlain(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

func strPtr(s string) *string { return &s }

func textBlock(s string) aBlock { return aBlock{Type: "text", Text: strPtr(s)} }

// contentParts is a chat message's content as text and image blocks. Blank
// text is left out: the API refuses it.
func contentParts(raw json.RawMessage) []aBlock {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(t, &s) == nil {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return []aBlock{textBlock(s)}
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL *struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if json.Unmarshal(t, &parts) != nil {
		return []aBlock{textBlock(string(t))}
	}
	var out []aBlock
	for _, p := range parts {
		switch {
		case p.ImageURL != nil && p.ImageURL.URL != "":
			if src := imageSource(p.ImageURL.URL); src != nil {
				out = append(out, aBlock{Type: "image", Source: src})
			}
		case strings.TrimSpace(p.Text) != "":
			out = append(out, textBlock(p.Text))
		}
	}
	return out
}

func imageSource(u string) *aSource {
	if strings.HasPrefix(u, "data:") {
		head, data, ok := strings.Cut(strings.TrimPrefix(u, "data:"), ",")
		media, enc, _ := strings.Cut(head, ";")
		if !ok || enc != "base64" || media == "" {
			return nil
		}
		return &aSource{Type: "base64", MediaType: media, Data: data}
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return &aSource{Type: "url", URL: u}
	}
	return nil
}

func joinedText(blocks []aBlock) string {
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != nil {
			parts = append(parts, *b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// toolInput is a call's arguments as the tool_use input: an object, else {}.
func toolInput(args string) json.RawMessage {
	t := bytes.TrimSpace([]byte(args))
	if len(t) > 0 && t[0] == '{' && json.Valid(t) {
		return json.RawMessage(t)
	}
	return json.RawMessage(`{}`)
}

func mapEffort(e string) string {
	switch e {
	case "none", "minimal":
		return "low"
	case "low", "medium", "high", "xhigh", "max":
		return e
	}
	return ""
}

// effortLevels are output_config.effort's values, lowest first. Models
// differ in the ones above high they take.
var effortLevels = []string{"low", "medium", "high", "xhigh", "max"}

// anthropicRetries is one retry for each thing relax can take out of a
// request (thinking and a forced tool choice never go together), and two
// more for max stepping down to xhigh and high before effort goes.
const anthropicRetries = 8

// effortFor is e, or below xhigh or max the highest level the model has
// not refused.
func (q anthropicQuirks) effortFor(e string) string {
	i := slices.Index(effortLevels, e)
	if i < 0 {
		return e
	}
	for i > 2 && q.refusedEffort&(1<<i) != 0 {
		i--
	}
	return effortLevels[i]
}

func toolChoiceOf(raw json.RawMessage) *aToolChoice {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(t, &s) == nil {
		switch s {
		case "none":
			return &aToolChoice{Type: "none"}
		case "required":
			return &aToolChoice{Type: "any"}
		}
		return &aToolChoice{Type: "auto"}
	}
	var o struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(t, &o) == nil && o.Function.Name != "" {
		return &aToolChoice{Type: "tool", Name: o.Function.Name}
	}
	return &aToolChoice{Type: "auto"}
}

// anthropicCall is one chat completion as a Messages request, with what can
// be taken out of it when the API refuses it.
type anthropicCall struct {
	req          aRequest
	clientStream bool
	cached       bool
	// asked is the caller's output cap, or anthropicMaxTokens.
	asked int
}

// toAnthropic converts a chat completion request. quirks is what the model
// is known to refuse.
func toAnthropic(body []byte, q anthropicQuirks) (*anthropicCall, error) {
	var in oaiRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("the request is not JSON: %v", err)
	}
	out := aRequest{Model: in.Model, Stream: true}
	var msgs []aMessage
	add := func(role string, blocks ...aBlock) {
		if len(blocks) == 0 {
			return
		}
		// The API takes turns in alternation: tool results and the user's
		// next words are one user turn.
		if n := len(msgs); n > 0 && msgs[n-1].Role == role {
			msgs[n-1].Content = append(msgs[n-1].Content, blocks...)
			return
		}
		msgs = append(msgs, aMessage{Role: role, Content: blocks})
	}
	usedTools := map[string]bool{}
	var usedOrder []string
	for _, m := range in.Messages {
		switch m.Role {
		case "system", "developer":
			for _, b := range contentParts(m.Content) {
				if b.Type == "text" {
					out.System = append(out.System, b)
				}
			}
		case "user":
			blocks := contentParts(m.Content)
			if len(blocks) == 0 {
				blocks = []aBlock{textBlock("(no content)")}
			}
			add("user", blocks...)
		case "assistant":
			var said []aBlock
			for _, b := range contentParts(m.Content) {
				if b.Type == "text" {
					said = append(said, b)
				}
			}
			for _, tc := range m.ToolCalls {
				said = append(said, aBlock{Type: "tool_use", ID: tc.ID, Name: tc.Function.Name, Input: toolInput(tc.Function.Arguments)})
				if !usedTools[tc.Function.Name] {
					usedTools[tc.Function.Name] = true
					usedOrder = append(usedOrder, tc.Function.Name)
				}
			}
			if len(said) == 0 {
				continue
			}
			var blocks []aBlock
			for _, tb := range m.ThinkingBlocks {
				if len(bytes.TrimSpace(tb)) > 0 {
					blocks = append(blocks, aBlock{raw: tb})
				}
			}
			add("assistant", append(blocks, said...)...)
		case "tool":
			b := aBlock{Type: "tool_result", ToolUseID: m.ToolCallID}
			if s := joinedText(contentParts(m.Content)); s != "" {
				b.Content = strPtr(s)
			}
			add("user", b)
		}
	}
	out.Messages = msgs

	for _, t := range in.Tools {
		if t.Function.Name == "" {
			continue
		}
		schema := bytes.TrimSpace(t.Function.Parameters)
		if len(schema) == 0 || string(schema) == "null" {
			schema = []byte(`{"type":"object","properties":{}}`)
		}
		out.Tools = append(out.Tools, aTool{Name: t.Function.Name, Description: t.Function.Description, InputSchema: json.RawMessage(schema)})
	}
	if len(out.Tools) > 0 {
		out.ToolChoice = toolChoiceOf(in.ToolChoice)
		if out.ToolChoice != nil && in.ParallelToolCalls != nil && !*in.ParallelToolCalls && out.ToolChoice.Type != "none" {
			out.ToolChoice.DisableParallelToolUse = true
		}
	} else if len(usedOrder) > 0 {
		// Earlier calls with no tools offered now: the API wants every tool
		// in the history declared, so they are, and none may be called.
		for _, name := range usedOrder {
			out.Tools = append(out.Tools, aTool{Name: name, InputSchema: json.RawMessage(`{"type":"object"}`)})
		}
		out.ToolChoice = &aToolChoice{Type: "none"}
	}

	asked := anthropicMaxTokens
	if in.MaxTokens != nil && *in.MaxTokens > 0 {
		asked = int(*in.MaxTokens)
	} else if in.MaxCompletionTokens != nil && *in.MaxCompletionTokens > 0 {
		asked = int(*in.MaxCompletionTokens)
	}

	forced := out.ToolChoice != nil && (out.ToolChoice.Type == "any" || out.ToolChoice.Type == "tool")
	if !q.noThinking && !forced {
		out.Thinking = &aThinking{Type: "adaptive", Display: "summarized"}
	}
	out.MaxTokens = q.tokenCap(asked, out.Thinking != nil)
	if e := q.effortFor(mapEffort(in.ReasoningEffort)); e != "" && !q.noEffort {
		out.OutputConfig = &aOutputConfig{Effort: e}
	}
	if !q.noSampling {
		out.Temperature, out.TopP = in.Temperature, in.TopP
	}
	if t := bytes.TrimSpace(in.Stop); len(t) > 0 {
		var one string
		var many []string
		if json.Unmarshal(t, &one) == nil && one != "" {
			out.StopSequences = []string{one}
		} else if json.Unmarshal(t, &many) == nil {
			for _, s := range many {
				if s != "" {
					out.StopSequences = append(out.StopSequences, s)
				}
			}
		}
	}
	call := &anthropicCall{req: out, clientStream: in.Stream, cached: !q.noCache, asked: asked}
	return call, nil
}

// tokenCap is the output cap sent for asked: at least anthropicMinTokens
// with thinking, which counts against it, and at most the model's own.
func (q anthropicQuirks) tokenCap(asked int, thinking bool) int {
	n := asked
	if thinking {
		n = max(n, anthropicMinTokens)
	}
	if q.maxTokens > 0 && n > q.maxTokens {
		n = q.maxTokens
	}
	return n
}

// body is the request as sent, with its cache breakpoints.
func (a *anthropicCall) body() ([]byte, error) {
	r := a.req
	if a.cached {
		// Copies, so a retry starts from the unmarked request.
		r.System = append([]aBlock(nil), r.System...)
		r.Tools = append([]aTool(nil), r.Tools...)
		r.Messages = append([]aMessage(nil), r.Messages...)
		// Tools render before the system prompt, so a breakpoint on the
		// system prompt caches both; without one, the tools get it.
		if n := len(r.System); n > 0 {
			r.System[n-1].CacheControl = ephemeral
		} else if n := len(r.Tools); n > 0 {
			r.Tools[n-1].CacheControl = ephemeral
		}
		if n := len(r.Messages); n > 0 {
			last := r.Messages[n-1]
			blocks := append([]aBlock(nil), last.Content...)
			for i := len(blocks) - 1; i >= 0; i-- {
				if blocks[i].raw == nil {
					blocks[i].CacheControl = ephemeral
					break
				}
			}
			r.Messages[n-1] = aMessage{Role: last.Role, Content: blocks}
		}
	}
	return marshalPlain(r)
}

func (a *anthropicCall) hasThinkingBlocks() bool {
	for _, m := range a.req.Messages {
		for _, b := range m.Content {
			if b.raw != nil {
				return true
			}
		}
	}
	return false
}

func (a *anthropicCall) stripThinkingBlocks() {
	for i, m := range a.req.Messages {
		var kept []aBlock
		for _, b := range m.Content {
			if b.raw == nil {
				kept = append(kept, b)
			}
		}
		a.req.Messages[i].Content = kept
	}
}

var (
	signatureRe = regexp.MustCompile("(?i)signature")
	capRe       = regexp.MustCompile(`max_tokens:\s*\d+\s*>\s*(\d+)`)
	thinkingRe  = regexp.MustCompile(`(?i)thinking|adaptive|display`)
	effortRe    = regexp.MustCompile(`(?i)effort|output_config`)
	samplingRe  = regexp.MustCompile(`(?i)temperature|top_p|top_k`)
	choiceRe    = regexp.MustCompile(`(?i)tool_choice`)
	cacheRe     = regexp.MustCompile(`(?i)cache_control`)
)

// relax takes out of the request what a 400 says the model refuses, and is
// whether anything was. Each thing is taken out once; what belongs to the
// model rather than to this request is remembered in q.
func (a *anthropicCall) relax(errText string, q *anthropicQuirks) bool {
	r := &a.req
	switch {
	case signatureRe.MatchString(errText) && a.hasThinkingBlocks():
		// The history changed under a thinking block (a trimmed tool
		// result, a different system prompt or tool list): the blocks no
		// longer verify, and a turn without them does.
		a.stripThinkingBlocks()
	case capRe.MatchString(errText):
		n, _ := strconv.Atoi(capRe.FindStringSubmatch(errText)[1])
		if n <= 0 || n >= r.MaxTokens {
			return false
		}
		r.MaxTokens, q.maxTokens = n, n
	case (r.Temperature != nil || r.TopP != nil) && samplingRe.MatchString(errText):
		// Before thinking: "temperature may only be set to 1 when thinking
		// is enabled" is about the caller's sampling, not the model.
		r.Temperature, r.TopP, q.noSampling = nil, nil, true
	case r.Thinking != nil && thinkingRe.MatchString(errText):
		r.Thinking, q.noThinking = nil, true
		r.MaxTokens = q.tokenCap(a.asked, false)
	case r.OutputConfig != nil && effortRe.MatchString(errText):
		// A level above high steps down; a model that refuses high or
		// below takes no effort at all.
		if i := slices.Index(effortLevels, r.OutputConfig.Effort); i > 2 {
			q.refusedEffort |= 1 << i
			r.OutputConfig = &aOutputConfig{Effort: q.effortFor(r.OutputConfig.Effort)}
		} else {
			r.OutputConfig, q.noEffort = nil, true
		}
	case r.ToolChoice != nil && (r.ToolChoice.Type == "any" || r.ToolChoice.Type == "tool") && choiceRe.MatchString(errText):
		r.ToolChoice = &aToolChoice{Type: "auto"}
	case a.cached && cacheRe.MatchString(errText):
		a.cached, q.noCache = false, true
	default:
		return false
	}
	return true
}

// anthropicQuirks is what a model at an endpoint refused before.
type anthropicQuirks struct {
	noThinking, noEffort, noSampling, noCache bool
	maxTokens                                 int
	// refusedEffort has bit i set for effortLevels[i] refused (xhigh, max).
	refusedEffort uint8
}

// quirksKey is the endpoint (host and path) and the credential it was
// called with, by digest, and the model: one caller's refusals are not
// another's.
func quirksKey(req *http.Request, model string) string {
	cred := sha256.Sum256([]byte(req.Header.Get("x-api-key") + "\x00" + req.Header.Get("Authorization") + "\x00" + req.Header.Get("api-key")))
	return req.URL.Host + strings.TrimSuffix(req.URL.Path, "/chat/completions") + " " + hex.EncodeToString(cred[:8]) + " " + model
}

// maxQuirks bounds what is remembered; past it the memory starts again.
const maxQuirks = 512

func (c *Client) quirks(key string) anthropicQuirks {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.anthropicQuirks[key]
}

func (c *Client) setQuirks(key string, q anthropicQuirks) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.anthropicQuirks == nil {
		c.anthropicQuirks = map[string]anthropicQuirks{}
	}
	if _, has := c.anthropicQuirks[key]; !has && len(c.anthropicQuirks) >= maxQuirks {
		clear(c.anthropicQuirks)
	}
	c.anthropicQuirks[key] = q
}

// apiErrorText is an error answer's message, decoded, else the body.
func apiErrorText(b []byte) string {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && len(e.Error) > 0 {
		return errorMessage(e.Error)
	}
	return string(b)
}

// openAIError is an answer in the error shape the Studio reads.
func openAIError(status int, msg string) *http.Response {
	b, _ := marshalPlain(map[string]any{"error": map[string]any{"message": msg, "type": "invalid_request_error"}})
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b))}
}

func (c *Client) anthropicChat(req *http.Request) (*http.Response, error) {
	in, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	var head struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(in, &head)
	key := quirksKey(req, head.Model)
	q := c.quirks(key)
	call, err := toAnthropic(in, q)
	if err != nil {
		return openAIError(400, err.Error()), nil
	}
	u := *req.URL
	u.Path = strings.TrimSuffix(u.Path, "/chat/completions") + "/messages"
	u.RawPath = ""
	for attempt := 0; ; attempt++ {
		b, err := call.body()
		if err != nil {
			return nil, err
		}
		r := req.Clone(req.Context())
		r.URL = &u
		r.Body = io.NopCloser(bytes.NewReader(b))
		// A 307/308 resends this body, not the chat completion's.
		r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
		r.ContentLength = int64(len(b))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "text/event-stream")
		res, err := c.HTTP.Do(r)
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusBadRequest && attempt < anthropicRetries {
			eb, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if call.relax(apiErrorText(eb), &q) {
				c.setQuirks(key, q)
				continue
			}
			res.Body = io.NopCloser(bytes.NewReader(eb))
			return res, nil
		}
		// An error's body is Anthropic's {type, error: {type, message}},
		// whose error.message is where the Studio reads an OpenAI error's.
		if res.StatusCode < 200 || res.StatusCode > 299 {
			return res, nil
		}
		return c.translate(res, call.clientStream, head.Model), nil
	}
}

/* ---- the answer ---- */

type oaiToolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaiDelta struct {
	Role             string             `json:"role,omitempty"`
	Content          *string            `json:"content,omitempty"`
	ReasoningContent string             `json:"reasoning_content,omitempty"`
	ToolCalls        []oaiToolCallDelta `json:"tool_calls,omitempty"`
	ThinkingBlocks   []json.RawMessage  `json:"thinking_blocks,omitempty"`
}

type oaiFullMessage struct {
	Role             string            `json:"role"`
	Content          *string           `json:"content"`
	ReasoningContent string            `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall        `json:"tool_calls,omitempty"`
	ThinkingBlocks   []json.RawMessage `json:"thinking_blocks,omitempty"`
}

type oaiChoice struct {
	Index        int             `json:"index"`
	Delta        *oaiDelta       `json:"delta,omitempty"`
	Message      *oaiFullMessage `json:"message,omitempty"`
	FinishReason *string         `json:"finish_reason"`
}

type oaiUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

type oaiCompletion struct {
	ID      string      `json:"id"`
	Object  string      `json:"object"`
	Created int64       `json:"created"`
	Model   string      `json:"model"`
	Choices []oaiChoice `json:"choices"`
	Usage   *oaiUsage   `json:"usage,omitempty"`
}

type aMessageStart struct {
	ID    string          `json:"id"`
	Model string          `json:"model"`
	Usage json.RawMessage `json:"usage"`
}

type aContentBlock struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name"`
	Text string `json:"text"`
	Data string `json:"data"`
}

type aDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	PartialJSON string `json:"partial_json"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	StopReason  string `json:"stop_reason"`
}

type aEvent struct {
	Type         string          `json:"type"`
	Index        int             `json:"index"`
	Message      *aMessageStart  `json:"message"`
	ContentBlock *aContentBlock  `json:"content_block"`
	Delta        *aDelta         `json:"delta"`
	Usage        json.RawMessage `json:"usage"`
	Error        json.RawMessage `json:"error"`
}

type aUsage struct {
	InputTokens              *int `json:"input_tokens"`
	OutputTokens             *int `json:"output_tokens"`
	CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
}

type aBlockState struct {
	kind      string
	toolIndex int
	args      bool
	thinking  strings.Builder
	signature string
}

// anthropicAnswer turns Anthropic's events into chat completion chunks, and
// keeps the whole answer for a request that was not streamed.
type anthropicAnswer struct {
	id, model string
	created   int64
	emit      func(oaiCompletion) error

	blocks    map[int]*aBlockState
	nextTool  int
	thinking  []json.RawMessage
	in, out   int
	cacheW    int
	cacheR    int
	stop      string
	content   strings.Builder
	reasoning strings.Builder
	calls     []ToolCall
	started   bool
}

func (s *anthropicAnswer) chunk(d oaiDelta, finish *string) error {
	if s.emit == nil {
		return nil
	}
	return s.emit(oaiCompletion{ID: s.id, Object: "chat.completion.chunk", Created: s.created, Model: s.model, Choices: []oaiChoice{{Delta: &d, FinishReason: finish}}})
}

func (s *anthropicAnswer) usage(raw json.RawMessage) {
	var u aUsage
	if json.Unmarshal(raw, &u) != nil {
		return
	}
	if u.InputTokens != nil {
		s.in = *u.InputTokens
	}
	if u.OutputTokens != nil {
		s.out = *u.OutputTokens
	}
	if u.CacheCreationInputTokens != nil {
		s.cacheW = *u.CacheCreationInputTokens
	}
	if u.CacheReadInputTokens != nil {
		s.cacheR = *u.CacheReadInputTokens
	}
}

func (s *anthropicAnswer) usageOut() *oaiUsage {
	u := &oaiUsage{PromptTokens: s.in + s.cacheW + s.cacheR, CompletionTokens: s.out, CacheCreationInputTokens: s.cacheW, CacheReadInputTokens: s.cacheR}
	u.TotalTokens = u.PromptTokens + u.CompletionTokens
	u.PromptTokensDetails.CachedTokens = s.cacheR
	return u
}

func finishReason(stop string) string {
	switch stop {
	case "end_turn", "stop_sequence", "":
		return "stop"
	case "tool_use":
		return "tool_calls"
	// pause_turn: the API stopped mid-turn, to be sent back and continued,
	// so the answer so far is not all of it.
	case "max_tokens", "model_context_window_exceeded", "pause_turn":
		return "length"
	case "refusal":
		return "content_filter"
	}
	return stop
}

// errEvent is an error the API sent inside the stream.
type errEvent struct{ raw json.RawMessage }

func (e *errEvent) Error() string { return errorMessage(e.raw) }

// event handles one event. It returns done at message_stop.
func (s *anthropicAnswer) event(e aEvent) (done bool, err error) {
	switch e.Type {
	case "message_start":
		if e.Message != nil {
			if e.Message.ID != "" {
				s.id = e.Message.ID
			}
			if e.Message.Model != "" {
				s.model = e.Message.Model
			}
			s.usage(e.Message.Usage)
		}
		s.started = true
		return false, s.chunk(oaiDelta{Role: "assistant", Content: strPtr("")}, nil)
	case "content_block_start":
		if e.ContentBlock == nil {
			return false, nil
		}
		st := &aBlockState{kind: e.ContentBlock.Type}
		s.blocks[e.Index] = st
		switch st.kind {
		case "text":
			if e.ContentBlock.Text != "" {
				s.content.WriteString(e.ContentBlock.Text)
				return false, s.chunk(oaiDelta{Content: strPtr(e.ContentBlock.Text)}, nil)
			}
		case "tool_use":
			st.toolIndex = s.nextTool
			s.nextTool++
			s.calls = append(s.calls, ToolCall{ID: e.ContentBlock.ID, Type: "function", Function: Function{Name: e.ContentBlock.Name}})
			d := oaiToolCallDelta{Index: st.toolIndex, ID: e.ContentBlock.ID, Type: "function"}
			d.Function.Name = e.ContentBlock.Name
			return false, s.chunk(oaiDelta{ToolCalls: []oaiToolCallDelta{d}}, nil)
		case "redacted_thinking":
			b, _ := marshalPlain(struct {
				Type string `json:"type"`
				Data string `json:"data"`
			}{"redacted_thinking", e.ContentBlock.Data})
			s.thinking = append(s.thinking, b)
		}
	case "content_block_delta":
		st := s.blocks[e.Index]
		if st == nil || e.Delta == nil {
			return false, nil
		}
		switch e.Delta.Type {
		case "text_delta":
			if e.Delta.Text == "" {
				return false, nil
			}
			s.content.WriteString(e.Delta.Text)
			return false, s.chunk(oaiDelta{Content: strPtr(e.Delta.Text)}, nil)
		case "input_json_delta":
			if e.Delta.PartialJSON == "" || st.kind != "tool_use" {
				return false, nil
			}
			st.args = true
			s.calls[st.toolIndex].Function.Arguments += e.Delta.PartialJSON
			d := oaiToolCallDelta{Index: st.toolIndex}
			d.Function.Arguments = e.Delta.PartialJSON
			return false, s.chunk(oaiDelta{ToolCalls: []oaiToolCallDelta{d}}, nil)
		case "thinking_delta":
			st.thinking.WriteString(e.Delta.Thinking)
			if e.Delta.Thinking == "" {
				return false, nil
			}
			s.reasoning.WriteString(e.Delta.Thinking)
			return false, s.chunk(oaiDelta{ReasoningContent: e.Delta.Thinking}, nil)
		case "signature_delta":
			st.signature += e.Delta.Signature
		}
	case "content_block_stop":
		st := s.blocks[e.Index]
		if st == nil {
			return false, nil
		}
		switch st.kind {
		case "thinking":
			b, _ := marshalPlain(struct {
				Type      string `json:"type"`
				Thinking  string `json:"thinking"`
				Signature string `json:"signature"`
			}{"thinking", st.thinking.String(), st.signature})
			s.thinking = append(s.thinking, b)
		case "tool_use":
			if !st.args {
				// A call with no arguments streams none.
				s.calls[st.toolIndex].Function.Arguments = "{}"
				d := oaiToolCallDelta{Index: st.toolIndex}
				d.Function.Arguments = "{}"
				return false, s.chunk(oaiDelta{ToolCalls: []oaiToolCallDelta{d}}, nil)
			}
		}
	case "message_delta":
		if e.Delta != nil && e.Delta.StopReason != "" {
			s.stop = e.Delta.StopReason
		}
		if len(e.Usage) > 0 {
			s.usage(e.Usage)
		}
	case "message_stop":
		fr := finishReason(s.stop)
		d := oaiDelta{}
		if s.replayable() {
			d.ThinkingBlocks = s.thinking
		}
		if s.emit != nil {
			if err := s.emit(oaiCompletion{ID: s.id, Object: "chat.completion.chunk", Created: s.created, Model: s.model, Choices: []oaiChoice{{Delta: &d, FinishReason: &fr}}, Usage: s.usageOut()}); err != nil {
				return true, err
			}
		}
		return true, nil
	case "error":
		return true, &errEvent{e.Error}
	}
	return false, nil
}

// replayable: thinking blocks go back only with a turn that said or called
// something, as only such a turn is sent back.
func (s *anthropicAnswer) replayable() bool {
	return len(s.thinking) > 0 && (strings.TrimSpace(s.content.String()) != "" || len(s.calls) > 0)
}

// readEvents feeds each event of an SSE body to s.event.
func readEvents(body io.Reader, s *anthropicAnswer) (bool, error) {
	br := bufio.NewReaderSize(body, 64*1024)
	var data strings.Builder
	flush := func() (bool, error) {
		if data.Len() == 0 {
			return false, nil
		}
		raw := data.String()
		data.Reset()
		var e aEvent
		if json.Unmarshal([]byte(raw), &e) != nil {
			return false, nil
		}
		return s.event(e)
	}
	for {
		line, err := br.ReadString('\n')
		t := strings.TrimRight(line, "\r\n")
		switch {
		case t == "":
			if line != "" || err != nil {
				if done, ferr := flush(); done || ferr != nil {
					return done, ferr
				}
			}
		case strings.HasPrefix(t, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(t, "data:"), " "))
		}
		if err != nil {
			if err == io.EOF {
				return flush()
			}
			return false, err
		}
	}
}

// messageEvents is a whole Message as the events that would have streamed
// it, for a server that answered a streamed request in one piece.
func messageEvents(b []byte, s *anthropicAnswer) (bool, error) {
	var m struct {
		Type       string            `json:"type"`
		ID         string            `json:"id"`
		Model      string            `json:"model"`
		Content    []json.RawMessage `json:"content"`
		StopReason string            `json:"stop_reason"`
		Usage      json.RawMessage   `json:"usage"`
		Error      json.RawMessage   `json:"error"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return false, err
	}
	if m.Type == "error" {
		return s.event(aEvent{Type: "error", Error: m.Error})
	}
	evs := []aEvent{{Type: "message_start", Message: &aMessageStart{m.ID, m.Model, m.Usage}}}
	for i, raw := range m.Content {
		var blk struct {
			aContentBlock
			Thinking  string          `json:"thinking"`
			Signature string          `json:"signature"`
			Input     json.RawMessage `json:"input"`
		}
		if json.Unmarshal(raw, &blk) != nil {
			continue
		}
		startBlock := blk.aContentBlock
		startBlock.Text = ""
		evs = append(evs, aEvent{Type: "content_block_start", Index: i, ContentBlock: &startBlock})
		delta := func(d aDelta) { evs = append(evs, aEvent{Type: "content_block_delta", Index: i, Delta: &d}) }
		switch blk.Type {
		case "text":
			delta(aDelta{Type: "text_delta", Text: blk.Text})
		case "tool_use":
			if in := string(bytes.TrimSpace(blk.Input)); in != "" && in != "{}" {
				delta(aDelta{Type: "input_json_delta", PartialJSON: in})
			}
		case "thinking":
			delta(aDelta{Type: "thinking_delta", Thinking: blk.Thinking})
			delta(aDelta{Type: "signature_delta", Signature: blk.Signature})
		}
		evs = append(evs, aEvent{Type: "content_block_stop", Index: i})
	}
	evs = append(evs, aEvent{Type: "message_delta", Delta: &aDelta{StopReason: m.StopReason}, Usage: m.Usage}, aEvent{Type: "message_stop"})
	for _, e := range evs {
		if done, err := s.event(e); done || err != nil {
			return done, err
		}
	}
	return false, nil
}

func (s *anthropicAnswer) read(res *http.Response) (bool, error) {
	if strings.Contains(res.Header.Get("Content-Type"), "event-stream") {
		return readEvents(res.Body, s)
	}
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return false, err
	}
	return messageEvents(b, s)
}

// translate is the Messages answer as the chat completion asked for.
func (c *Client) translate(res *http.Response, stream bool, model string) *http.Response {
	s := &anthropicAnswer{id: "msg", model: model, created: c.now().Unix(), blocks: map[int]*aBlockState{}}
	header := http.Header{}
	for _, k := range []string{"Retry-After", "Request-Id"} {
		if v := res.Header.Get(k); v != "" {
			header.Set(k, v)
		}
	}
	if !stream {
		defer res.Body.Close()
		done, err := s.read(res)
		if err == nil && !done {
			err = fmt.Errorf("the answer ended before it finished")
		}
		if err != nil {
			var ee *errEvent
			if errors.As(err, &ee) {
				b, _ := marshalPlain(map[string]json.RawMessage{"error": ee.raw})
				header.Set("Content-Type", "application/json")
				return &http.Response{StatusCode: http.StatusBadGateway, Status: "502 Bad Gateway", Header: header, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b))}
			}
			return openAIError(http.StatusBadGateway, err.Error())
		}
		fr := finishReason(s.stop)
		msg := &oaiFullMessage{Role: "assistant", ReasoningContent: s.reasoning.String()}
		if t := s.content.String(); t != "" || len(s.calls) == 0 {
			msg.Content = strPtr(t)
		}
		msg.ToolCalls = s.calls
		if s.replayable() {
			msg.ThinkingBlocks = s.thinking
		}
		b, _ := marshalPlain(oaiCompletion{ID: s.id, Object: "chat.completion", Created: s.created, Model: s.model, Choices: []oaiChoice{{Message: msg, FinishReason: &fr}}, Usage: s.usageOut()})
		header.Set("Content-Type", "application/json")
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: header, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b))}
	}
	pr, pw := io.Pipe()
	s.emit = func(ch oaiCompletion) error {
		b, err := marshalPlain(ch)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(pw, "data: %s\n\n", b)
		return err
	}
	go func() {
		defer res.Body.Close()
		done, err := s.read(res)
		var ee *errEvent
		switch {
		case errors.As(err, &ee):
			b, _ := marshalPlain(map[string]json.RawMessage{"error": ee.raw})
			fmt.Fprintf(pw, "data: %s\n\n", b)
		case err != nil:
			pw.CloseWithError(err)
			return
		case !done:
			pw.CloseWithError(io.ErrUnexpectedEOF)
			return
		default:
			io.WriteString(pw, "data: [DONE]\n\n")
		}
		pw.Close()
	}()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: header, Body: pr, ContentLength: -1}
}
