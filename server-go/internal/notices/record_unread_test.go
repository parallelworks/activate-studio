package notices

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/chat"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A person's record (what they dismissed and saw) that cannot be read, or
// is not JSON, is not written over or moved by a read or a seen: with a
// chat open, seen answers the list, a reply after it is new until it is
// seen, and the file stays as it was. A dismissal is refused while the
// file cannot be read; one not JSON is kept aside before a dismissal is
// written. Once the file reads, what was seen meanwhile is put into it.
func TestARecordNotReadIsNotWrittenOver(t *testing.T) {
	for _, what := range []string{"not readable", "not JSON"} {
		t.Run(what, func(t *testing.T) {
			s := newStudio(t, false)
			p := &person{chats: []chat.ChatState{chatOf("c1", "r1", at(-60))}, libs: []Library{{ID: "l1", Label: "Notes", Error: "no space left"}}}
			s.people[""] = p
			a := s.read("")
			s.ask("", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{a.Items[0].ID}})
			file := (&store{dir: filepath.Join(s.dir, "notices")}).file(single)
			good, _ := os.ReadFile(file)
			if what == "not readable" {
				os.Chmod(file, 0)
				t.Cleanup(func() { os.Chmod(file, 0o600) })
				if _, err := os.ReadFile(file); err == nil {
					t.Skip("this account reads a file of mode 0")
				}
			} else {
				os.WriteFile(file, []byte("{not json"), 0o600)
			}
			before, _ := os.Stat(file)
			unchanged := func(when string) {
				t.Helper()
				now, err := os.Stat(file)
				aside, _ := filepath.Glob(filepath.Join(s.dir, unread.Dir, "*"))
				if err != nil || now.ModTime() != before.ModTime() || now.Size() != before.Size() || len(aside) != 0 {
					t.Fatalf("%s: written over or moved (%v, aside %v)", when, err, aside)
				}
			}
			// As at a restart, with the chat open.
			s.start()
			s.now = at(5)
			seen := func() Answer {
				t.Helper()
				code, a := s.ask("", "POST", "/api/notices/seen", map[string]any{"conversations": []string{"c1"}})
				if code != 200 || a.Chats == nil {
					t.Fatalf("seen: %d %+v", code, a)
				}
				return a
			}
			seen()
			unchanged("a seen")
			p.chats[0] = chatOf("c1", "r2", at(6))
			// Read later than the reply: news from the record begun at 5.
			s.now = at(7)
			if a := s.read(""); a.Chats["c1"].Unread != "reply" {
				t.Fatalf("a reply after it is not new: %+v", a.Chats)
			}
			if a := seen(); a.Chats["c1"].Unread != "" {
				t.Fatalf("seen, still new: %+v", a.Chats)
			}
			if a := s.read(""); a.Chats["c1"].Unread != "" {
				t.Fatalf("seen, new again: %+v", a.Chats)
			}
			unchanged("a read")

			l1 := ""
			for _, it := range s.read("").Items {
				if it.Title == "Notes" {
					l1 = it.ID
				}
			}
			code, _ := s.ask("", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{l1}})
			if what == "not readable" {
				if code != 409 {
					t.Fatalf("dismissed: %d", code)
				}
				unchanged("a dismissal")
				// Readable again: it takes the place of the one in memory,
				// with what was seen meanwhile.
				os.Chmod(file, 0o600)
				if b, _ := os.ReadFile(file); string(b) != string(good) {
					t.Fatalf("changed: %s", b)
				}
				if a := s.read(""); a.Chats["c1"].Unread != "" {
					t.Errorf("read again, the reply seen meanwhile is new: %+v", a.Chats)
				}
				return
			}
			aside, _ := filepath.Glob(filepath.Join(s.dir, unread.Dir, "*"))
			if code != 200 || len(aside) != 1 {
				t.Fatalf("dismissed %d, aside %v", code, aside)
			}
			if b, _ := os.ReadFile(file); !isRecord(b) {
				t.Errorf("not written: %q", b)
			}
			if a := s.read(""); a.Chats["c1"].Unread != "" {
				t.Errorf("after the dismissal, the reply seen is new: %+v", a.Chats)
			}
		})
	}
}
