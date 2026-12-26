package notices

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A person's record (what they dismissed and saw) that cannot be read is
// not written over: the page still lists, a dismissal is refused, and it
// is read again at the next try. One not JSON is left as it is by a
// listing and kept aside before a dismissal is written.
func TestARecordNotReadIsNotWrittenOver(t *testing.T) {
	for _, what := range []string{"not readable", "not JSON"} {
		s := newStudio(t, false)
		p := &person{libs: []Library{{ID: "l1", Label: "Notes", Error: "no space left"}}}
		s.people[""] = p
		a := s.read("")
		if len(a.Items) != 1 {
			t.Fatalf("%s: %s", what, ids(a))
		}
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
		// As at a restart.
		s.start()
		p.libs = append(p.libs, Library{ID: "l2", Label: "Papers", Error: "no space left"})
		a = s.read("")
		if len(a.Items) == 0 {
			t.Fatalf("%s: nothing listed", what)
		}
		now, _ := os.Stat(file)
		if now.ModTime() != before.ModTime() || now.Size() != before.Size() {
			t.Fatalf("%s: a listing wrote over it", what)
		}
		var l2 string
		for _, it := range a.Items {
			if it.Title == "Papers" {
				l2 = it.ID
			}
		}
		code, _ := s.ask("", "POST", "/api/notices/dismiss", map[string]any{"ids": []string{l2}})
		aside, _ := filepath.Glob(filepath.Join(s.dir, unread.Dir, "*"))
		switch what {
		case "not readable":
			now, _ = os.Stat(file)
			if code != 409 || now.ModTime() != before.ModTime() || len(aside) != 0 {
				t.Errorf("%s: dismissed %d, aside %v", what, code, aside)
			}
			// Readable again, what was dismissed stays so.
			os.Chmod(file, 0o600)
			if b, _ := os.ReadFile(file); string(b) != string(good) {
				t.Errorf("%s: changed: %s", what, b)
			}
			if a := s.read(""); len(a.Items) != 1 || a.Items[0].Title != "Papers" {
				t.Errorf("%s: read again: %s", what, ids(a))
			}
		default:
			if code != 200 || len(aside) != 1 {
				t.Errorf("%s: dismissed %d, aside %v", what, code, aside)
			}
			if b, _ := os.ReadFile(file); !isRecord(b) {
				t.Errorf("%s: not written: %q", what, b)
			}
		}
	}
}
