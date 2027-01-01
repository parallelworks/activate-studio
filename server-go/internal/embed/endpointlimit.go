package embed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// An endpoint model's input window: the most characters one passage may
// hold. An OpenAI-compatible endpoint's model list often says nothing about
// it, but the servers that serve embeddings do: TEI's /info has
// max_input_length, vLLM's /v1/models has max_model_len. They report
// tokens, so the window is converted conservatively; and a server that
// reports nothing, or lies, is still learned from: a passage the endpoint
// refuses as too long is cut smaller and asked again, and the size that
// worked is kept for the rest of the run and for the next one.

// charsPerToken is how a reported token limit becomes a character window.
// The Studio's own model reads 800 characters at 256 tokens, 3.125 a
// token; 3 stays under that, so a tokenizer that splits text more finely
// than MiniLM's is not overrun. A server whose tokenizer is finer still is
// caught by the refusal and the cut goes smaller.
const charsPerToken = 3

// MinEndpointChars is the smallest window a refusal narrows to. Below it a
// passage is a few words, and the endpoint is refusing something that is
// not a length problem.
const MinEndpointChars = 16

// InputLimit is an input limit an endpoint reports for its model: tokens
// as the server says, and the characters the window uses.
type InputLimit struct {
	Tokens int
	Chars  int
	// From names where the server said it, for the log.
	From string
}

// ProbeInputLimit asks an OpenAI-compatible endpoint what its model reads:
// TEI's /info (max_input_length) and /v1/models (max_model_len, as vLLM
// reports it, or max_input_length or context_length). ok is false when the
// endpoint reports no limit or cannot be asked; neither is an error, since
// a server that says nothing is the common case and the window then comes
// from Settings or the default.
func ProbeInputLimit(ctx context.Context, client *OpenAI) (InputLimit, bool) {
	if client == nil || strings.TrimSpace(client.BaseURL) == "" || client.Model == "" {
		return InputLimit{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if n, from := probeInfo(ctx, client); n > 0 {
		return InputLimit{Tokens: n, Chars: n * charsPerToken, From: from}, true
	}
	if n, from := probeModels(ctx, client); n > 0 {
		return InputLimit{Tokens: n, Chars: n * charsPerToken, From: from}, true
	}
	return InputLimit{}, false
}

// probeInfo reads TEI's /info, which is served at the API root, not under
// /v1: both are tried, since a deployment may mount either.
func probeInfo(ctx context.Context, client *OpenAI) (int, string) {
	base := strings.TrimRight(strings.TrimSpace(client.BaseURL), "/")
	candidates := []string{base + "/info"}
	if i := strings.LastIndex(base, "/v1"); i > 0 && strings.TrimSuffix(base, "/v1")+"/v1" == base {
		candidates = append([]string{base[:i] + "/info"}, candidates...)
	}
	for _, u := range candidates {
		v, ok := getJSON(ctx, client, u)
		if !ok {
			continue
		}
		if n := firstNumber(v, "max_input_length", "max_input_tokens"); n > 0 {
			return n, "the endpoint's /info (max_input_length)"
		}
	}
	return 0, ""
}

// probeModels reads the OpenAI-style /v1/models list and finds the model's
// entry: vLLM's max_model_len, TEI's max_input_length where it lists it,
// and the context_length some gateways publish.
func probeModels(ctx context.Context, client *OpenAI) (int, string) {
	base := strings.TrimRight(strings.TrimSpace(client.BaseURL), "/")
	base = strings.TrimSuffix(base, "/embeddings")
	v, ok := getJSON(ctx, client, base+"/models")
	if !ok {
		return 0, ""
	}
	data, _ := v["data"].([]any)
	var only map[string]any
	for _, item := range data {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		if only == nil {
			only = m
		}
		if id, _ := m["id"].(string); id == client.Model {
			return modelLimit(m), "the endpoint's /models (" + limitField(m) + ")"
		}
	}
	// A server that lists one model without an id this client recognizes
	// is still the model's server; a list of several is not guessed at.
	if len(data) == 1 && only != nil {
		if n := modelLimit(only); n > 0 {
			return n, "the endpoint's /models (" + limitField(only) + ")"
		}
	}
	return 0, ""
}

var limitFields = []string{"max_model_len", "max_input_length", "max_input_tokens", "context_length", "max_context_length"}

func modelLimit(m map[string]any) int {
	for _, f := range limitFields {
		if n := firstNumber(m, f); n > 0 {
			return n
		}
	}
	return 0
}

func limitField(m map[string]any) string {
	for _, f := range limitFields {
		if n := firstNumber(m, f); n > 0 {
			return f
		}
	}
	return ""
}

// getJSON GETs u with the endpoint's key and decodes a JSON object.
func getJSON(ctx context.Context, client *OpenAI, u string) (map[string]any, bool) {
	if _, err := url.Parse(u); err != nil {
		return nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false
	}
	if client.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+client.APIKey)
	}
	hc := client.Client
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, false
	}
	var v map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// firstNumber is the first positive integer among m's fields, which JSON
