package index

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// shutGufi is a copy of this host's GUFI in a folder only this account may
// pass, as a Studio's payload under a home closed to others is; it skips
// where this host's own cannot be run by every account.
func shutGufi(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root passes every folder")
	}
	if why := posixaccess.RunnableByAll(gufiBin); why != "" {
		t.Skipf("this host's GUFI cannot be run by every account: %s", why)
	}
	shut := t.TempDir()
	passed(shut)
	os.Chmod(shut, 0o700)
	if out, err := exec.Command("cp", "-a", filepath.Dir(gufiBin), filepath.Join(shut, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return filepath.Join(shut, "gufi", "bin")
}

// startedWith is the Studio started again with its GUFI at sys.
func (f *fixture) startedWith(sys string) *fixture {
	f.t.Helper()
	g := f.again()
	g.ix.P.GufiBin = sys
	g.ix.beginLooking()
	g.ix.openAtStart(context.Background())
	return g
}

func appendByte(t *testing.T, p string, b byte) {
	t.Helper()
	fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fh.Write([]byte{b})
	fh.Close()
}

func lastByte(t *testing.T, p string) byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil || len(b) == 0 {
		t.Fatalf("%s: %v", p, err)
	}
	return b[len(b)-1]
}

// Where the Studio's GUFI is in a folder other accounts cannot pass, the
// build for the setting makes a copy beside the tree that every account
// may run, before the choice is saved; each start, and each sync, keeps it
// in step with the Studio's, an update between two starts included; it is
// removed with the tree when the setting is turned off. Before it is
// turned on, nothing of it is written.
func TestTheSettingMakesACopyOfGufiEveryAccountMayRun(t *testing.T) {
	f := newSignedIn(t)
	sys := shutGufi(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	f.ix.P.GufiBin = sys
	f.build()
	place := f.place()
	to := filepath.Join(place, posixaccess.GufiCopyName)
	if exists(place) {
		t.Fatal("the place is there before it is turned on")
	}

	// The check counts the copy in the room it shows.
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": place})
	check, _ := body["check"].(map[string]any)
	if n, _ := check["gufiCopy"].(float64); code != 200 || n <= 0 || check["size"].(float64) < n {
		t.Fatalf("the check: %d %s", code, raw)
	}
	if exists(to) {
		t.Fatal("the check made a copy")
	}

	f.switchAccess(true, place)
	if why := posixaccess.GufiCopied(to); why != "" {
		t.Fatalf("after the build: %s", why)
	}
	if !strings.Contains(f.logged(), "people's own accounts run GUFI from "+filepath.Join(to, "bin")) {
		t.Errorf("the log: %s", f.logged())
	}
	// Its place and the copy are passed by everyone, as the tree's place
	// is, and written by this account alone.
	for _, p := range []string{place, to, filepath.Join(to, "bin"), filepath.Join(to, "lib")} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v %v", p, st.Mode(), err)
		}
	}

	g := f.startedWith(sys)
	if dir, why := g.ix.PeopleGufi(); dir != filepath.Join(to, "bin") || why != "" {
		t.Fatalf("after the start: %q %q", dir, why)
	}
	if v := g.accessView(); v.Gufi != "" {
		t.Errorf("the card: %q", v.Gufi)
	}

	// An update of the Studio's GUFI between two starts: the start finds the
	// copy behind it, gives none until it is made again, and makes it.
	appendByte(t, filepath.Join(sys, "gufi_query"), 7)
	h := g.again()
	h.ix.P.GufiBin = sys
	h.ix.gufiAtStart()
	if dir, why := h.ix.PeopleGufi(); dir != "" || why != gufiMaking {
		t.Errorf("an old copy beside a new GUFI is given: %q %q", dir, why)
	}
	h.ix.beginLooking()
	h.ix.openAtStart(context.Background())
	if dir, _ := h.ix.PeopleGufi(); dir != filepath.Join(to, "bin") || lastByte(t, filepath.Join(to, "bin", "gufi_query")) != 7 {
		t.Errorf("after the update: %q", dir)
	}
	if kept, _ := filepath.Glob(to + ".was-*"); len(kept) != 1 {
		t.Errorf("the copy before, which a reading may have started from: %v", kept)
	}

	// Changed while the Studio runs: the next sync brings it in step.
	appendByte(t, filepath.Join(sys, "gufi_query"), 8)
	h.ix.Sweep(context.Background(), func(string) {})
	if lastByte(t, filepath.Join(to, "bin", "gufi_query")) != 8 {
		t.Error("the sync left the copy behind")
	}

	// A copy that cannot be made any more: none is given, and the card and
	// the log say why.
	os.Chmod(place, 0o777)
	appendByte(t, filepath.Join(sys, "gufi_query"), 9)
	h.ix.Sweep(context.Background(), func(string) {})
	os.Chmod(place, 0o755)
	if dir, why := h.ix.PeopleGufi(); dir != "" || !strings.Contains(why, "could not be made at "+to) {
		t.Errorf("a copy that cannot be made: %q %q", dir, why)
	}
	if v := h.accessView(); !strings.Contains(v.Gufi, "could not be made") {
		t.Errorf("the card: %q", v.Gufi)
	}
	h.ix.Sweep(context.Background(), func(string) {})
	if dir, _ := h.ix.PeopleGufi(); dir != filepath.Join(to, "bin") || lastByte(t, filepath.Join(to, "bin", "gufi_query")) != 9 {
		t.Errorf("made again once it can be: %q", dir)
	}

	// Turned off: the copy goes with the tree.
	h.switchAccess(false, "")
	k := h.startedWith(sys)
	if exists(to) || exists(filepath.Join(place, "kb")) {
		t.Errorf("left after it was turned off: copy %v", exists(to))
	}
	if left, _ := filepath.Glob(to + "*"); len(left) != 0 {
		t.Errorf("left beside it: %v", left)
	}
	if dir, _ := k.ix.PeopleGufi(); dir != "" {
		t.Errorf("off: %q", dir)
	}
}

