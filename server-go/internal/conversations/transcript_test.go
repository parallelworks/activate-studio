package conversations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoTranscriptUnlessSaved: recording a reply writes nothing into the
// library, and deleting a chat leaves a transcript saved from it.
func TestNoTranscriptUnlessSaved(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	s := New(dir, kb, Hooks{})
	title := "Pump curves"
	c := s.Create(&title, "alice")
	s.RecordUserTurn(c.ID, "u1", "Which pump fits?", nil, "alice")
	model := "small-model"
	s.RecordAssistantTurn(c.ID, Message{ID: "a1", Role: "assistant", Content: strp("The P-200."), Model: &model, ParentID: strp("u1"), Timestamp: s.Now()})
	if _, err := os.Stat(filepath.Join(kb, ExportDir)); !os.IsNotExist(err) {
		t.Fatalf("a reply wrote %s: %v", ExportDir, err)
	}

	got := Transcript(s.Get(c.ID))
	for _, want := range []string{"# Pump curves\n", "Chat session " + c.ID + ", started ", " by alice.", "## User\n\nWhich pump fits?\n", "## Assistant (small-model)\n\nThe P-200.\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("transcript lacks %q:\n%s", want, got)
		}
	}
	name := TranscriptName(c)
	if name != c.CreatedAt[:10]+"-"+c.ID[:8]+".md" {
		t.Errorf("name %q", name)
	}
	if OwnerTag(c) != "user-alice" {
		t.Errorf("owner tag %q", OwnerTag(c))
	}

	saved := filepath.Join(kb, ExportDir, name)
	os.MkdirAll(filepath.Dir(saved), 0o755)
	os.WriteFile(saved, []byte(got), 0o644)
	if gone := s.Delete(map[string]bool{c.ID: true}, func(*Conversation) bool { return true }); len(gone) != 1 {
		t.Fatalf("deleted %v", gone)
	}
	if _, err := os.Stat(saved); err != nil {
		t.Errorf("deleting the chat removed its saved transcript: %v", err)
	}
}

// A saved transcript holds what was said: a message not sent whose copy
// the chat holds (its Retry sent it at the end) is left out, as is one put
// away with Dismiss, with what answers either; a message not sent and not
// sent again stays, marked (not sent), so it does not read as something
// the model was given.
func TestATranscriptLeavesOutWhatWasNotSaid(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	title := "Retry"
	c := s.Create(&title, "")
	s.mu.Lock()
	x := s.find(c.ID)
	x.Messages = []Message{
		{ID: "u0", Role: "user", Content: strp("first")},
		{ID: "a0", Role: "assistant", Content: strp("the first reply"), ParentID: strp("u0")},
		{ID: "u1", Role: "user", Content: strp("alpha one"), ParentID: strp("a0"), Unsent: true, UnsentIn: "u1", SentAgainAs: "u9"},
		{ID: "n1", Role: "assistant", Content: strp("alpha failed"), ParentID: strp("u1")},
		{ID: "u2", Role: "user", Content: strp("bravo two"), ParentID: strp("u1"), Unsent: true, UnsentIn: "u2"},
		{ID: "u3", Role: "user", Content: strp("charlie put away"), ParentID: strp("u2"), Unsent: true, UnsentIn: "u3", Dismissed: true},
		{ID: "u4", Role: "user", Content: strp("delta, its copy gone"), ParentID: strp("u3"), Unsent: true, UnsentIn: "u4", SentAgainAs: "gone"},
		{ID: "u9", Role: "user", Content: strp("alpha one"), ParentID: strp("a0")},
		{ID: "a9", Role: "assistant", Content: strp("Alpha answered."), ParentID: strp("u9")},
	}
	s.mu.Unlock()
	got := Transcript(s.Get(c.ID))
	body := got[strings.Index(got, "## "):]
	want := "## User\n\nfirst\n\n## Assistant\n\nthe first reply\n\n" +
		"## User (not sent)\n\nbravo two\n\n" +
		"## User (not sent)\n\ndelta, its copy gone\n\n" +
		"## User\n\nalpha one\n\n## Assistant\n\nAlpha answered.\n"
	if body != want {
		t.Errorf("transcript:\n%s\nwant:\n%s", body, want)
	}
}
