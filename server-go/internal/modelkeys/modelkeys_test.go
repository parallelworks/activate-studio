package modelkeys

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeEndpointProtocol(t *testing.T) {
	o, err := NormalizeEndpoint(map[string]any{"auth": "x-api-key", "protocol": "anthropic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(o, &Endpoint{Auth: "x-api-key", Protocol: "anthropic"}) {
		t.Fatalf("got %+v", o)
	}
	if s := SummaryOf(o); s.Protocol != "anthropic" || s.Auth != "x-api-key" {
		t.Fatalf("summary %+v", s)
	}
	// Anthropic's format alone is something to store; OpenAI's is the default.
	if o, _ := NormalizeEndpoint(map[string]any{"protocol": "anthropic"}, nil); o == nil || o.Protocol != "anthropic" {
		t.Fatalf("anthropic alone: %+v", o)
	}
	if o, _ := NormalizeEndpoint(map[string]any{"auth": "bearer", "protocol": "openai"}, nil); o != nil {
		t.Fatalf("all defaults is nothing to store: %+v", o)
	}
	if s := SummaryOf(&Endpoint{Auth: "api-key"}); s.Protocol != "openai" {
		t.Fatalf("options saved before the setting read as OpenAI: %+v", s)
	}
	if _, err := NormalizeEndpoint(map[string]any{"protocol": "gemini"}, nil); err == nil || !strings.Contains(err.Error(), `unknown protocol "gemini"`) {
		t.Fatalf("err %v", err)
	}
}
