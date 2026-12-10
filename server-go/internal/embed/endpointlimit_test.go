package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// teiServer answers /info with max_input_length and everything else 404.
func teiServer(t *testing.T, tokens int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"max_input_length": tokens})
	}))
}

func TestProbeReadsTEIsInfo(t *testing.T) {
	srv := teiServer(t, 233)
	defer srv.Close()
	lim, ok := ProbeInputLimit(context.Background(), &OpenAI{BaseURL: srv.URL + "/v1", Model: "m", Client: srv.Client()})
	if !ok {
		t.Fatal("the endpoint's /info was not read")
	}
	if lim.Tokens != 233 || lim.Chars != 699 {
		t.Errorf("limit = %d tokens, %d characters, want 233 and 699", lim.Tokens, lim.Chars)
	}
	if !strings.Contains(lim.From, "/info") {
		t.Errorf("from = %q, want the /info", lim.From)
	}
}

// vLLM reports max_model_len in its model list, in tokens.
func TestProbeReadsMaxModelLenFromTheModelList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "another", "max_model_len": 4096},
			{"id": "the-model", "max_model_len": 512},
		}})
	}))
	defer srv.Close()
	lim, ok := ProbeInputLimit(context.Background(), &OpenAI{BaseURL: srv.URL + "/v1", Model: "the-model", Client: srv.Client()})
	if !ok {
		t.Fatal("the model list's limit was not read")
	}
	if lim.Tokens != 512 || lim.Chars != 1536 {
		t.Errorf("limit = %d tokens, %d characters, want 512 and 1536", lim.Tokens, lim.Chars)
	}
	if !strings.Contains(lim.From, "max_model_len") {
		t.Errorf("from = %q, want max_model_len", lim.From)
	}
}

// The window in force is the reported limit first, then the one set in
// Settings, then the one a pass learned, then the default.
func TestResolveEndpointWindowInOrder(t *testing.T) {
	srv := teiServer(t, 100) // 300 characters
	defer srv.Close()
	client := &OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}
	if w, why := ResolveEndpointWindow(context.Background(), client, 600, 700); w.Cap != 300 || !strings.Contains(why, "reports") {
		t.Errorf("window = %d (%s), want the reported 300", w.Cap, why)
	}
	quiet := &OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}
	quiet.BaseURL = "http://127.0.0.1:1"
	if w, why := ResolveEndpointWindow(context.Background(), quiet, 600, 700); w.Cap != 600 || !strings.Contains(why, "Settings") {
		t.Errorf("window = %d (%s), want the Settings 600", w.Cap, why)
	}
	if w, why := ResolveEndpointWindow(context.Background(), quiet, 0, 700); w.Cap != 700 || !strings.Contains(why, "learned") {
		t.Errorf("window = %d (%s), want the learned 700", w.Cap, why)
	}
	if w, why := ResolveEndpointWindow(context.Background(), quiet, 0, 0); w.Cap != DefaultEndpointChars || !strings.Contains(why, "default") {
		t.Errorf("window = %d (%s), want the default %d", w.Cap, why, DefaultEndpointChars)
	}
}

func TestTooLongFromReadsTheLimitAndTheKind(t *testing.T) {
	for _, c := range []struct {
		msg, code string
		chars     int
		tokens    int
		ok        bool
	}{
		{"input is 800 characters; this model reads at most 700", "context_length_exceeded", 700, 0, true},
		{"This model's maximum context length is 512 tokens. However, you requested 900 tokens.", "", 0, 512, true},
		{"the input is too long: max_model_len is 256", "", 0, 256, true},
		{"the model does not exist", "", 0, 0, false},
		{"bad request", "invalid_request_error", 0, 0, false},
	} {
		chars, tokens, ok := TooLongFrom(c.msg, c.code)
		if ok != c.ok || chars != c.chars || tokens != c.tokens {
			t.Errorf("TooLongFrom(%q, %q) = %d, %d, %v; want %d, %d, %v", c.msg, c.code, chars, tokens, ok, c.chars, c.tokens, c.ok)
		}
	}
}

