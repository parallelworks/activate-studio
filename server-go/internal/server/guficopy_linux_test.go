package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// The GUFI a person's reading of the shared library runs is the folder the
// index gives for people (Providers.PeopleGufi), asked at each reading.
// Where the Studio's own is in a folder only its account may pass, as a
// payload under a home closed to others, the person's account cannot run
// it, and their search fails, as on main, which gives every reading the
// Studio's own; from the copy every account may run, they find what they
// may open and nothing else; with none, their search says so in one
// sentence, and an administrator's says why.
func TestAPersonsSearchRunsTheGufiTheIndexGivesForPeople(t *testing.T) {
	b := newTwoAccountBed(t, false)
	gufi := os.Getenv("STUDIO_GUFI_BIN")
	if gufi == "" {
		gufi = "/opt/gufi/bin"
	}
	if why := posixaccess.RunnableByAll(gufi); why != "" {
		t.Skipf("this host's GUFI cannot be run by every account: %s", why)
	}
	dir := t.TempDir()
	for d := dir; d != "/" && d != os.TempDir(); d = filepath.Dir(d) {
		os.Chmod(d, 0o755)
	}
	shut := filepath.Join(dir, "home")
	os.Mkdir(shut, 0o700)
	if out, err := exec.Command("cp", "-a", filepath.Dir(gufi), filepath.Join(shut, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sys := filepath.Join(shut, "gufi", "bin")
	give := func(dir, why string, making bool) {
		b.a.Providers.PeopleGufi = func() (string, string, bool) { return dir, why, making }
	}

	// The Studio's own, which nob cannot pass to: what main gives.
	give(sys, "", false)
	if _, out, body := b.search("nob", openWord, nil); len(out.Hits) > 0 || !strings.Contains(body, "GUFI could not be run as you") {
		t.Errorf("nob and GUFI in a folder they cannot pass: %s", body)
	}

	// The copy beside the index, which every account may run.
	place := filepath.Join(dir, "place")
	os.Mkdir(place, 0o755)
	to := filepath.Join(place, posixaccess.GufiCopyName)
	if _, err := posixaccess.CopyGufi(context.Background(), sys, to); err != nil {
		t.Fatal(err)
	}
	give(filepath.Join(to, "bin"), "", false)
	code, out, body := b.search("nob", openWord, nil)
	if code != 200 || !strings.Contains(paths(out.Hits), "open/alpha.md") {
		t.Fatalf("nob from the copy: %d %s", code, body)
	}
	for _, q := range []string{secretWord, secretName} {
		if code, out, body := b.search("nob", q, nil); code != 200 || len(out.Hits) != 0 {
			t.Errorf("nob %s from the copy: %d %s", q, code, body)
		}
	}

	// None: one sentence, never a bare failure or an empty list; never
	// GUFI from the person's own PATH.
	for _, c := range []struct {
		making bool
		want   string
	}{
		{true, "cannot be read as each person here: the copy of GUFI that every account runs is being made ready. Try again in a moment."},
		{false, "cannot be read as each person here: the GUFI each person runs on its index is not ready. An administrator can see why on its card"},
	} {
		give("", "a copy that every account may run could not be made at "+to+": no room", c.making)
		code, out, body := b.search("nob", openWord, nil)
		if code == 200 && len(out.Hits) > 0 || !strings.Contains(body, c.want) || strings.Contains(body, to) {
			t.Errorf("none, making %v: %d %s", c.making, code, body)
		}
	}
	code, _, body = b.search("boss", openWord, nil)
	if !strings.Contains(body, "could not be made at "+to+": no room") {
		t.Errorf("an administrator is not told why: %d %s", code, body)
	}
}