// A copy that cannot be made, here as every account may not pass the
// place's folder, fails the build with its reason, and leaves what was in
// use in use: the choice as it was, no tree and no copy.
func TestACopyOfGufiThatCannotBeMadeFailsTheBuild(t *testing.T) {
	f := newSignedIn(t)
	sys := shutGufi(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	f.ix.P.GufiBin = sys
	f.build()
	shut := t.TempDir()
	os.Chmod(shut, 0o700)
	place := filepath.Join(shut, "place")
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": place, "confirm": true})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	j := f.finished(int(body["job"].(map[string]any)["id"].(float64)))
	if j.State == "done" || j.Error == nil || !strings.Contains(*j.Error, "not every account may pass "+shut) || !strings.Contains(*j.Error, "would have no GUFI") {
		t.Fatalf("the build: %s %v", j.State, j.Error)
	}
	if a := f.ix.savedAccess(); a.On || a.Tree != "" {
		t.Errorf("the choice: %+v", a)
	}
	if left, _ := filepath.Glob(filepath.Join(place, "*")); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	if exists(filepath.Join(place, posixaccess.GufiCopyName)) || !exists(filepath.Join(f.ix.P.GufiIndex, "db.db")) {
		t.Error("what was in use is not as it was")
	}
}

// Once the new tree is in use, the library is read again as the
// administrator who turned it on, with the GUFI people run and the index's
// top. A failure is a line on the card and in the log, and closes nothing;
// it is read so once, at the start that opens the tree.
func TestTheReadAsTheAdministratorOnceTheTreeIsInUse(t *testing.T) {
	f := newSignedIn(t)
	sys := shutGufi(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	f.ix.P.GufiBin = sys
	f.build()
	f.switchAccess(true, "")
	a := f.ix.savedAccess()
	a.ByID, a.By = "ada-id", "ada"
	if err := f.ix.saveAccess(a); err != nil {
		t.Fatal(err)
	}
	type call struct{ owner, gufiDir, gufiWhy, indexRoot string }
	var calls []call
	check := func(_ context.Context, owner, gufiDir, gufiWhy, indexRoot string) error {
		calls = append(calls, call{owner, gufiDir, gufiWhy, indexRoot})
		return errors.New("Your account on teamcluster cannot read the top of Notes's index with GUFI.")
	}
	g := f.again()
	g.ix.P.GufiBin = sys
	g.a.Providers.SharedReadCheck = check
	g.ix.beginLooking()
	g.ix.openAtStart(context.Background())
	want := call{"ada-id", filepath.Join(f.place(), posixaccess.GufiCopyName, "bin"), "", g.ix.P.GufiIndex}
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("%+v, want %+v", calls, want)
	}
	v := g.accessView()
	if v.State != "on" || !strings.Contains(v.InUseCheck, "Read as ada once this index was in use: Your account on teamcluster cannot read the top") {
		t.Errorf("the card: %s %q", v.State, v.InUseCheck)
	}
	if !strings.Contains(g.logged(), "Read as ada once this index was in use") {
		t.Error("the log says nothing of it")
	}
	h := g.again()
	h.ix.P.GufiBin = sys
	h.a.Providers.SharedReadCheck = check
	h.ix.beginLooking()
	h.ix.openAtStart(context.Background())
	if len(calls) != 1 {
		t.Errorf("read again at a later start: %d", len(calls))
	}
	if v := h.accessView(); v.InUseCheck != "" {
		t.Errorf("a later start's card: %q", v.InUseCheck)
	}
}
