//go:build !windows

package transfers

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// twoComputers is a Service with three saved locations on two computers:
// one on box.example.com, two on disk.example.com. Each login a stand-in
// makes is a line in its computer's file as it runs; a computer in way
// "refuse" says ssh's refusal, one in way "quiet" says nothing for a while
// and then that it timed out, one in way "hang" says nothing at all, and
// any other runs the command here.
type twoComputers struct {
	s    *Service
	dir  string
	mu   sync.Mutex
	ways map[string]string
}

func newTwoComputers(t *testing.T) *twoComputers {
	t.Helper()
	r := &twoComputers{dir: t.TempDir(), ways: map[string]string{}}
	p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }, Spawn: func(site, key, command string) *exec.Cmd {
		host := "disk"
		if strings.Contains(site, "box.example.com") {
			host = "box"
		}
		r.mu.Lock()
		way := r.ways[host]
		r.mu.Unlock()
		log := "echo x >> " + filepath.Join(r.dir, host) + "; "
		switch way {
		case "refuse":
			return exec.Command("bash", "-c", log+"echo 'ada@"+host+".example.com: Permission denied (publickey).' >&2; exit 255")
		case "hang":
			// Takes the connection and says nothing, as a stopped sshd does.
			return exec.Command("bash", "-c", log+"exec sleep 20")
		case "quiet":
			return exec.Command("bash", "-c", log+"sleep 4; echo 'ssh: connect to host "+host+".example.com port 22: Connection timed out' >&2; exit 255")
		}
		return exec.Command("bash", "-c", log+command)
	}})
	t.Cleanup(p.Close)
	data := filepath.Join(r.dir, "data")
	os.MkdirAll(filepath.Join(data, "f"), 0o755)
	os.MkdirAll(filepath.Join(data, "in"), 0o755)
	os.WriteFile(filepath.Join(data, "f", "a.txt"), []byte("a"), 0o644)
	os.MkdirAll(filepath.Join(r.dir, "home", "Downloads"), 0o755)
	set := DefaultSettings()
	set.SavedLocations = []SavedLocation{
		{ID: "drop", Label: "File drop", Host: "ada@box.example.com", Root: data},
		{ID: "disk", Label: "Lab disk", Host: "ada@disk.example.com", Root: data},
		{ID: "scratch", Label: "Scratch", Host: "ada@disk.example.com", Root: data},
	}
	r.s = New(Deps{
		IndexBase: filepath.Join(r.dir, "ix"),
		Getenv:    func(string) string { return "" },
		Runner:    PoolRunner{P: p},
		Shell:     PoolRunner{P: p}.RemoteShell,
		Libraries: func(ctx context.Context, v Viewer) []LibraryLoc { return nil },
		Clusters:  func(ctx context.Context, v Viewer) ([]string, error) { return nil, nil },
		Settings:  &MemorySettings{S: set},
		Index:     &recIndex{},
		Home:      filepath.Join(r.dir, "home"),
	})
	return r
}

func (r *twoComputers) set(host, way string) {
	r.mu.Lock()
	r.ways[host] = way
	r.mu.Unlock()
}

// logins is how many logins the stand-in made at host so far.
func (r *twoComputers) logins(host string) int {
	b, _ := os.ReadFile(filepath.Join(r.dir, host))
	return strings.Count(string(b), "x\n")
}

func press() context.Context { return remote.Act(context.Background(), time.Now()) }

func byID(ls []Location, id string) Location {
	for _, l := range ls {
		if l.ID == id {
			return l
		}
	}
	return Location{}
}

