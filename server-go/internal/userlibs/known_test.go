package userlibs

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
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

// After a restart, a computer that answers says nothing of a library's
// index, which may have been deleted meanwhile: the ssh connection of the
// Studio before outlives it. The library is not checked yet until something
// looks at its own index. A warm-up looks at them all once, over the
// session it finds open.
func TestKnownAfterARestartWaitsForALookAtEachIndex(t *testing.T) {
	forgetThere(t)
	h, tries, asks, _ := thereHarness(t, "me@lab-box", "u-a", "u-b")
	reg := withRegistry(t, h)
	is := func(when, gone, unasked string) {
		t.Helper()
		b := h.do(http.MethodGet, "/api/user-libraries/known", nil).Body
		var ids []string
		for _, e := range b["gone"].([]any) {
			ids = append(ids, e.(map[string]any)["id"].(string))
		}
		if got := strings.Join(ids, ","); got != gone || fmt.Sprint(b["unasked"]) != unasked {
			t.Fatalf("%s: gone %q, unasked %v; not %q, %s", when, got, b["unasked"], gone, unasked)
		}
	}
	// The session is open, and one of the two was searched.
	site := sshSiteOf(&h.m.load(single)[0])
	if _, err := h.m.Pool.Run(t.Context(), site, "", []string{"true"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(h.dir, "me@lab-box", "idx-u-b", "u-b"), filepath.Join(h.dir, "away")); err != nil {
		t.Fatal(err)
	}
	if !h.m.Pool.Live(site, "") {
		t.Fatal("no session is open")
	}
	is("the computer answers", "", "[u-a u-b]")
	reg.NoteSearch(libraries.Library{ID: "u-a", Label: "u-a", IndexRoot: libraries.RemoteRootOf(single, "u-a")}, time.Now(), nil)
	is("one was searched", "", "[u-b]")

	sessions, ran := tries(), asks()
	for range 3 {
		h.post("/api/user-libraries/warm", nil)
		for end := time.Now().Add(10 * time.Second); asks() == ran && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if b := h.do(http.MethodGet, "/api/user-libraries/known", nil).Body; len(b["gone"].([]any)) > 0 {
			break
		}
	}
	is("the warm-up looked", "u-b", "[]")
	if tries() != sessions || asks() != ran+1 {
		t.Fatalf("three warm-ups: %d sessions, %d looks; not 0 and 1", tries()-sessions, asks()-ran)
	}
}

// A warm-up looks at nothing on a computer that refused the sign-in.
func TestAWarmUpLeavesARefusedComputerAlone(t *testing.T) {
	forgetThere(t)
	h, tries, asks, _ := thereHarness(t, "me@shut-box", "u-a")
	withRegistry(t, h)
	h.failing["me@shut-box"] = "me@shut-box: Permission denied (publickey)."
	h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
	forgetThere(t)
	sessions := tries()
	for range 3 {
		h.post("/api/user-libraries/warm", nil)
	}
	time.Sleep(300 * time.Millisecond)
	if tries() != sessions || asks() != 0 {
		t.Fatalf("%d sessions, %d looks", tries()-sessions, asks())
	}
}

// What the last search of a library was told is in the answer, and goes
// with a Check of another library on its computer that answers: Status
// kept it until it next read the list.
func TestKnownSaysTheLastSearchUntilACheckAnswers(t *testing.T) {
	forgetThere(t)
	h, _, _, _ := thereHarness(t, "me@lab-box", "u-a", "u-b")
	reg := withRegistry(t, h)
	for _, id := range []string{"u-a", "u-b"} {
		l := libraries.Library{ID: id, Label: id, Site: "me@lab-box", IndexRoot: libraries.RemoteRootOf(single, id)}
		reg.NoteSearch(l, time.Now(), &libraries.Omission{ID: id, Label: id, Reason: "me@lab-box refused the sign-in over ssh (Permission denied)"})
	}
	last := func() map[string]any {
		m, _ := h.do(http.MethodGet, "/api/user-libraries/known", nil).Body["lastSearch"].(map[string]any)
		return m
	}
	if m := last(); len(m) != 2 || m["u-b"] == nil {
		t.Fatalf("refused: %v", m)
	}
	if r := h.post("/api/user-libraries/u-a/check", nil); r.Status != 200 {
		t.Fatalf("check: %d %v", r.Status, r.Body)
	}
	if m := last(); len(m) != 2 || m["u-a"] != nil || m["u-b"] != nil {
		t.Fatalf("after the Check: %v", m)
	}
}

// knownIDs is what known says: the libraries something is wrong with, and
// those nothing has looked at.
func knownIDs(h *harness) string {
	b := h.do(http.MethodGet, "/api/user-libraries/known", nil).Body
	var ids []string
	for _, e := range b["gone"].([]any) {
		ids = append(ids, e.(map[string]any)["id"].(string))
	}
	return fmt.Sprint(ids, b["unasked"])
}

// warmUntil sends warm-ups until known says want.
func warmUntil(t *testing.T, h *harness, when, want string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		h.post("/api/user-libraries/warm", nil)
		if knownIDs(h) == want {
			return
		}
	}
	t.Fatalf("%s: %s, not %s", when, knownIDs(h), want)
}

