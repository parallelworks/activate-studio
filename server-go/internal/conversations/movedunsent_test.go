package conversations

import "testing"

// A piko chat moved to the Studio's assistant draws its messages not sent
// as the Studio's chats do, with Not sent and Retry; in its session view
// their cards say so, as before.
func TestAPikoChatMovedToTheStudioSaysItsMessageWasNotSent(t *testing.T) {
	for _, engine := range []string{"studio", "pwcode"} {
		t.Run(engine, func(t *testing.T) {
			dir := t.TempDir()
			s := New(dir, dir, Hooks{})
			s.RecordUserTurn("c1", "u1", "hello", nil, "cy")
			s.SetPWCode("c1", &PWCodeLink{Session: "s1"})
			p := "u1"
			s.RecordUserTurn("c1", "u2", "bravo", &p, "cy")
			s.MarkUnsent("c1", "u2")
			p = "u2"
			s.RecordUserTurn("c1", "u3", "charlie", &p, "cy")
			s.SetEngine("c1", engine)
			want := ""
			if engine == "studio" {
				want = NotSentNote
			}
			for _, m := range s.WithUnanswered(s.Get("c1")).Messages {
				if m.ID == "u2" && m.Error != want {
					t.Errorf("bravo's note: %q, want %q", m.Error, want)
				}
			}
		})
	}
}