// decodes as float64; a string holding one is taken too, as some servers
// quote it.
func firstNumber(m map[string]any, fields ...string) int {
	for _, f := range fields {
		switch x := m[f].(type) {
		case float64:
			if x > 0 {
				return int(x)
			}
		case int:
			if x > 0 {
				return x
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

// ResolveEndpointWindow is the window an endpoint model reads: the limit
// its server reports, else the limit set in Settings, else the one a pass
// learned from a refusal, else the default 800 characters. why says which,
// for the index log.
func ResolveEndpointWindow(ctx context.Context, client *OpenAI, configured, learned int) (Window, string) {
	if lim, ok := ProbeInputLimit(ctx, client); ok {
		return WindowForChars(lim.Chars), fmt.Sprintf("the endpoint reports a %d-token input limit (%d characters, %s)", lim.Tokens, lim.Chars, lim.From)
	}
	if configured > 0 {
		return WindowForChars(configured), fmt.Sprintf("the input limit set in Settings (%d characters)", configured)
	}
	if learned > 0 {
		return WindowForChars(learned), fmt.Sprintf("the window a pass learned (%d characters)", learned)
	}
	return EndpointWindow(0), fmt.Sprintf("the default (%d characters)", DefaultEndpointChars)
}

// TooLongError is an endpoint's refusal of a passage longer than its input
// limit: a 400, 413 or 422 whose message says so. Chars and Tokens are the
// limit the message names, when it names one.
type TooLongError struct {
	Model   string
	Status  int
	Message string
	Chars   int
	Tokens  int
}

func (e *TooLongError) Error() string {
	return fmt.Sprintf("embed: %s answered %d: %s", e.Model, e.Status, e.Message)
}

// IsTooLong reports whether err is the endpoint refusing a passage as too
// long.
func IsTooLong(err error) bool {
	var t *TooLongError
	return errors.As(err, &t)
}

var (
	// The limit a refusal names: "reads at most 700 characters",
	// "maximum context length is 512 tokens", "at most 700" where the
	// message said "characters" before. The unit is captured when the
	// phrase carries one.
	limitPhrase  = regexp.MustCompile(`(?i)(?:maximum context length (?:is|of)|at most|no more than|max(?:imum)?(?: of)?|limit(?:ed)? to|exceeds?)\s+(?:is\s+|of\s+|reads\s+)?(\d+)(?:\s+(characters?|tokens?))?`)
	maxFieldToks = regexp.MustCompile(`(?i)max[_ ]?(?:model|input|context|seq(?:uence)?)[_ ]?(?:len|length)\D{0,12}(\d+)`)
	// tooLongWords says a refusal is about length at all, so a bad model
	// name or a malformed request is not narrowed at.
	tooLongWords = regexp.MustCompile(`(?i)too long|too many tokens|context[_ ]length|maximum context|max context|token limit|input length|sequence length|exceeds? the (?:maximum|limit)|longer than (?:the )?(?:maximum|limit)`)
)

// TooLongFrom is the limit a refusal message names, in characters and
// tokens (0 for the one it does not), and whether the message is about
// length at all.
func TooLongFrom(message, code string) (chars, tokens int, ok bool) {
	if !strings.EqualFold(strings.TrimSpace(code), "context_length_exceeded") && !tooLongWords.MatchString(message) {
		return 0, 0, false
	}
	lower := strings.ToLower(message)
	hasChars, hasTokens := strings.Contains(lower, "character"), strings.Contains(lower, "token")
	for _, m := range limitPhrase.FindAllStringSubmatch(message, -1) {
		n, _ := strconv.Atoi(m[1])
		unit := strings.ToLower(m[2])
		switch {
		case strings.HasPrefix(unit, "character"):
			if chars == 0 {
				chars = n
			}
		case strings.HasPrefix(unit, "token"):
			if tokens == 0 {
				tokens = n
			}
		case hasChars && !hasTokens:
			// "input is 800 characters; this model reads at most 700":
			// the unit the message named once is the limit's.
			if chars == 0 {
				chars = n
			}
		case hasTokens && !hasChars:
			if tokens == 0 {
				tokens = n
			}
		case hasChars:
			if chars == 0 {
				chars = n
			}
		}
	}
	if chars == 0 && tokens == 0 {
		if m := maxFieldToks.FindStringSubmatch(message); m != nil {
			tokens, _ = strconv.Atoi(m[1])
		}
	}
	return chars, tokens, true
}

// NarrowWindow is the window to ask again at after a too-long refusal: the
// limit the message names, else three quarters of the current window, and
// never below MinEndpointChars. The window itself comes back when it
// already fits the named limit, so a folder refused at a wider cut than
// another has just narrowed to asks again at the current one instead of
// cutting past it. ok is false when the window cannot shrink further.
func NarrowWindow(w Window, err error) (Window, bool) {
	var t *TooLongError
	if !errors.As(err, &t) {
		return w, false
	}
	cur := w.Cap
	next := t.Chars
	if next <= 0 && t.Tokens > 0 {
		next = t.Tokens * charsPerToken
	}
	if next == cur {
		return w, true
	}
	if next <= 0 || next > cur {
		next = cur * 3 / 4
	}
	if next >= cur {
		next = cur - 1
	}
	if next < MinEndpointChars {
		next = MinEndpointChars
	}
	if next >= cur {
		return w, false
	}
	return WindowForChars(next), true
}

// WindowFile is the learned window state beside the endpoint's settings:
// the input window each endpoint model was last resolved to, by base URL
// and model, so a pass starts where the last one settled and the depth
// record can tell that the window changed.
const WindowFile = "embed-window.json"

// WindowLimit is one entry of WindowFile.
type WindowLimit struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Chars    int    `json:"chars"`
}

type windowLimits struct {
	Limits []WindowLimit `json:"limits"`
}

var windowMu sync.Mutex

// ReadWindow is the window stored for an endpoint's model, or 0.
func ReadWindow(file, endpoint, model string) int {
	if file == "" || model == "" {
		return 0
	}
	windowMu.Lock()
	defer windowMu.Unlock()
	return readWindow(file, endpoint, model)
}

func readWindow(file, endpoint, model string) int {
	raw, err := os.ReadFile(file)
	if err != nil {
		return 0
	}
	var v windowLimits
	if json.Unmarshal(raw, &v) != nil {
		return 0
	}
	for _, l := range v.Limits {
		if l.Model == model && sameEndpoint(l.Endpoint, endpoint) {
			return l.Chars
		}
	}
	return 0
}

// WriteWindow records chars for an endpoint's model, keeping the other
// entries: a window learned for one endpoint or model is not another's.
func WriteWindow(file, endpoint, model string, chars int) error {
	if file == "" || model == "" || chars <= 0 {
		return nil
	}
	windowMu.Lock()
	defer windowMu.Unlock()
	var v windowLimits
	if raw, err := os.ReadFile(file); err == nil {
		json.Unmarshal(raw, &v)
	}
	found := false
	for i, l := range v.Limits {
		if l.Model == model && sameEndpoint(l.Endpoint, endpoint) {
			v.Limits[i].Chars = chars
			found = true
		}
	}
	if !found {
		v.Limits = append(v.Limits, WindowLimit{Endpoint: strings.TrimRight(strings.TrimSpace(endpoint), "/"), Model: model, Chars: chars})
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// sameEndpoint compares two API roots as the client uses them.
func sameEndpoint(a, b string) bool {
	return strings.TrimRight(strings.TrimSpace(a), "/") == strings.TrimRight(strings.TrimSpace(b), "/")
}
