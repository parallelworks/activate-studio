package userlibs

import (
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A library's card says why its last search was refused, though its last
// connection test passed, until a Check goes through; a library removed
// takes that with it, as another may have its id.
func TestACardSaysWhatTheLastSearchWasTold(t *testing.T) {
	h, _, index := sshHarness(t)
	reg := libraries.New(libraries.Options{IndexBase: h.dir})
	t.Cleanup(func() { reg.Close(time.Second) })
	h.m.eng = &search.Engine{Pool: h.m.Pool, Remote: h.m.Runners, Reg: reg}
	spec := map[string]any{"destination": "me@linux-box", "port": 2222, "indexRoot": index, "label": "Lab index"}
	add := func() string {
		r := h.post("/api/user-libraries/ssh", spec)
		if r.Status != 200 {
			t.Fatalf("add %d %v", r.Status, r.Body)
		}
		return h.listing()["libraries"].([]any)[0].(map[string]any)["id"].(string)
	}
	id := add()
	l := libraries.Library{ID: id, Label: "Lab index", IndexRoot: libraries.RemoteRootOf(single, id)}
	refuse := func() {
		reg.NoteSearch(l, time.Now(), &libraries.Omission{ID: id, Label: l.Label,
			Reason: "me@linux-box refused the sign-in over ssh: press Check on Lab index's card in Settings, Indexing, Libraries, or run ssh me@linux-box in a terminal to see why"})
	}
	if got := h.library(id)["lastSearch"]; got != nil {
		t.Fatalf("never searched: %v", got)
	}
	refuse()
	got, _ := h.library(id)["lastSearch"].(map[string]any)
	if got["reason"] != "me@linux-box refused the sign-in over ssh: press Check, or run ssh me@linux-box in a terminal to see why" || got["partial"] != false || got["at"] == "" {
		t.Fatalf("refused: %v", got)
	}
	if r := h.post("/api/user-libraries/"+id+"/refresh", nil); r.Status != 200 {
		t.Fatalf("check %d %v", r.Status, r.Body)
	}
	if got := h.library(id)["lastSearch"]; got != nil {
		t.Fatalf("after a Check: %v", got)
	}
	refuse()
	if r := h.do("DELETE", "/api/user-libraries/"+id, nil); r.Status != 200 {
		t.Fatalf("remove %d %v", r.Status, r.Body)
	}
	if again := add(); again != id || h.library(id)["lastSearch"] != nil {
		t.Fatalf("added again as %s: %v", again, h.library(again)["lastSearch"])
	}
}
