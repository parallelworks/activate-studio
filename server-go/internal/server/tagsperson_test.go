package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// GET /api/tags while the shared library follows its folders' permissions:
// its labels are those of one walk of its index as the person, which no
// path goes out to; where that walk or the gate says no, the shared
// library's labels are left out and the answer says so. Off, the counts
// are main's.
func TestLabelCountsAreThePersons(t *testing.T) {
	b := newPersonBed(t)
	if foldergate.Built < 3 {
		saved := foldergate.Built
		foldergate.Built = 3
		t.Cleanup(func() { foldergate.Built = saved })
	}
	odd := "open/odd\n'name\".md"
	os.WriteFile(filepath.Join(b.kbRoot, odd), []byte("odd text"), 0o644)
	labelAsTheStudio(t, b.a, b.kbRoot, b.cfg.GufiIndex, map[string][]string{
		"open/alpha.md": {"red"}, "top.md": {"red"}, "open/closedfile.md": {"red", "zqsecret"},
		"nolist/secretx.md": {"zqsecret"}, "nolist": {"zqsecret"}, "blind/hiddenx.md": {"blind"},
		"open/sub": {"blue"}, odd: {"odd"},
	}, map[string]os.FileMode{"nolist": 0, "blind": 0o311})

	// The check's command line, as every account on the system sees it.
	real, _ := os.ReadFile(b.spawn)
	cmds := filepath.Join(b.dir, "cmds")
	os.WriteFile(b.spawn, []byte(strings.Replace(string(real), "ada-key|boss-key) exec", `ada-key|boss-key) printf '%s\n' "$PW_API_KEY $2" >> `+cmds+`; exec`, 1)), 0o755)
	t.Cleanup(func() { os.WriteFile(b.spawn, real, 0o755) })
	checks := func(who string) int {
		c, _ := os.ReadFile(cmds)
		n := 0
		for _, l := range strings.Split(string(c), "\n") {
			if strings.HasPrefix(l, who+"-key ") {
				n++
			}
		}
		return n
	}

	type answer struct {
		Tags []struct {
			Tag   string `json:"tag"`
			Count int    `json:"count"`
		} `json:"tags"`
		Omitted []struct {
			ID, Reason string
		} `json:"omitted"`
	}
	ask := func(who string) (map[string]int, answer, string) {
		code, body := b.as(who, "/api/tags")
		var a answer
		if code != 200 || json.Unmarshal([]byte(body), &a) != nil {
			t.Fatalf("%s: %d %s", who, code, body)
		}
		got := map[string]int{}
		for _, x := range a.Tags {
			got[x.Tag] = x.Count
		}
		return got, a, body
	}
	same := func(got, want map[string]int) bool {
		if len(got) != len(want) {
			return false
		}
		for k, v := range want {
			if got[k] != v {
				return false
			}
		}
		return true
	}

	// As the person: the closed file, the file and folder in the closed
	// folder are not counted, nor the file in a folder they may enter but
	// not list, which their search does not find either; the open folder
	// and the odd name are.
	want := map[string]int{"red": 2, "blue": 1, "odd": 1}
	got, a, body := ask("ada")
	if !same(got, want) || len(a.Omitted) != 0 || strings.Contains(body, "zqsecret") {
		t.Errorf("ada: %v, want %v: %s", got, want, body)
	}
	if n := checks("ada"); n != 1 {
		t.Errorf("ada: %d checks, want 1", n)
	}
	c, _ := os.ReadFile(cmds)
	for _, w := range []string{"closedfile", "secretx", "hiddenx", "alpha", "odd", "nolist", "open/sub"} {
		if strings.Contains(string(c), w) {
			t.Errorf("%q on a command line", w)
		}
	}
	// Kept for the person: again within AsPersonTTL, no second check; the
	// next person is checked for themselves.
	ask("ada")
	if n := checks("ada"); n != 1 {
		t.Errorf("ada again: %d checks, want 1", n)
	}
	if got, _, _ := ask("boss"); !same(got, want) || checks("boss") != 1 {
		t.Errorf("boss: %v, %d checks", got, checks("boss"))
	}

	// The check cannot be made: no counts for the shared library, and why.
	got, a, body = ask("far")
	if len(got) != 0 || len(a.Omitted) != 1 || a.Omitted[0].ID != "kb" || !strings.Contains(a.Omitted[0].Reason, "could not be reached") || strings.Contains(body, "zqsecret") {
		t.Errorf("far: %v %s", got, body)
	}

	// Not known: the shared library is its administrators' alone.
	b.a.SetFolderState(app.FoldersNotKnown)
	got, a, body = ask("ada")
	if len(got) != 0 || len(a.Omitted) != 1 || a.Omitted[0].Reason == "" || strings.Contains(body, "zqsecret") {
		t.Errorf("not known: %v %s", got, body)
	}

	// Off: as main counts them, every label, no check, no omitted.
	b.a.SetFolderState(app.FoldersOff)
	before := checks("boss")
	got, a, body = ask("boss")
	if got["red"] != 3 || got["zqsecret"] == 0 || got["blue"] != 1 || len(a.Omitted) != 0 || strings.Contains(body, "omitted") || checks("boss") != before {
		t.Errorf("off: %v %s", got, body)
	}
}
