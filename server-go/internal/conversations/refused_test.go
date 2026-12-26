package conversations

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// Why a message not sent was refused is kept in the record, after a
// restart too, and said on read in place of NoReplyNote, flagged Install
// where the way on is Install piko; once the message is sent again it is not.
func TestWhyAMessageWasRefusedIsKept(t *testing.T) {
	ix := t.TempDir()
	s := New(ix, t.TempDir(), Hooks{})
	c := s.Create(nil, "")
	s.RecordUserTurnWith(c.ID, "u1", "alpha one", nil, "", nil)
	s.MarkUnsent(c.ID, "u1")
	s.MarkRefused(c.ID, "u1", "piko is not on this computer any more.", true)

	again := New(filepath.Clean(ix), t.TempDir(), Hooks{})
	m := again.WithUnanswered(again.Get(c.ID)).Messages[0]
	if m.Error != "piko is not on this computer any more." || !m.Install {
		t.Fatalf("after a restart it reads %q, install %v", m.Error, m.Install)
	}
	if b, _ := json.Marshal(m); !strings.Contains(string(b), `"install":true`) || !strings.Contains(string(b), `"error":"piko is not on this computer any more."`) {
		t.Errorf("as the page reads it: %s", b)
	}

	// Sent again in its place: an interrupted reply reads as one.
	again.RecordUserTurnWith(c.ID, "u1", "alpha one", nil, "", nil)
	m = again.WithUnanswered(again.Get(c.ID)).Messages[0]
	if m.Error != NoReplyNote || m.Install || m.Refused != "" {
		t.Errorf("sent again it reads %q, install %v, refused %q", m.Error, m.Install, m.Refused)
	}
}
