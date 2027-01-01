package foldergate

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTheChatSaysBeforeATryWhatASendWouldBeTold: the line the empty chat
// shows where it would read the shared library is there exactly while a
// message would be refused, for each person, and says what the refusal is
// about. With the setting off there is none.
func TestTheChatSaysBeforeATryWhatASendWouldBeTold(t *testing.T) {
	stream := "POST /api/chat/stream"
	e := Routes[stream]
	for _, admin := range []bool{false, true} {
		if got := AssistantWhy(false, false, admin, false); got != "" {
			t.Errorf("off (admin %v): %q", admin, got)
		}
		r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(`{"messages":[]}`))
		r.Header.Set("Content-Type", "application/json")
		refused := Decide(true, e, stream, r, admin) != nil
		got := AssistantWhy(true, false, admin, false)
		if refused != (got != "") {
			t.Errorf("on (admin %v): a send refused %v, line %q", admin, refused, got)
		}
		if refused && (!strings.Contains(got, "assistant does not read the shared library") || !strings.Contains(got, "folders' permissions")) {
			t.Errorf("on (admin %v): %q does not say what is closed", admin, got)
		}
		// Search reads it as the person, so the line says where to look.
		if Routes["GET /api/search"].Piece <= Built && !strings.Contains(got, "Search") {
			t.Errorf("on (admin %v): %q does not name Search", admin, got)
		}
	}
	// Not known: someone who does not administer the Studio is told what
	// a send would be told then; an administrator, what on tells them.
	if got, want := AssistantWhy(true, true, false, false), NotKnownRefusal().Reason; got != want {
		t.Errorf("not known: %q, want %q", got, want)
	}
	if got, want := AssistantWhy(true, true, true, false), AssistantWhy(true, false, true, false); got != want {
		t.Errorf("not known, an administrator: %q, want %q", got, want)
	}
	// Once the assistant reads it as the person, nothing is said.
	was := Built
	t.Cleanup(func() { Built = was })
	Built = e.Piece
	if got := AssistantWhy(true, false, false, true); got != "" {
		t.Errorf("built: %q", got)
	}
}

// TestWithTheSharedLibraryAloneTheChatSaysItAnswersWithoutOne: for someone
// whose only library is the shared one, the chat goes on with no library:
// general answers, and a piko chat in their own folder. The line says so,
// and how to have the assistant read their files.
func TestWithTheSharedLibraryAloneTheChatSaysItAnswersWithoutOne(t *testing.T) {
	for _, admin := range []bool{false, true} {
		got := AssistantWhy(true, false, admin, true)
		for _, want := range []string{"answers without a library", "your only one", "folders' permissions", "add a library of your own under Settings, Indexing, Libraries"} {
			if !strings.Contains(got, want) {
				t.Errorf("admin %v: %q does not say %q", admin, got, want)
			}
		}
		if strings.Contains(got, "not available") {
			t.Errorf("admin %v: %q says the assistant is not available", admin, got)
		}
		if other := AssistantWhy(true, false, admin, false); strings.Contains(other, "your only one") {
			t.Errorf("admin %v, other libraries too: %q", admin, other)
		}
	}
	if got := AssistantWhy(false, false, false, true); got != "" {
		t.Errorf("off: %q", got)
	}
	// Not known: it answers without a library for now, and says why as a
	// message about the shared library would be told.
	if got, want := AssistantWhy(true, true, false, true), noneForNow+" "+NotKnownRefusal().Reason; got != want {
		t.Errorf("not known: %q, want %q", got, want)
	}
}

// TestARefusalOfManySaysDoNot: a refusal whose what is many says "do not"
// and "are not"; one of a tool or a thing, "does not" and "is not". Every
// what in the tables is one of those listed here, so a new one is read
// before it is said.
func TestARefusalOfManySaysDoNot(t *testing.T) {
	plural := map[string]bool{"agents": true, "attachments": true, "folder sizes": true, "labels": true, "label suggestions": true, "links": true,
		"past tasks": true, "personas": true, "Query's files": true, "Saved queries": true, "standing agents": true, "the Studio's MCP tools": true,
		"the Studio's tools": true, "transfers": true}
	seen := map[string]bool{}
	for _, table := range []map[string]Entry{Routes, Tools} {
		for _, e := range table {
			if e.What == "" || seen[e.What] {
				continue
			}
			seen[e.What] = true
			if many(e.What) != plural[e.What] {
				t.Errorf("%q: said as many %v, want %v", e.What, many(e.What), plural[e.What])
			}
		}
	}
	for w := range plural {
		if !seen[w] {
			t.Errorf("%q is no longer in the tables", w)
		}
	}
	if got := sprintf(notYet, "the Studio's MCP tools"); !strings.Contains(got, ": the Studio's MCP tools do not read it as you yet.") {
		t.Errorf("%q", got)
	}
	if got := sprintf(notYet, "the assistant"); !strings.Contains(got, ": the assistant does not read it as you yet.") {
		t.Errorf("%q", got)
	}
	if got := sprintf(refused, "standing agents"); !strings.HasPrefix(got, "Standing agents are not available while") {
		t.Errorf("%q", got)
	}
	if got := sprintf(refused, "Query"); !strings.HasPrefix(got, "Query is not available while") {
		t.Errorf("%q", got)
	}
}

// TestThePagesSayBeforeATryWhatARequestWouldBeTold: what Query, the
// meaning map, the Stats page and attachments say before anything is tried
// is what their requests would be refused with, for each person; the Stats
// page names both of what it shows; attachments speak only where the
// person's would go into the shared library; and not known, someone who
// does not administer the Studio is told what a request would be told then.
func TestThePagesSayBeforeATryWhatARequestWouldBeTold(t *testing.T) {
	for _, admin := range []bool{false, true} {
		got := PagesWhy(false, admin, true)
		q := Decide(true, Routes[queryRoute], queryRoute, httptest.NewRequest("POST", "/api/query", strings.NewReader(`{"canned":"largest"}`)), admin)
		m := Decide(true, Routes[mapRoute], mapRoute, httptest.NewRequest("GET", "/api/kb/semantic-map", nil), admin)
		if q == nil || m == nil || got["query"] != q.Reason || got["map"] != m.Reason {
			t.Errorf("admin %v: %v, a query told %v, the map %v", admin, got, q, m)
		}
		if s := got["stats"]; !strings.Contains(s, "Query and the meaning map do not read it as you yet") {
			t.Errorf("admin %v: the Stats page: %q", admin, s)
		}
		if a := ClosedFor(Routes[attachRoute], admin); a == nil || got["attachments"] != a.Reason {
			t.Errorf("admin %v: attachments %q, the route says %v", admin, got["attachments"], a)
		}
		if _, ok := PagesWhy(false, admin, false)["attachments"]; ok {
			t.Errorf("admin %v: attachments said where they do not go into the shared library", admin)
		}
	}
	nk := NotKnownRefusal().Reason
	for k, v := range PagesWhy(true, false, true) {
		if v != nk {
			t.Errorf("not known, %s: %q", k, v)
		}
	}
	if got, want := PagesWhy(true, true, true), PagesWhy(false, true, true); len(got) != 4 || got["stats"] != want["stats"] {
		t.Errorf("not known, an administrator: %v, want %v", got, want)
	}
}
