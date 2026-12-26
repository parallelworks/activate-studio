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
	Admin: "other.json in the Studio's data folder could not be read (permission denied).", Href: "#view=settings"}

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
	// Dismissed, the others' sentence stays gone while the file is held;
	// an administrator's comes back when the reason changes.
	s.ask("bob", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{got[0].ID}})
	if got := unreadItems(s.read("bob")); len(got) != 0 {
		t.Errorf("dismissed: %+v", got)
	}
	mine := unreadItems(s.read("ann"))
	s.ask("ann", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{mine[0].ID}})
	s.held[0].Why = "not JSON"
	if got := unreadItems(s.read("bob")); len(got) != 0 {
		t.Errorf("another reason, another: %+v", got)
	}
	if got := unreadItems(s.read("ann")); len(got) != 2 {
		t.Errorf("another reason, administrator: %+v", got)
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

// Two chats files set aside for the same reason are two notices for an
// administrator, named by where each is now, and one for the others,
// named by its sentence. A dismissal of a file no longer listed is
// forgotten: the same fault again later is told again. Only the store's
// link is given; none where it has none.
func TestFilesNotReadNamesAndDismissals(t *testing.T) {
	s := newStudio(t, true)
	s.admins = map[string]bool{"ann": true}
	a, b := heldChats, heldChats
	a.At, b.At = "/data/conversations.json.unread/conversations.json.1", "/data/conversations.json.unread/conversations.json.2"
	s.held = []unread.Held{a, b, heldSecret}
	got := unreadItems(s.read("ann"))
	if len(got) != 3 || got[0].ID == got[1].ID || got[0].Href != "" || got[2].Href != "#view=settings" {
		t.Fatalf("administrator: %+v", got)
	}
	others := unreadItems(s.read("bob"))
	if len(others) != 1 || others[0].Href != "" {
		t.Fatalf("another: %+v", others)
	}
	// The others' notice does not come back as the file is moved aside.
	s.ask("bob", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{others[0].ID}})
	s.held = []unread.Held{heldChats}
	if got := unreadItems(s.read("bob")); len(got) != 0 {
		t.Errorf("back after a move: %+v", got)
	}
	s.ask("ann", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{got[2].ID}})
	if got := unreadItems(s.read("ann")); len(got) != 1 {
		t.Fatalf("dismissed: %+v", got)
	}
	// Put right, then the same fault again.
	s.held = nil
	s.read("ann")
	s.read("bob")
	s.held = []unread.Held{heldChats, heldSecret}
	if got := unreadItems(s.read("ann")); len(got) != 2 {
		t.Errorf("the same fault again, administrator: %+v", got)
	}
	if got := unreadItems(s.read("bob")); len(got) != 1 {
		t.Errorf("the same fault again, another: %+v", got)
	}
}

// A file several stores hold (one all indexes read, held by the main index
// and by each library) is one row, as the first holds it.
func TestAFileHeldTwiceIsListedOnce(t *testing.T) {
	s := newStudio(t, true)
	shared := unread.Held{File: "/data/indexing.json", Why: "/data/indexing.json cannot be read (permission denied)", Title: "indexing.json could not be read", Admin: "nothing is indexed"}
	lib := shared
	lib.Title = "Library Share: indexing.json could not be read"
	s.held = []unread.Held{shared, lib, lib, heldSecret}
	s.admins = map[string]bool{"ann": true}
	got := unreadItems(s.read("ann"))
	if len(got) != 2 || got[0].Title != shared.Title || got[1].Text != heldSecret.Admin {
		t.Fatalf("%+v", got)
	}
}
