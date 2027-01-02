package conversations

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

// A steer's words are kept once each, the newest past the most, and are
// there after a restart.
func TestAChatKeepsTheWordsOfItsSteers(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, filepath.Join(dir, "kb"), Hooks{})
	id := s.Create(nil, "").ID
	s.KeepSteered(id, "Please also use zqs/mixB.txt.")
	s.KeepSteered(id, "Please also use zqs/mixB.txt.")
	s.KeepSteered(id, "")
	s.KeepSteered("no such chat", "x")
	for _, c := range []*Conversation{s.Get(id), New(dir, filepath.Join(dir, "kb"), Hooks{}).Get(id)} {
		if !slices.Equal(c.Steered, []string{"Please also use zqs/mixB.txt."}) {
			t.Errorf("kept %q", c.Steered)
		}
	}
	for i := range maxSteered + 5 {
		s.KeepSteered(id, fmt.Sprintf("steer %d", i))
	}
	if got := s.Get(id).Steered; len(got) != maxSteered || got[len(got)-1] != fmt.Sprintf("steer %d", maxSteered+4) {
		t.Errorf("%d kept, the last %q", len(got), got[len(got)-1])
	}
}
