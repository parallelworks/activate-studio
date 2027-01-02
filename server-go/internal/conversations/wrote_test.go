package conversations

import (
	"path/filepath"
	"slices"
	"testing"
)

// A chat's own files go with a move and a copy, are forgotten where
// another file takes the place, and are there after a restart.
func TestAChatsOwnFilesFollowTheirMoves(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, filepath.Join(dir, "kb"), Hooks{})
	id := s.Create(nil, "").ID
	s.KeepWrote(id, "a", []string{"r/one.md", "r/two.md", "three.md"}, nil)
	s.KeepWrote(id, "b", []string{"three.md"}, nil)
	s.KeepWrote(id, "a", []string{"three.md"}, nil) // once
	s.KeepWrote("no such chat", "a", []string{"x"}, nil)
	s.MoveWrote(id, "a", "r", "s", false)
	s.MoveWrote(id, "a", "s/one.md", "copy.md", true)
	s.MoveWrote(id, "a", "other.md", "three.md", false)
	s.KeepWrote(id, "a", nil, []string{"s/two.md"})
	want := []WroteFile{{"a", "s/one.md"}, {"a", "copy.md"}, {"b", "three.md"}}
	for _, c := range []*Conversation{s.Get(id), New(dir, filepath.Join(dir, "kb"), Hooks{}).Get(id)} {
		got := c.Wrote
		if len(got) != len(want) || slices.ContainsFunc(want, func(f WroteFile) bool { return !slices.Contains(got, f) }) {
			t.Errorf("%v, want %v", got, want)
		}
	}
}
