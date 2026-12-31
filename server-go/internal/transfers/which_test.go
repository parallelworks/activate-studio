package transfers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// Two places with one name are told apart wherever a transfer names them:
// its plan, the Transfers list and an error. One that has its name alone
// is said as before.
func TestTwoPlacesOfOneNameAreToldApart(t *testing.T) {
	r := newRig(t)
	r.set.S.SavedLocations[0].Label = "knowledge base"
	write(t, filepath.Join(r.hostA, "a.txt"), "a")
	p := r.mustPlan(single, req(ActionCopy, "saved:a", []string{"a.txt"}, "library:kb", ""))
	if p.Source.Which != "saved location on user@host-a" || p.Destination.Which != "library on this computer" || p.Source.Label != "knowledge base" {
		t.Fatalf("plan: %+v to %+v", p.Source, p.Destination)
	}
	if p.Label != "Copy a.txt to Knowledge base (library on this computer)" {
		t.Fatalf("the plan's title: %s", p.Label)
	}
	if q := r.mustPlan(single, req(ActionCopy, "saved:a", []string{"a.txt"}, "saved:b", "")); q.Source.Which == "" || q.Destination.Which != "" {
		t.Fatalf("Host B has its name alone: %+v", q.Destination)
	}
	if _, err := r.s.Start(context.Background(), single, p.ID, ByUser, ""); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	r.s.Routes(mux, nil, func(*http.Request) (Viewer, error) { return single, nil })
	list := func() Transfer {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/transfers", nil))
		var page Page
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Transfers) != 1 {
			t.Fatalf("%v %s", err, w.Body)
		}
		return page.Transfers[0]
	}
	r.wait(single, list().ID)
	if x := list(); x.Source.Which != "saved location on user@host-a" || x.Destination.Which != "library on this computer" {
		t.Fatalf("list: %+v to %+v", x.Source, x.Destination)
	}
	if x := list(); x.Label != "Copy a.txt to Knowledge base (library on this computer)" {
		t.Fatalf("the title in the list: %s", x.Label)
	}
	// Renamed since: its record keeps the name it had, still told apart.
	r.set.S.SavedLocations[0].Label = "Host A"
	if x := list(); x.Source.Label != "knowledge base" || x.Source.Which == "" {
		t.Fatalf("renamed since: %+v", x.Source)
	}

	r.set.S.SavedLocations[0].Label = "Knowledge base"
	r.set.S.SavedLocations[0].Root = r.dir + "/no-such-root"
	_, err := r.s.Plan(context.Background(), single, req(ActionCopy, "saved:a", []string{"a.txt"}, "library:kb", ""))
	if err == nil || !strings.HasPrefix(err.Error(), "Knowledge base (saved location on user@host-a) cannot be reached: ") {
		t.Fatalf("not reached: %v", err)
	}
}

// A title the Studio gave names its ends as the rest of the row does; one a
// person gave stays as it is.
func TestATitleTellsItsPlacesApart(t *testing.T) {
	saved := End{Label: "Lab seals", Which: "saved location on ada@storage-lab1", Paths: []string{""}}
	copied := End{Label: "Lab seals", Which: "library on this computer"}
	one := End{Label: "Lab seals", Which: saved.Which, Paths: []string{"Lab seals"}}
	alone := End{Label: "My library"}
	for _, c := range []struct {
		label    string
		from, to End
		want     string
	}{
		{"Update Lab seals", saved, copied, "Update Lab seals (library on this computer)"},
		{"Copy fan.txt to Lab seals", alone, saved, "Copy fan.txt to Lab seals (saved location on ada@storage-lab1)"},
		{"Sync Lab seals to My library", saved, alone, "Sync Lab seals (saved location on ada@storage-lab1) to My library"},
		{"Copy Lab seals to My library", one, alone, "Copy Lab seals to My library"},
		{"Copy fan.txt to My library", saved, alone, "Copy fan.txt to My library"},
		{"Seals for the review", saved, copied, "Seals for the review"},
	} {
		if got := titled(c.label, &c.from, &c.to); got != c.want {
			t.Errorf("%s: %s", c.label, got)
		}
	}
}

// Once an update has ended, nothing says that its index shows the change as
// soon as it does.
func TestAnEndedUpdateNoLongerSaysWhenItEnds(t *testing.T) {
	stays := "The index of Lab rows shows this change after its next refresh"
	n := &Named{}
	for state, want := range map[string]int{StateRunning: 2, StateVerifying: 2, StateSucceeded: 1, StateFailed: 1} {
		x := Transfer{State: state, IndexNotes: []string{"The index of Lab seals shows this change " + updateEnds, stays}}
		kept := x.IndexNotes
		n.says(&x)
		if len(x.IndexNotes) != want || x.IndexNotes[want-1] != stays || kept[0] == stays {
			t.Errorf("%s: %q", state, x.IndexNotes)
		}
	}
}

// Why a copy library takes no files names where they go instead, never by
// the library's own name alone.
func TestACopyNamedAsItsLocationSaysWhereFilesGo(t *testing.T) {
	c := &libraries.CopyOf{Location: "saved:lab", Label: "Lab seals"}
	if s := copyReadOnly("lab seals", c); !strings.HasPrefix(s, "it is a copy of Lab seals (saved location) that") {
		t.Fatal(s)
	}
	if s := copyReadOnly("Seals here", c); !strings.HasPrefix(s, "it is a copy of Lab seals that") {
		t.Fatal(s)
	}
}
