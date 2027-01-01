package notices

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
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

// A person's own list not read, or kept as a copy, is told to that person
// alone, in one sentence under a line, neither with the file's name; administrators get the
// file. A copy kept is an entry of its own, named by the copy.
func TestAPersonsOwnListIsToldToThemAlone(t *testing.T) {
	s := newStudio(t, true)
	s.admins = map[string]bool{"ann": true}
	bob := libraries.OwnerHash("bob")
	file := "/data/users/" + bob + "/libraries.json"
	notRead := unread.Held{File: file, Why: "permission denied", Title: "libraries.json could not be read", Admin: "users/" + bob + "/libraries.json in the Studio's data folder could not be read (permission denied).", Others: unread.OwnListSaid, OthersTitle: unread.OwnListTitle, For: bob}
	copied := unread.Held{File: file, At: "/data/unread/users-" + bob + "-libraries.json.2026-12-26T10-00-00.000Z", Why: "kept", Title: "libraries.json could not be read; a copy is kept", Admin: "a copy is kept", Others: unread.OwnListSaid, OthersTitle: unread.OwnListTitle, For: bob}
	for _, list := range [][]unread.Held{{notRead}, {copied}} {
		s.held = list
		if got := unreadItems(s.read("bob")); len(got) != 1 || got[0].Text != unread.OwnListSaid || got[0].Title != unread.OwnListTitle || strings.Contains(got[0].Text+got[0].Title, "libraries.json") {
			t.Errorf("bob: %+v", got)
		}
		if got := unreadItems(s.read("cy")); len(got) != 0 {
			t.Errorf("cy: %+v", got)
		}
		if got := unreadItems(s.read("ann")); len(got) != 1 || got[0].Text != list[0].Admin || got[0].Title != list[0].Title {
			t.Errorf("ann: %+v", got)
		}
	}
	// A later copy is a new entry for administrators.
	later := copied
	later.At = strings.Replace(copied.At, "10-00-00", "11-00-00", 1)
	s.held = []unread.Held{copied}
	first := unreadItems(s.read("ann"))
	s.held = []unread.Held{later}
	if got := unreadItems(s.read("ann")); len(got) != 1 || len(first) != 1 || got[0].ID == first[0].ID {
		t.Errorf("a later copy: %+v, then %+v", first, got)
	}
}

// An entry dismissed before the words of the notices changed stays
// dismissed: its id is the file, where it is now and why for
// administrators, and the sentence for the others, never the line or the
// administrators' text.
func TestANoticesIdDoesNotChangeWithItsWords(t *testing.T) {
	bob := libraries.OwnerHash("bob")
	was := unread.Held{File: "/data/users/" + bob + "/libraries.json", At: "/data/unread/users-" + bob + "-libraries.json.2026-12-26T10-00-00.000Z", Why: "kept",
		Title: "libraries.json could not be read; a copy is kept", Admin: "users/" + bob + "/libraries.json in the Studio's data folder did not hold what the Studio writes there.", Others: unread.OwnListSaid, For: bob}
	now := was
	now.Admin, now.OthersTitle = "/data/users/"+bob+"/libraries.json, bob's list of libraries, did not hold what the Studio writes there.", unread.OwnListTitle
	for _, admin := range []bool{true, false} {
		a, b := heldItems([]unread.Held{was}, admin, bob), heldItems([]unread.Held{now}, admin, bob)
		if len(a) != 1 || len(b) != 1 || a[0].ID != b[0].ID {
			t.Errorf("admin %v: %+v, then %+v", admin, a, b)
		}
	}
}
