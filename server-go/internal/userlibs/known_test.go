package userlibs

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// What the status panel reads of each library's computer is what the
// Studio already knows, in the cards' words, and never a try to sign in:
// before anything asked, after a refusal, after a search, and once the
// index was found gone.
func TestKnownSaysWhatTheCardsSayAndAsksNothing(t *testing.T) {
	forgetThere(t)
	h, tries, asks, _ := thereHarness(t, "me@lab-box", "u-a", "u-b")
	reg := withRegistry(t, h)
	known := func() string {
		t.Helper()
		sessions, ran := tries(), asks()
		var r answer
		for range 5 {
			r = h.do(http.MethodGet, "/api/user-libraries/known", nil)
		}
		if r.Status != 200 {
			t.Fatalf("%d %v", r.Status, r.Body)
		}
		if tries() != sessions || asks() != ran {
			t.Fatalf("known asked the computer: %d sessions, %d asks", tries()-sessions, asks()-ran)
		}
		var out []string
		for _, e := range r.Body["gone"].([]any) {
			o := e.(map[string]any)
			if o["line"] == "" {
				t.Fatalf("no line: %v", o)
			}
			out = append(out, fmt.Sprint(o["id"], " ", o["unreached"], " ", o["indexGone"]))
		}
		for _, id := range r.Body["unasked"].([]any) {
			out = append(out, fmt.Sprint(id, " unasked"))
		}
		return strings.Join(out, ", ")
	}
	is := func(when, want string) {
		t.Helper()
		if got := known(); got != want {
			t.Fatalf("%s: %q, not %q", when, got, want)
		}
	}
	look := func(q string) { h.do(http.MethodGet, "/api/user-libraries/there?fresh=1"+q, nil) }

	is("nothing asked yet", "u-a unasked, u-b unasked")
	h.failing["me@lab-box"] = "me@lab-box: Permission denied (publickey)."
	look("")
	is("the sign-in refused", "u-a sign-in false, u-b sign-in false")
	delete(h.failing, "me@lab-box")
	look("&try=u-a")
	is("it answers again", "")

	// A search finds the index gone before any card looked.
	l := libraries.Library{ID: "u-a", Label: "u-a", Site: "me@lab-box", IndexRoot: libraries.RemoteRootOf(single, "u-a")}
	reason, _ := libraries.MissingReason(l, "/idx", []string{"/idx"})
	reg.NoteSearch(l, time.Now(), &libraries.Omission{ID: "u-a", Label: "u-a", Reason: reason})
	is("a search found no index", "u-a <nil> true")
	reg.NoteSearch(l, time.Now(), nil)
	is("a search went through", "")

	// A card found it gone; a search that goes through after takes it back.
	if err := os.Rename(filepath.Join(h.dir, "me@lab-box", "idx-u-b", "u-b"), filepath.Join(h.dir, "away")); err != nil {
		t.Fatal(err)
	}
	look("")
	is("a card found no index", "u-b <nil> true")
	reg.NoteSearch(libraries.Library{ID: "u-b", Label: "u-b", IndexRoot: libraries.RemoteRootOf(single, "u-b")}, time.Now(), nil)
	is("a search read it", "")
}
