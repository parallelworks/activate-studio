package chat

import (
	"strings"
	"testing"
)

func TestPlatformToolHashesMatchTheCatalog(t *testing.T) {
	for name, want := range nodeHashes {
		if got := toolHash(name); got != want {
			t.Errorf("toolHash(%s) = %s, Node's is %s", name, got, want)
		}
	}
	if len(nodeHashes) != len(platformByName) {
		t.Errorf("%d hashes for %d platform tools", len(nodeHashes), len(platformByName))
	}
}

func TestSplitToolArgs(t *testing.T) {
	got := splitToolArgs(`--flag "two words" 'it''s' "" x`)
	want := []string{"--flag", "two words", "its", "", "x"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
}
