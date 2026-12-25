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
		if got := AssistantWhy(false, false, admin); got != "" {
			t.Errorf("off (admin %v): %q", admin, got)
		}
		r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(`{"messages":[]}`))
		r.Header.Set("Content-Type", "application/json")
		refused := Decide(true, e, stream, r, admin) != nil
		got := AssistantWhy(true, false, admin)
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
	if got, want := AssistantWhy(true, true, false), NotKnownRefusal().Reason; got != want {
		t.Errorf("not known: %q, want %q", got, want)
	}
	if got, want := AssistantWhy(true, true, true), AssistantWhy(true, false, true); got != want {
		t.Errorf("not known, an administrator: %q, want %q", got, want)
	}
	// Once the assistant reads it as the person, nothing is said.
	was := Built
	t.Cleanup(func() { Built = was })
	Built = e.Piece
	if got := AssistantWhy(true, false, false); got != "" {
		t.Errorf("built: %q", got)
	}
}
