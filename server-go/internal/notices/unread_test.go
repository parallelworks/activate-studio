package notices

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

var heldChats = unread.Held{File: "/data/conversations.json", Why: "permission denied", Title: "The chats from before could not be read",
	Admin:  "conversations.json in the Studio's data folder could not be read (permission denied). Make it readable by the Studio's account.",
	Others: "Chats from before could not be read; they come back by themselves once an administrator puts it right."}

var heldSecret = unread.Held{File: "/data/other.json", Why: "permission denied", Title: "other.json could not be read",
	Admin: "other.json in the Studio's data folder could not be read (permission denied)."}

func unreadItems(a Answer) []Item {
	var out []Item
	for _, it := range a.Items {
		if it.Kind == "unread" {
			out = append(out, it)
		}
	}
	return out
}

// The files the Studio could not read are on the Notices page: an
// administrator gets each file, why and what to do; the others one
// sentence without the path, for a file that touches them, and nothing
// for one only administrators are told of.
func TestFilesNotReadAreNoticed(t *testing.T) {
	s := newStudio(t, true)
	s.held = []unread.Held{heldChats, heldSecret}
	s.admins = map[string]bool{"ann": true}
	got := unreadItems(s.read("ann"))
	if len(got) != 2 || got[0].Text != heldChats.Admin || got[1].Text != heldSecret.Admin || got[0].Title != heldChats.Title || got[0].What != "failed" {
		t.Fatalf("administrator: %+v", got)
	}
	got = unreadItems(s.read("bob"))
	if len(got) != 1 || got[0].Text != heldChats.Others || strings.Contains(got[0].Text, "conversations.json") {
		t.Fatalf("another: %+v", got)
	}
	// Dismissed, it stays gone until the reason changes.
	s.ask("bob", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{got[0].ID}})
	if got := unreadItems(s.read("bob")); len(got) != 0 {
		t.Errorf("dismissed: %+v", got)
	}
	s.held[0].Why = "not JSON"
	if got := unreadItems(s.read("bob")); len(got) != 1 {
		t.Errorf("another reason: %+v", got)
	}
	s.held = nil
	if got := unreadItems(s.read("ann")); len(got) != 0 {
		t.Errorf("read again: %+v", got)
	}
}

// On a Studio of one the person administers it.
func TestFilesNotReadOnAStudioOfOne(t *testing.T) {
	s := newStudio(t, false)
	s.held = []unread.Held{heldSecret}
	if got := unreadItems(s.read("")); len(got) != 1 || got[0].Text != heldSecret.Admin {
		t.Fatalf("%+v", got)
	}
}