// The sign-in was refused as Settings looked, and is put right by a search
// of one library: the others there are looked at by the next warm-up, not
// "not checked yet" until Settings is opened. Those a look had found well
// before the refusal stay so.
func TestALookThatWasRefusedIsMadeOnceTheComputerAnswers(t *testing.T) {
	forgetThere(t)
	h, tries, asks, _ := thereHarness(t, "me@lab-box", "u-a", "u-b", "u-c")
	reg := withRegistry(t, h)
	site := sshSiteOf(&h.m.load(single)[0])
	refuse := func() {
		t.Helper()
		h.m.Pool.Close()
		h.failing["me@lab-box"] = "me@lab-box: Permission denied (publickey)."
		h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
		if got := knownIDs(h); got != "[u-a u-b u-c] []" {
			t.Fatalf("refused: %s", got)
		}
		sessions, ran := tries(), asks()
		for range 3 {
			h.post("/api/user-libraries/warm", nil)
		}
		time.Sleep(300 * time.Millisecond)
		if tries() != sessions || asks() != ran {
			t.Fatalf("warm-ups of a refused computer: %d sessions, %d looks", tries()-sessions, asks()-ran)
		}
	}
	searchA := func() {
		t.Helper()
		delete(h.failing, "me@lab-box")
		if _, err := h.m.Pool.Run(remote.Act(t.Context(), time.Now()), site, "", []string{"true"}, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		reg.NoteSearch(libraries.Library{ID: "u-a", Label: "u-a", IndexRoot: libraries.RemoteRootOf(single, "u-a")}, time.Now(), nil)
	}
	refuse()
	searchA()
	if got := knownIDs(h); got != "[] [u-b u-c]" {
		t.Fatalf("one searched: %s", got)
	}
	if err := os.Rename(filepath.Join(h.dir, "me@lab-box", "idx-u-b", "u-b"), filepath.Join(h.dir, "away")); err != nil {
		t.Fatal(err)
	}
	warmUntil(t, h, "looked at", "[u-b] []")

	refuse()
	searchA()
	if got := knownIDs(h); got != "[] [u-b]" {
		t.Fatalf("refused again, one searched: %s", got)
	}
	warmUntil(t, h, "looked at again", "[u-b] []")
}

// A look that failed though the computer was reached (a time limit, a
// command that ends with an error) is not made again by every warm-up,
// only once a search there has gone through since.
func TestALookThatFailedOnItsOwnIsNotRepeatedByWarmUps(t *testing.T) {
	forgetThere(t)
	h, _, asks, _ := thereHarness(t, "me@lab-box", "u-a", "u-b")
	reg := withRegistry(t, h)
	site := sshSiteOf(&h.m.load(single)[0])
	if _, err := h.m.Pool.Run(t.Context(), site, "", []string{"true"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	thereMu.Lock()
	thereHosts[single+"|"+site+"|"+remote.KeyID("")] = &thereHost{at: time.Now(), failed: errors.New("the check ended with code 2"), own: true}
	thereMu.Unlock()
	for range 3 {
		h.post("/api/user-libraries/warm", nil)
	}
	time.Sleep(300 * time.Millisecond)
	if asks() != 0 {
		t.Fatalf("%d looks by warm-ups after one that failed", asks())
	}
	reg.NoteSearch(libraries.Library{ID: "u-a", Label: "u-a", IndexRoot: libraries.RemoteRootOf(single, "u-a")}, time.Now(), nil)
	warmUntil(t, h, "a search went through", "[] []")
	if asks() != 1 {
		t.Fatalf("%d looks, not 1", asks())
	}
}

// An answer that cannot be read looked at nothing, and is not asked for
// again by every warm-up.
func TestALookWhoseAnswerCannotBeReadSaysNothing(t *testing.T) {
	forgetThere(t)
	h, _, asks, _ := thereHarness(t, "me@lab-box", "u-a")
	withRegistry(t, h)
	id := filepath.Join(h.dir, "bin", "id")
	b, err := os.ReadFile(id)
	if err != nil {
		t.Fatal(err)
	}
	exe(t, id, string(b)+"echo a line more\n")
	h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
	for range 3 {
		h.post("/api/user-libraries/warm", nil)
	}
	time.Sleep(300 * time.Millisecond)
	if got := knownIDs(h); got != "[] [u-a]" || asks() != 1 {
		t.Fatalf("%s after %d looks", got, asks())
	}
}
