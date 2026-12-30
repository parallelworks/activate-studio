package userlibs

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

func TestThereLooksForEachFolder(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "studio"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", thereSh, "_", "~/studio", "~/gone", filepath.Join(home, "studio"), "/no/such/folder", "~")
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, got, ok := parseThere(string(out), 5); !ok || fmt.Sprint(got) != "[{100 } {103 } {100 } {103 } {100 }]" {
		t.Fatalf("got %q", out)
	}
}

// A folder the account cannot read or go into, or one under such a
// folder, is not gone: it cannot be told. Nor is one listed in its folder
// that does not open. Gone is a folder whose folder above can be read and
// does not have it.
func TestThereTellsAFolderThatCannotBeReadFromOneThatIsGone(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	home := t.TempDir()
	for _, d := range []string{"locked/idx/x", "shut", "empty"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, "nothere"), filepath.Join(home, "dangle")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"locked", "shut"} {
		if err := os.Chmod(filepath.Join(home, d), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Join(home, d), 0o755) })
	}
	paths := []string{"~/locked/idx/x", "~/locked", "~/shut", "~/dangle/x", "~/empty/x", "~/gone/deeper", "~/file"}
	cmd := exec.Command("sh", append([]string{"-c", thereSh, "_"}, paths...)...)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	account, got, ok := parseThere(string(out), len(paths))
	if !ok {
		t.Fatalf("not read: %q", out)
	}
	want := []thereState{{'u', filepath.Join(home, "locked")}, {'u', filepath.Join(home, "locked")}, {'u', filepath.Join(home, "shut")},
		{'s', filepath.Join(home, "dangle")}, {'g', ""}, {'g', ""}, {'g', ""}}
	for n := range want {
		if got[n] != want[n] {
			t.Errorf("%s: %c %q, want %c %q", paths[n], got[n].kind, got[n].at, want[n].kind, want[n].at)
		}
	}
	if account == "" || account == "?" {
		t.Errorf("account %q", account)
	}
}

