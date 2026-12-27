package llm

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
)

// WindowFields are the names a model's context size (its window, in
// tokens) goes by in an OpenAI-compatible endpoint's list of models, the
// first given winning: context_window (as ACTIVATE lists it),
// max_model_len (vLLM), context_length (OpenRouter, llama.cpp's router),
// max_context_length, and max_input_tokens (LiteLLM's model_info). A
// single-model llama-server gives none of them (llamaServerWindow).
var WindowFields = []string{"context_window", "max_model_len", "context_length", "max_context_length", "max_input_tokens"}

// windowGroups are the objects of a model's entry some endpoints give its
// size in instead: LiteLLM's model_info, and a limits object.
var windowGroups = []string{"model_info", "limits"}

// ReportedWindow is the context size model entry o of an endpoint's list
// gives, 0 where it gives none: one of WindowFields at its top, else in
// one of its model_info or limits objects, else a single-model
// llama-server's meta.n_ctx. A number written as a string counts; zero, a
// negative, a fraction or anything else does not.
func ReportedWindow(o *jsonobj.Object) int64 {
	if o == nil {
		return 0
	}
	m := make(map[string]json.RawMessage, o.Len())
	for _, k := range o.Keys() {
		m[k] = o.Get(k)
	}
	if n := windowIn(m, true); n > 0 {
		return n
	}
	return llamaServerWindow(m["meta"])
}

// llamaServerWindow is the size a single-model llama-server gives in its
// model's meta object: n_ctx, the window its slots take, and no other name
// there. Never n_ctx_train, the model's trained maximum, which is larger
// than the server takes. An n_ctx of 0, as for a model asleep or not
// loaded, is none.
func llamaServerWindow(raw json.RawMessage) int64 {
	var meta struct {
		NCtx json.RawMessage `json:"n_ctx"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return 0
	}
	return positive(meta.NCtx)
}

func windowIn(m map[string]json.RawMessage, nested bool) int64 {
	for _, f := range WindowFields {
		if n := positive(m[f]); n > 0 {
			return n
		}
	}
	if !nested {
		return 0
	}
	for _, g := range windowGroups {
		var inner map[string]json.RawMessage
		if json.Unmarshal(m[g], &inner) == nil {
			if n := windowIn(inner, false); n > 0 {
				return n
			}
		}
	}
	return 0
}

func positive(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return 0
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil || n <= 0 {
			return 0
		}
		return n
	}
	if f <= 0 || f != math.Trunc(f) || f > math.MaxInt64/2 {
		return 0
	}
	return int64(f)
}