// A press about saved locations on one computer (a plan, the movers
// between two places, browsing one) asks that computer only: the other
// computer, whose key is refused, has no login from it.
func TestAPressAsksOnlyTheComputersItNames(t *testing.T) {
	r := newTwoComputers(t)
	r.set("box", "refuse")
	presses := map[string]func() error{
		"a plan": func() error {
			_, err := r.s.Plan(press(), single, req(ActionCopy, "saved:disk", []string{"f"}, "saved:scratch", "in"))
			return err
		},
		"the movers": func() error {
			_, err := r.s.Movers(press(), single, "saved:disk", "computer:Downloads")
			return err
		},
		"a browse": func() error {
			_, err := r.s.Browse(press(), single, "saved:scratch", nil)
			return err
		},
	}
	for name, f := range presses {
		if err := f(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n := r.logins("box"); n != 0 {
			t.Fatalf("%s made %d logins at the computer it does not name", name, n)
		}
	}
	// One that names it asks it, as each press does.
	if _, err := r.s.Browse(press(), single, "saved:drop", nil); err == nil {
		t.Fatal("a browse of the refusing location answered")
	}
	if _, err := r.s.Browse(press(), single, "saved:drop", nil); err == nil {
		t.Fatal("a browse of the refusing location answered")
	}
	if n := r.logins("box"); n != 2 {
		t.Fatalf("two browses of it made %d logins there, want 2", n)
	}
}

// The list asks a computer it has no answer from, and then goes by what it
// knows: a computer that refused is not asked again by the list, even one
// a person asks for, and shows what it was told. One that works is asked
// and shown as before.
func TestTheListAsksNobodyAgainWhoRefused(t *testing.T) {
	r := newTwoComputers(t)
	r.set("box", "refuse")
	ls := r.s.Locations(press(), single)
	if n := r.logins("box"); n != 1 {
		t.Fatalf("the first list made %d logins at the refusing computer, want 1", n)
	}
	for i := 0; i < 3; i++ {
		ls = r.s.Locations(press(), single)
	}
	if n := r.logins("box"); n != 1 {
		t.Fatalf("three more lists made %d logins there, want none", n-1)
	}
	drop := byID(ls, "saved:drop")
	if drop.Available || drop.Unasked || !strings.Contains(drop.Why, "Permission denied (publickey)") {
		t.Fatalf("the refusing location: %+v", drop)
	}
	for _, id := range []string{"saved:disk", "saved:scratch"} {
		if l := byID(ls, id); !l.Available || l.Unasked || l.Why != "" {
			t.Fatalf("%s: %+v", id, l)
		}
	}
	// A Test that goes through, or a browse, is a press that names it; the
	// list after it shows what that press found, without a login of its own.
	r.set("box", "")
	if _, err := r.s.Browse(press(), single, "saved:drop", nil); err != nil {
		t.Fatalf("browse with the key taken: %v", err)
	}
	before := r.logins("box")
	ls = r.s.Locations(press(), single)
	if l := byID(ls, "saved:drop"); !l.Available || l.Why != "" {
		t.Fatalf("after the browse: %+v", l)
	}
	if n := r.logins("box") - before; n > 1 {
		t.Fatalf("the list after it made %d logins there", n)
	}
}

// A Test in Settings that goes through, once the key is taken, has the
// very next list show the location as it is.
func TestAListAfterATestThatWentThroughShowsTheLocation(t *testing.T) {
	r := newTwoComputers(t)
	r.set("box", "refuse")
	if l := byID(r.s.Locations(press(), single), "saved:drop"); l.Available {
		t.Fatalf("refused: %+v", l)
	}
	r.set("box", "")
	res, err := r.s.TestSettings(press(), single, TestRequest{Host: "ada@box.example.com", Root: filepath.Join(r.dir, "data")})
	if err != nil || !res.OK {
		t.Fatalf("test: %+v %v", res, err)
	}
	if l := byID(r.s.Locations(press(), single), "saved:drop"); !l.Available || l.Why != "" {
		t.Fatalf("the list after the test: %+v", l)
	}
}

// A computer that does not answer holds the list no longer than listWait:
// the others show as they are, and it shows as not checked yet, neither
// reachable nor gone. Its answer, when it comes, is what the next list
// shows, without a login of its own.
func TestTheListDoesNotWaitForAComputerThatDoesNotAnswer(t *testing.T) {
	r := newTwoComputers(t)
	r.set("box", "quiet")
	t0 := time.Now()
	ls := r.s.Locations(press(), single)
	took := time.Since(t0)
	if took > listWait+time.Second {
		t.Fatalf("the list took %v with one computer quiet", took)
	}
	drop := byID(ls, "saved:drop")
	if drop.Available || !drop.Unasked || drop.Why != "" {
		t.Fatalf("the quiet location: %+v", drop)
	}
	for _, id := range []string{"saved:disk", "saved:scratch"} {
		if l := byID(ls, id); !l.Available || l.Unasked {
			t.Fatalf("%s: %+v", id, l)
		}
	}
	// The same list again while it is still asked: no second login.
	r.s.Locations(press(), single)
	if n := r.logins("box"); n != 1 {
		t.Fatalf("two lists made %d logins at the quiet computer", n)
	}
	time.Sleep(5 * time.Second)
	ls = r.s.Locations(press(), single)
	drop = byID(ls, "saved:drop")
	if drop.Available || drop.Unasked || !strings.Contains(drop.Why, "timed out") {
		t.Fatalf("after its answer: %+v", drop)
	}
	if n := r.logins("box"); n != 1 {
		t.Fatalf("the lists made %d logins at the quiet computer", n)
	}
}

// heldLoc is a saved location at site "site", folder "root", whose ask
// waits for release (or its context) and then gives err.
func heldLoc(release <-chan struct{}, err error) *loc {
	return &loc{Location: Location{ID: "saved:drop", Kind: KindSaved, Label: "File drop", Available: true}, askKey: "site\x00root\x00", askName: "box.example.com",
		ask: func(c context.Context) answer {
			select {
			case <-release:
			case <-c.Done():
				return answer{err: c.Err()}
			}
			return answer{err: err}
		}}
}

// An ask the list began does not write over what a press, or a Test,
// found after it began: the location found reachable stays so, though the
// older ask then ends in silence.
func TestAnOlderAskDoesNotWriteOverANewerPress(t *testing.T) {
	for _, by := range []string{"a press", "a Test"} {
		r := newTwoComputers(t)
		r.s.askWait = 300 * time.Millisecond
		// The list's ask: no answer before it gives up. The list itself
		// stops waiting at once (its request ends), and the ask goes on.
		gone, cancel := context.WithTimeout(press(), 20*time.Millisecond)
		r.s.listAsk(gone, []*loc{heldLoc(make(chan struct{}), nil)})
		cancel()
		// The press, or the Test, finds it reachable meanwhile.
		if by == "a press" {
			open := make(chan struct{})
			close(open)
			r.s.askNamed(press(), heldLoc(open, nil))
		} else {
			r.s.tested("site", "root", "", nil)
		}
		time.Sleep(600 * time.Millisecond)
		r.s.mu.Lock()
		e := r.s.asks["saved:drop"]
		last, busy := e.last, e.done != nil
		r.s.mu.Unlock()
		if busy || last == nil || last.err != nil {
			t.Fatalf("%s: the older ask wrote over it: busy %v, last %+v", by, busy, last)
		}
		ls := []*loc{heldLoc(make(chan struct{}), nil)}
		ls[0].ask = func(context.Context) answer { return answer{} }
		r.s.listAsk(remote.Auto(context.Background()), ls)
		if !ls[0].Available || ls[0].Why != "" {
			t.Fatalf("%s: the next list: %+v", by, ls[0].Location)
		}
	}
}

// A computer that says nothing is named as the other places name one that
// does not answer, not by the deadline that ended the ask: by a press, and
// in the list once the list's own ask has ended.
func TestAQuietComputerIsSaidNotToAnswer(t *testing.T) {
	r := newTwoComputers(t)
	r.s.askWait = time.Second
	l := heldLoc(make(chan struct{}), nil)
	r.s.askNamed(press(), l)
	if l.Available || l.Why != "box.example.com did not answer in 1 second. Check the address, and that this machine can reach it (a VPN, for example)." {
		t.Fatalf("a press: %+v", l.Location)
	}
	r2 := newTwoComputers(t)
	r2.s.askWait = time.Second
	r2.s.listAsk(press(), []*loc{heldLoc(make(chan struct{}), nil)})
	time.Sleep(1500 * time.Millisecond)
	ls := []*loc{heldLoc(make(chan struct{}), nil)}
	r2.s.listAsk(press(), ls)
	if ls[0].Available || ls[0].Why != "box.example.com did not answer in 1 second. Check the address, and that this machine can reach it (a VPN, for example)." {
		t.Fatalf("the list: %+v", ls[0].Location)
	}
}

// A browse says whether its answer is the computer's or the folder's. A
// location whose computer refused, saved or a library host's home, is 502
// with away; a path that is a file, or a folder the account may not read,
// on a computer that answered is the folder's, with no away, and so is one
// at a location whose computer refused before and answers now.
func TestABrowseSaysWhetherItIsTheComputerOrTheFolder(t *testing.T) {
	r := newTwoComputers(t)
	site, err := remote.SSHSite("ada@box.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.s.d.Libraries = func(context.Context, Viewer) []LibraryLoc {
		return []LibraryLoc{{ID: "far", Label: "Far", FS: &RemoteFS{R: r.s.d.Runner, SiteID: site, Dir: filepath.Join(r.dir, "data"), Name: "box.example.com"}}}
	}
	var host string
	for _, l := range r.s.Locations(context.Background(), single) {
		if l.Kind == KindHost {
			host = l.ID
		}
	}
	if host == "" {
		t.Fatal("no host location")
	}
	r.set("box", "refuse")
	for _, id := range []string{"saved:drop", host} {
		_, err := r.s.Browse(press(), single, id, nil)
		if statusOf(err) != 502 || !awayOf(err) || !strings.Contains(messageOf(err), "Permission denied") {
			t.Fatalf("%s refused: %d away=%v %v", id, statusOf(err), awayOf(err), err)
		}
	}
	// The saved location's pane says what to do, from the one place a plan
	// says it (savedTodo), ending with its own Try again; so does the list.
	_, err = r.s.Browse(press(), single, "saved:drop", nil)
	if todo := todoOf(err); !strings.HasPrefix(todo, "The account there did not take a key from this computer. Add this computer's public key") || !strings.HasSuffix(todo, "in a terminal to see why. Then press Try again.") {
		t.Fatalf("the pane's todo: %q", todo)
	}
	if l := byID(r.s.Locations(context.Background(), single), "saved:drop"); l.Todo != todoOf(err) {
		t.Fatalf("the list's todo %q, the pane's %q", l.Todo, todoOf(err))
	}
	// The host's home folder was kept from the first list, so its ask did
	// not reach the computer; the listing did, and the list takes that.
	if l := byID(r.s.Locations(context.Background(), single), host); l.Available || !strings.Contains(l.Why, "Permission denied") {
		t.Fatalf("the list after the host refused a browse: %+v", l)
	}
	file := "f/a.txt"
	if _, err := r.s.Browse(press(), single, "saved:disk", &file); statusOf(err) != 400 || awayOf(err) || !strings.Contains(messageOf(err), "is not a folder") {
		t.Fatalf("a file: %d away=%v %v", statusOf(err), awayOf(err), err)
	}
	if os.Geteuid() != 0 {
		locked := filepath.Join(r.dir, "data", "locked")
		os.MkdirAll(locked, 0o755)
		os.Chmod(locked, 0o111) // entered, not read
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
		p := "locked"
		if _, err := r.s.Browse(press(), single, "saved:disk", &p); statusOf(err) != 403 || awayOf(err) {
			t.Fatalf("a folder it may not read: %d away=%v %v", statusOf(err), awayOf(err), err)
		}
	}
	// File drop's computer answers now: its folder's answer is not away.
	r.set("box", "")
	if _, err := r.s.Browse(press(), single, "saved:drop", &file); statusOf(err) != 400 || awayOf(err) {
		t.Fatalf("a file at a location that refused before: %d away=%v %v", statusOf(err), awayOf(err), err)
	}
}

// An answer that comes in as the ask's time runs out is the computer's
// answer, not silence.
func TestAnAnswerAtTheLastMomentIsNotSilence(t *testing.T) {
	l := &loc{askName: "box.example.com", ask: func(c context.Context) answer {
		<-c.Done()
		return answer{home: "/home/ada"}
	}}
	if a := askOnce(context.Background(), l, 20*time.Millisecond); a.err != nil || a.quiet || a.home != "/home/ada" {
		t.Fatalf("an answer at the last moment: %+v", a)
	}
}

// A saved location whose computer hangs, so the ask ends before ssh says
// anything, says what to do as one that timed out does: a plan, a start,
// and Update now each say to do it again once it answers. What it was told
// reads back without that (SaidOfUnreached).
func TestAComputerThatHangsGetsWhatToDo(t *testing.T) {
	r := newTwoComputers(t)
	r.s.askWait = time.Second
	r.set("box", "hang")
	said := "ada@box.example.com did not answer in 1 second. Check the address, and that this machine can reach it (a VPN, for example)."
	_, err := r.s.Plan(press(), single, req(ActionCopy, "saved:drop", []string{"f"}, "saved:scratch", "in"))
	msg := messageOf(err)
	if statusOf(err) != 502 || !strings.Contains(msg, said+" Make the plan again once it answers, or press Test on the location in Settings, Transfers.") {
		t.Fatalf("a plan from a computer that hangs: %d %q", statusOf(err), msg)
	}
	if got := SaidOfUnreached(msg); got != said {
		t.Fatalf("what it was told: %q", got)
	}
	for _, a := range []Again{AgainStart, AgainAdd, AgainUpdate} {
		l, err := r.s.Location(press(), single, "saved:drop")
		if err != nil {
			t.Fatal(err)
		}
		if a == AgainStart && l.Todo != "Press Try again once it answers." {
			t.Fatalf("its pane's todo: %q", l.Todo)
		}
		msg := messageOf(CannotReach(l, "File drop", a))
		if !strings.Contains(msg, said+" "+a.begins()+" once it answers") || SaidOfUnreached(msg) != said {
			t.Fatalf("%s: %q", a, msg)
		}
	}
}

// A folder of a saved location the account there may not open says so in
// plain words, one it cannot enter and one it can enter and not list; one
// that leads outside still says that, also where what it leads to cannot
// be opened. The location stays available.
func TestAFolderTheAccountMayNotOpenSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every folder")
	}
	r := newTwoComputers(t)
	cases := noEntryCases(t, filepath.Join(r.dir, "data"), filepath.Join(r.dir, "outside"))
	for rel, want := range cases {
		p := rel
		_, err := r.s.Browse(press(), single, "saved:disk", &p)
		if got := statusSaid(err); got != want || awayOf(err) {
			t.Errorf("%s: %q away=%v, want %q", rel, got, awayOf(err), want)
		}
	}
	if l := byID(r.s.Locations(context.Background(), single), "saved:disk"); !l.Available {
		t.Fatalf("Lab disk after: %+v", l)
	}
}

// A location whose own folder the account there may enter and not list
// (mode 0111) stays usable: its listing names the folder in plain words,
// and a folder in it that may be listed is listed, gone to by its path.
func TestALocationWhoseFolderMayNotBeListedStaysUsable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every folder")
	}
	r := newTwoComputers(t)
	data := filepath.Join(r.dir, "data")
	os.Chmod(data, 0o111)
	t.Cleanup(func() { os.Chmod(data, 0o755) })
	if l := byID(r.s.Locations(press(), single), "saved:disk"); !l.Available || l.Why != "" {
		t.Fatalf("the list: %+v", l)
	}
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); statusOf(err) != 403 || awayOf(err) ||
		messageOf(err) != "ada@disk.example.com: "+data+": the account there may not open this folder" {
		t.Errorf("its top: %d %q away=%v", statusOf(err), messageOf(err), awayOf(err))
	}
	f := "f"
	if b, err := r.s.Browse(press(), single, "saved:disk", &f); err != nil || len(b.Entries) != 1 || b.Entries[0].Name != "a.txt" {
		t.Errorf("a folder in it: %+v %v", b, err)
	}
	if l := byID(r.s.Locations(press(), single), "saved:disk"); !l.Available {
		t.Errorf("after: %+v", l)
	}
}
