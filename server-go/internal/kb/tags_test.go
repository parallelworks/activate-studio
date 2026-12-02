package kb

import (
	"strings"
	"testing"
)

// Labels are lowercase, hyphenated, stripped of punctuation, and capped.
func TestNormalizeTag(t *testing.T) {
	for in, want := range map[string]string{
		"  Agent Persona ":      "agent-persona",
		"User: Matthew!":        "user-matthew",
		"already-fine_ok":       "already-fine_ok",
		strings.Repeat("x", 60): strings.Repeat("x", 40),
	} {
		if got := NormalizeTag(in); got != want {
			t.Errorf("NormalizeTag(%q) = %q, want %q", in, got, want)
		}
	}
}