func TestNarrowWindowTakesTheNamedLimit(t *testing.T) {
	w := EndpointWindow(0)
	next, ok := NarrowWindow(w, &TooLongError{Chars: 700})
	if !ok || next.Cap != 700 || next.Step != 595 {
		t.Fatalf("narrowed to %+v, %v; want 700/595", next, ok)
	}
	// No limit named: three quarters, and never below the floor.
	next, ok = NarrowWindow(w, &TooLongError{})
	if !ok || next.Cap != 600 {
		t.Errorf("narrowed to %+v, %v; want 600", next, ok)
	}
	floor := WindowForChars(MinEndpointChars)
	if _, ok := NarrowWindow(floor, &TooLongError{}); ok {
		t.Error("a window at the floor was narrowed again")
	}
	// A limit above the window cannot be what the refusal means; the
	// window still narrows, by three quarters.
	if next, ok := NarrowWindow(w, &TooLongError{Chars: 5000}); !ok || next.Cap != 600 {
		t.Errorf("a limit above the window narrowed to %+v, %v; want 600", next, ok)
	}
	// A folder refused at a cut wider than the window another folder has
	// just narrowed to asks again at that window, not below it.
	at := WindowForChars(700)
	if next, ok := NarrowWindow(at, &TooLongError{Chars: 700}); !ok || next.Cap != 700 {
		t.Errorf("a refusal naming the current window gave %+v, %v; want it unchanged", next, ok)
	}
}

// The window a pass learns is kept by endpoint and model: one endpoint's
// model does not narrow another's.
func TestWindowFileKeepsEachEndpointAndModel(t *testing.T) {
	file := filepath.Join(t.TempDir(), "embed-window.json")
	if err := WriteWindow(file, "http://one.example/v1/", "m", 700); err != nil {
		t.Fatal(err)
	}
	if err := WriteWindow(file, "http://two.example/v1", "m", 650); err != nil {
		t.Fatal(err)
	}
	if err := WriteWindow(file, "http://one.example/v1", "other", 600); err != nil {
		t.Fatal(err)
	}
	if n := ReadWindow(file, "http://one.example/v1", "m"); n != 700 {
		t.Errorf("one/m = %d, want 700", n)
	}
	if n := ReadWindow(file, "http://two.example/v1", "m"); n != 650 {
		t.Errorf("two/m = %d, want 650", n)
	}
	if n := ReadWindow(file, "http://one.example/v1", "other"); n != 600 {
		t.Errorf("one/other = %d, want 600", n)
	}
	if n := ReadWindow(file, "http://one.example/v1", "unknown"); n != 0 {
		t.Errorf("unknown = %d, want 0", n)
	}
	// A rewrite replaces the entry instead of adding one.
	if err := WriteWindow(file, "http://one.example/v1", "m", 550); err != nil {
		t.Fatal(err)
	}
	if n := ReadWindow(file, "http://one.example/v1", "m"); n != 550 {
		t.Errorf("one/m after = %d, want 550", n)
	}
}

// The client returns a TooLongError for a refusal that names the limit,
// and a plain error for another bad request.
func TestOpenAIReportsATooLongRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if strings.Contains(req.Input[0], "too long") {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
				"message": "input is " + strconv.Itoa(len(req.Input[0])) + " characters; this model reads at most 700",
				"type":    "invalid_request_error",
				"code":    "context_length_exceeded",
			}})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "the model does not exist", "code": "model_not_found"}})
	}))
	defer srv.Close()
	c := &OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client(), Retries: 0}
	_, err := c.EmbedTexts(context.Background(), []string{strings.Repeat("too long ", 100)})
	var tl *TooLongError
	if !IsTooLong(err) || !errors.As(err, &tl) || tl.Chars != 700 {
		t.Fatalf("err = %v, want a TooLongError naming 700 characters", err)
	}
	if !strings.Contains(tl.Error(), "answered 400") || !strings.Contains(tl.Error(), "at most 700") {
		t.Errorf("error text %q does not keep the endpoint's answer", tl.Error())
	}
	if _, err := c.EmbedTexts(context.Background(), []string{"short"}); err == nil || IsTooLong(err) || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("err = %v, want a plain error for a missing model", err)
	}
}
