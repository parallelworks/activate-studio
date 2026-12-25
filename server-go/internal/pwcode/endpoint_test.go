package pwcode

import "testing"

func TestEndpointModel(t *testing.T) {
	for model, want := range map[string]string{
		"inference-server/lab/coder-32b":   "lab",
		"inference-server/lab/org/model:1": "lab",
		"inference-server/lab":             "",
		"inference-server//m":              "",
		"me:openai/gpt-5":                  "",
		"platform/claude-sonnet":           "",
		"claude-code/sonnet":               "",
		"":                                 "",
	} {
		if s, ok := EndpointModel(model); s != want || ok != (want != "") {
			t.Errorf("%q: %q %v", model, s, ok)
		}
	}
}
