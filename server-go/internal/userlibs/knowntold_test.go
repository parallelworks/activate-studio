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

// Whoever shows what the Studio knows of the libraries on other computers is
// told as it changes, whatever changed it, and not where it stays the same.
func TestWhatIsKnownIsToldAsItChanges(t *testing.T) {
	forgetThere(t)
	h, tries, _, _ := thereHarness(t, "me@lab-box", "u-a", "u-b")
	reg := withRegistry(t, h)
	told := make(chan string, 100)
	// What known says, with why the last search of u-a failed.
	word := func() string {
		last, _ := h.do(http.MethodGet, "/api/user-libraries/known", nil).Body["lastSearch"].(map[string]any)
		said, _ := last["u-a"].(map[string]any)
		return strings.TrimSpace(fmt.Sprintln(knownIDs(h), said["reason"]))
	}
	h.m.SetKnown(func() { told <- word() })
	// says waits until one who asks each time it is told has read want.
	says := func(when, want string) {
		t.Helper()
		for {
			select {
			case got := <-told:
				if got == want {
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: never told of %s; it is %s", when, want, word())
			}
		}
	}
	quiet := func() {
		time.Sleep(300 * time.Millisecond)
		for len(told) > 0 {
			<-told
		}
	}
	look := func() { h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil) }
	search := func(id string, said *libraries.Omission) {
		reg.NoteSearch(libraries.Library{ID: id, Label: id, IndexRoot: libraries.RemoteRootOf(single, id)}, time.Now(), said)
	}

	look()
	says("the first look", "[] [] <nil>")
	quiet()
	look()
	time.Sleep(300 * time.Millisecond)
	if n := len(told); n != 0 {
		t.Errorf("told %d times of a look that found the same", n)
	}

	idx := filepath.Join(h.dir, "me@lab-box", "idx-u-b", "u-b")
	if err := os.Rename(idx, filepath.Join(h.dir, "away")); err != nil {
		t.Fatal(err)
	}
	look()
	says("an index gone", "[u-b] [] <nil>")
	if err := os.Rename(filepath.Join(h.dir, "away"), idx); err != nil {
		t.Fatal(err)
	}
	h.do(http.MethodPost, "/api/user-libraries/u-b/check", map[string]any{})
	says("a Check that found it back", "[] [] <nil>")

	quiet()
	search("u-a", &libraries.Omission{ID: "u-a", Label: "u-a", Reason: "its index took too long to answer"})
	says("a search that failed", "[] [] its index took too long to answer")
	quiet()
	search("u-a", &libraries.Omission{ID: "u-a", Label: "u-a", Reason: "its index took too long to answer"})
	if n := len(told); n != 0 {
		t.Errorf("told %d times of a search that came to the same", n)
	}
	if n := tries(); n > 1 {
		t.Errorf("%d tries: telling asked the computer", n)
	}
}

// A computer that refuses anything the Studio does there, a copy as well, is
// told of, with the pool's word for it.
func TestARefusalFoundByAnythingIsTold(t *testing.T) {
	forgetThere(t)
	h, _, _, _ := thereHarness(t, "me@lab-box", "u-a")
	withRegistry(t, h)
	told := make(chan string, 100)
	h.m.SetKnown(func() { told <- knownIDs(h) })
	h.failing["me@lab-box"] = "me@lab-box: Permission denied (publickey)."
	site := sshSiteOf(&h.m.load(single)[0])
	if _, err := h.m.Pool.RunOnce(t.Context(), site, "", []string{"true"}, 10*time.Second, nil); err == nil {
		t.Fatal("not refused")
	}
	select {
	case got := <-told:
		if got != "[u-a] []" {
			t.Errorf("told of %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not told")
	}
}