// The card of a library whose index cannot be read says so, as whom and
// why, and offers no Rebuild; one whose index is gone keeps its line.
func TestAnIndexThatCannotBeReadIsNotGone(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	h := newHarness(t, nil)
	box := filepath.Join(h.dir, "box")
	h.homes["me@box"] = box
	for _, d := range []string{"papers", "idx/papers/papers", "notes", "nidx"} {
		if err := os.MkdirAll(filepath.Join(box, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(box, "idx"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(box, "idx"), 0o755) })
	dest, at := "me@box", "2026-12-30T00:00:00Z"
	for _, x := range [][3]string{{"u-papers", "papers", "idx/papers"}, {"u-notes", "notes", "nidx"}} {
		src, dir := filepath.Join(box, x[1]), filepath.Join(box, x[2])
		root := filepath.Join(dir, x[1])
		if err := h.m.appendDef("single", libraries.UserDef{ID: x[0], Label: x[1], Transport: "ssh", Site: dest, Destination: &dest, SourceRoot: &src, IndexRoot: &root,
			Build: &libraries.RemoteBuild{IndexDir: dir, SourceRoot: src}, BuiltAt: &at, State: "ready"}); err != nil {
			t.Fatal(err)
		}
	}
	res := h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
	got := map[string]map[string]any{}
	for _, g := range res.Body["gone"].([]any) {
		o := g.(map[string]any)
		got[o["id"].(string)] = o
	}
	p := got["u-papers"]
	if p == nil || p["indexUnread"] != true || p["indexGone"] != false || p["folderGone"] != false || p["folderUnread"] != false {
		t.Fatalf("papers: %v", p)
	}
	line, _ := p["line"].(string)
	if !strings.Contains(line, "cannot be read as ") || !strings.Contains(line, filepath.Join(box, "idx")+" does not let that account in") || strings.Contains(line, "Rebuild") || strings.Contains(line, "gone.") {
		t.Errorf("papers line %q", line)
	}
	n := got["u-notes"]
	if n == nil || n["indexGone"] != true || !strings.Contains(n["line"].(string), "Rebuild makes it again from the folder") {
		t.Errorf("notes: %v", n)
	}
}

func TestGoneLineSaysWhatIsGoneAndWhatToDo(t *testing.T) {
	yes := true
	idx := "/home/ann/.activate-studio/indexes/papers-1/papers"
	built := &libraries.UserDef{Label: "Papers", IndexRoot: &idx, Build: &libraries.RemoteBuild{IndexDir: "/home/ann/.activate-studio/indexes/papers-1"}}
	connected := &libraries.UserDef{Label: "Old", IndexRoot: &idx, Existing: &yes}
	w := &cloudhome.Where{Cluster: "c1", Cloud: true, Home: "/home/ann"}
	for _, c := range []struct {
		d             *libraries.UserDef
		folder, index string
		fGone, iGone  bool
		w             *cloudhome.Where
		want          string
	}{
		{built, "/home/ann/papers", idx, true, true, w, "/home/ann/papers on c1 is gone, and so is its index. c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed. Remove it from the list, or rebuild it once the folder is back."},
		{built, "/shared/papers", idx, false, true, w, "Its index " + idx + " on c1 is gone. c1 is a cloud cluster: home there is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed. Rebuild makes it again from the folder."},
		{built, "/data/papers", "/data/idx", true, false, nil, "/data/papers on c1 is gone. Search finds what its index still holds. Remove it from the list, or rebuild it once the folder is back."},
		{connected, "", idx, false, true, nil, "Its index " + idx + " on c1 is gone. Remove it from the list, or connect the index again where it is now."},
	} {
		if got := goneLine(c.d, "c1", c.folder, c.index, c.fGone, c.iGone, c.w); got != c.want {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}

func TestLibFolders(t *testing.T) {
	yes := true
	idx, root := "/x/idx/papers", "/home/ann/papers"
	if f, i := libFolders(&libraries.UserDef{SourceRoot: &root, IndexRoot: &idx}); f != root || i != idx {
		t.Errorf("built: %q %q", f, i)
	}
	if f, i := libFolders(&libraries.UserDef{SourceRoot: &root, IndexRoot: &idx, Existing: &yes}); f != "" || i != idx {
		t.Errorf("connected: %q %q", f, i)
	}
	if f, _ := libFolders(&libraries.UserDef{SourceDir: "/data"}); f != "/data" {
		t.Errorf("source dir: %q", f)
	}
}

// forgetThere forgets what is known of each system, before and after a
// test.
func forgetThere(t *testing.T) {
	reset := func() {
		thereMu.Lock()
		thereHosts, systemKnown = map[string]*thereHost{}, map[string]bool{}
		thereMu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

// ageThere makes what is known of each system d older.
func ageThere(d time.Duration) {
	thereMu.Lock()
	defer thereMu.Unlock()
	for _, h := range thereHosts {
		h.at = h.at.Add(-d)
	}
}

// thereHarness has libraries of ids on the system dest, built, with their
// folders there. sessions counts the sessions opened, each one a try to
// sign in where none is open; asks counts the asks that ran there (an
// open session runs more than one). Where slow is there, each ask takes
// 2 s.
func thereHarness(t *testing.T, dest string, ids ...string) (h *harness, sessions, asks func() int, slow string) {
	h = newHarness(t, nil)
	box := filepath.Join(h.dir, dest)
	h.homes[dest] = box
	log, slow := filepath.Join(h.dir, "asks"), filepath.Join(h.dir, "slow")
	bin := filepath.Join(h.dir, "bin")
	exe(t, filepath.Join(bin, "id"), "#!/bin/sh\necho x >> "+log+"\n[ -e "+slow+" ] && sleep 2\necho me\n")
	h.path[dest] = bin
	at := "2026-12-30T00:00:00Z"
	for _, id := range ids {
		src, dir := filepath.Join(box, id), filepath.Join(box, "idx-"+id)
		root := filepath.Join(dir, id)
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(src, 0o755)
		d := dest
		if err := h.m.appendDef(single, libraries.UserDef{ID: id, Label: id, Transport: "ssh", Site: dest, Destination: &d, SourceRoot: &src, IndexRoot: &root,
			Build: &libraries.RemoteBuild{IndexDir: dir, SourceRoot: src}, BuiltAt: &at, State: "ready"}); err != nil {
			t.Fatal(err)
		}
	}
	sessions = func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.sessions)
	}
	asks = func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "x")
	}
	return h, sessions, asks, slow
}

// withRegistry gives h a registry of searches noted.
func withRegistry(t *testing.T, h *harness) *libraries.Registry {
	reg := libraries.New(libraries.Options{IndexBase: h.dir})
	t.Cleanup(func() { reg.Close(time.Second) })
	h.m.eng = &search.Engine{Pool: h.m.Pool, Remote: h.m.Runners, Reg: reg}
	return reg
}

// A system that refuses the sign-in is tried once, however often the
// window is looked at again or Settings opened: again only for a Check on
// one of its cards or a search of one of its libraries that went through.
// Meanwhile each of its cards says the sign-in was refused.
func TestASystemThatRefusesIsTriedOnceForTwentyLooks(t *testing.T) {
	forgetThere(t)
	h, tries, _, _ := thereHarness(t, "me@shut-box", "u-a", "u-b")
	reg := withRegistry(t, h)
	h.failing["me@shut-box"] = "me@shut-box: Permission denied (publickey)."
	look := func(q string, want string) {
		t.Helper()
		r := h.do(http.MethodGet, "/api/user-libraries/there?fresh=1"+q, nil)
		g, _ := r.Body["gone"].([]any)
		if r.Status != 200 {
			t.Fatalf("%s: %d %v", q, r.Status, r.Body)
		}
		if want == "" {
			if len(g) != 0 {
				t.Fatalf("%s: %v", q, g)
			}
			return
		}
		if len(g) != 2 {
			t.Fatalf("%s: %v", q, g)
		}
		for _, e := range g {
			o := e.(map[string]any)
			line, _ := o["line"].(string)
			if o["unreached"] != want || o["indexGone"] != false || !strings.Contains(line, "me@shut-box refused the sign-in over ssh") || !strings.Contains(line, "press Check") {
				t.Fatalf("%s: %v", q, o)
			}
		}
	}
	for range 20 {
		look("", "sign-in")
	}
	if n := tries(); n != 1 {
		t.Fatalf("twenty looks tried %d times", n)
	}
	look("&shown=1", "sign-in")
	look("&try=u-other", "sign-in")
	if n := tries(); n != 1 {
		t.Fatalf("Settings opened, or a Check elsewhere, tried again: %d", n)
	}
	look("&try=u-b", "sign-in")
	if n := tries(); n != 2 {
		t.Fatalf("a Check on one of its cards: %d tries", n)
	}
	look("", "sign-in")
	look("&try=u-b", "sign-in")
	if n := tries(); n != 3 {
		t.Fatalf("a second Check: %d tries", n)
	}
	// It lets the account in again, and a search goes through: the pool
	// hears it answer, and the search is noted.
	delete(h.failing, "me@shut-box")
	site, _ := remote.SSHSite("me@shut-box", 0, nil)
	if _, err := h.m.Pool.Run(remote.Act(context.Background(), time.Now()), site, "", []string{"true"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	reg.SearchWorks(libraries.RemoteRootOf(single, "u-a"))
	look("", "")
	if n := tries(); n != 4 {
		t.Fatalf("after a search that went through: %d tries", n)
	}
}

// A search that failed because the sign-in was refused, or the system did
// not answer, was the try: the look after it does not ask again. One that
// failed for another reason asks, as the system answers.
func TestASearchRefusedIsTheTry(t *testing.T) {
	forgetThere(t)
	h, _, asks, _ := thereHarness(t, "me@box", "u-a")
	reg := withRegistry(t, h)
	l := libraries.Library{ID: "u-a", Label: "u-a", IndexRoot: libraries.RemoteRootOf(single, "u-a")}
	look := func(q string) { h.do(http.MethodGet, "/api/user-libraries/there?fresh=1"+q, nil) }
	look("")
	if n := asks(); n != 1 {
		t.Fatalf("first look: %d asks", n)
	}
	for _, reason := range []string{"me@box refused the sign-in over ssh: press Check on u-a's card in Settings, Indexing, Libraries, or run ssh me@box in a terminal to see why",
		"not reachable over ssh: ssh: connect to host box port 22: Connection timed out"} {
		before := asks()
		reg.NoteSearch(l, time.Now(), &libraries.Omission{ID: l.ID, Label: l.Label, Reason: reason})
		for range 3 {
			look("")
		}
		if n := asks(); n != before {
			t.Fatalf("after %q: %d asks, not %d", reason, n, before)
		}
		look("&try=u-a")
		if n := asks(); n != before+1 {
			t.Fatalf("a Check after %q: %d asks, not %d", reason, n, before+1)
		}
	}
	before := asks()
	reg.NoteSearch(l, time.Now(), &libraries.Omission{ID: l.ID, Label: l.Label, Reason: "its index cannot be read"})
	look("")
	if n := asks(); n != before+1 {
		t.Fatalf("after a search the system answered: %d asks, not %d", n, before+1)
	}
}

// Systems are asked side by side, so one slow to answer holds back no
// other, and an ask of a system while one is under way waits for that
// one's answer.
func TestSystemsAreAskedSideBySideAndOnceAtATime(t *testing.T) {
	forgetThere(t)
	h, _, asks, slow := thereHarness(t, "me@slow-a", "u-a")
	box := filepath.Join(h.dir, "me@slow-b")
	h.homes["me@slow-b"] = box
	h.path["me@slow-b"] = h.path["me@slow-a"]
	src, dir, at, d := filepath.Join(box, "b"), filepath.Join(box, "idx-b"), "2026-12-30T00:00:00Z", "me@slow-b"
	root := filepath.Join(dir, "b")
	os.MkdirAll(root, 0o755)
	os.MkdirAll(src, 0o755)
	if err := h.m.appendDef(single, libraries.UserDef{ID: "u-b", Label: "b", Transport: "ssh", Site: d, Destination: &d, SourceRoot: &src, IndexRoot: &root,
		Build: &libraries.RemoteBuild{IndexDir: dir, SourceRoot: src}, BuiltAt: &at, State: "ready"}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(slow, nil, 0o644)
	start := time.Now()
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
			if r.Status != 200 || len(r.Body["gone"].([]any)) != 0 {
				t.Errorf("%d %v", r.Status, r.Body)
			}
		}()
	}
	wg.Wait()
	if took := time.Since(start); took >= 4*time.Second {
		t.Errorf("two systems of 2 s each took %v: asked one after the other", took)
	}
	if n := asks(); n != 2 {
		t.Errorf("three looks at two systems asked %d times, not 2", n)
	}
}
