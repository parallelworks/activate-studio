package memlimit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	const total = 16 << 30
	for _, c := range []struct {
		in   string
		want uint64
		bad  bool
	}{
		{"", 0, false}, {"off", 0, false}, {"0", 0, false},
		{"50%", 8 << 30, false}, {"10%", total / 10, false}, {" 25 % ", 4 << 30, false},
		{"6G", 6 << 30, false}, {"6GiB", 6 << 30, false}, {"512M", 512 << 20, false}, {"1.5g", 3 << 29, false},
		{"1048576", 1 << 20, false},
		{"0%", 0, true}, {"150%", 0, true}, {"lots", 0, true}, {"-1G", 0, true},
	} {
		got, err := Parse(c.in, total)
		if (err != nil) != c.bad || (!c.bad && got != c.want) {
			t.Errorf("Parse(%q) = %d, %v; want %d, bad %v", c.in, got, err, c.want, c.bad)
		}
	}
	if _, err := Parse("50%", 0); err == nil {
		t.Error("a share with the memory unknown should be refused")
	}
}

func TestJobs(t *testing.T) {
	if got := Jobs(8, 3<<30, 1<<30); got != 3 {
		t.Errorf("Jobs = %d, want 3", got)
	}
	if got := Jobs(8, 100, 1<<30); got != 1 {
		t.Errorf("Jobs under one worker's share = %d, want 1", got)
	}
	if got := Jobs(2, 0, 1<<30); got != 2 {
		t.Errorf("Jobs with no limit = %d, want 2", got)
	}
}

// A worker always gets in when nothing is in flight, however big its need,
// and the next waits until the reservations leave room.
func TestRoom(t *testing.T) {
	b := &Budget{Limit: 1000, RSS: func() uint64 { return 0 }}
	ctx := context.Background()
	r1, ok := b.Room(ctx, 5000)
	if !ok {
		t.Fatal("first worker refused")
	}
	got := make(chan struct{})
	go func() {
		r2, _ := b.Room(ctx, 600)
		r2()
		close(got)
	}()
	select {
	case <-got:
		t.Fatal("second worker got in over the limit")
	case <-time.After(300 * time.Millisecond):
	}
	r1()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("second worker never got in after the first finished")
	}
	// Resident memory counts as well as reservations.
	b2 := &Budget{Limit: 1000, RSS: func() uint64 { return 900 }}
	r3, _ := b2.Room(ctx, 10)
	cctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, ok := b2.Room(cctx, 200); ok {
		t.Fatal("a worker got in with resident memory leaving no room")
	}
	r3()
	// So does what the rest of the Studio holds.
	studio := &atomic.Uint64{}
	studio.Store(1900)
	b3 := &Budget{Limit: 1000, RSS: func() uint64 { return 0 }, Whole: 2000, Studio: studio}
	r4, _ := b3.Room(ctx, 10)
	cctx2, cancel2 := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel2()
	if _, ok := b3.Room(cctx2, 200); ok {
		t.Fatal("a worker got in with the rest of the Studio leaving no room")
	}
	r4()
}

// Over the limit, an indexing program goes before work, work before a
// service; within a class the one growing goes first.
func TestPick(t *testing.T) {
	const mb = 1 << 20
	us := []unit{
		{PID: 1, Class: Service, RSS: 900 * mb},
		{PID: 2, Class: Work, RSS: 300 * mb},
		{PID: 3, Class: Index, RSS: 200 * mb},
		{PID: 4, Class: Index, RSS: 100 * mb, Grew: 50 * mb},
		{PID: 5, Class: Index, RSS: 10 * mb, Grew: 9 * mb},
	}
	if i := pick(us, 100*mb, 1600*mb, 1000*mb, false); i < 0 || us[i].PID != 4 {
		t.Fatalf("pick = %d, want the growing indexing program", i)
	}
	if i := pick(us, 100*mb, 900*mb, 1000*mb, false); i >= 0 {
		t.Fatalf("pick under the limit = %d, want none", i)
	}
	work := us[:2]
	if i := pick(work, 100*mb, 1300*mb, 1000*mb, false); i < 0 || work[i].PID != 2 {
		t.Fatalf("pick = %d, want the work before the service", i)
	}
	svc := us[:1]
	if i := pick(svc, 100*mb, 1000*mb+1, 1000*mb, false); i != 0 {
		t.Fatalf("pick = %d, want the service when nothing else is left", i)
	}
	// The server itself most of the Studio: stopping a service would not help.
	if i := pick(svc, 1200*mb, 2100*mb, 1000*mb, false); i >= 0 {
		t.Fatalf("pick = %d, want none with the server most of the Studio", i)
	}
	// The computer low, the Studio within its limit: work, never a service.
	if i := pick(us, 100*mb, 900*mb, 1000*mb, true); i < 0 || us[i].Class == Service {
		t.Fatalf("pick with the computer low = %d", i)
	}
	if i := pick(svc, 100*mb, 900*mb, 1000*mb, true); i >= 0 {
		t.Fatalf("pick with the computer low = %d, want no service", i)
	}
}

// A program's processes count toward the child of the server they descend
// from, and a stop is reported to the handle of that program alone.
func TestUnitsAndHandle(t *testing.T) {
	h := Track(Index)
	h.Started(10)
	below := []Proc{
		{PID: 10, PPID: 1, RSS: 5},
		{PID: 11, PPID: 10, RSS: 7},
		{PID: 12, PPID: 11, RSS: 11},
		{PID: 20, PPID: 1, RSS: 3},
	}
	us := units(1, below, nil)
	if len(us) != 2 || us[0].RSS != 23 || us[1].RSS != 3 || us[0].Procs[0].PID != 10 || us[0].Class != Index {
		t.Fatalf("units = %+v", us)
	}
	noteStop(Stop{PID: 10, At: time.Now()})
	if _, ok := h.Stopped(); !ok {
		t.Fatal("the handle did not learn of its stop")
	}
	time.Sleep(time.Millisecond)
	later := Track(Index)
	later.Started(10) // the same id, a later process
	if _, ok := later.Stopped(); ok {
		t.Fatal("a later process with the same id took an earlier stop")
	}
	forget(map[int]bool{}, time.Now())
}

// A Host (pw code's daemon) is a Service of itself; each program below it
// is Work of its own, and stopping the daemon stops them all.
func TestUnitsSplitHost(t *testing.T) {
	Mark(30, Host)
	defer forget(map[int]bool{}, time.Now().Add(time.Hour))
	below := []Proc{
		{PID: 30, PPID: 1, RSS: 5},
		{PID: 31, PPID: 30, RSS: 100},
		{PID: 32, PPID: 31, RSS: 50},
		{PID: 33, PPID: 30, RSS: 7},
	}
	us := units(1, below, nil)
	got := map[int]unit{}
	for _, u := range us {
		got[u.PID] = u
	}
	if d := got[30]; d.Class != Service || d.RSS != 5 || len(d.Also) != 3 {
		t.Fatalf("daemon = %+v", d)
	}
	if a := got[31]; a.Class != Work || a.RSS != 150 {
		t.Fatalf("agent = %+v", a)
	}
	if b := got[33]; b.Class != Work || b.RSS != 7 {
		t.Fatalf("second agent = %+v", b)
	}
}

// What a server that died left behind is governed as units of its own.
func TestUnitsRoots(t *testing.T) {
	below := []Proc{
		{PID: 10, PPID: 1, RSS: 5},
		{PID: 40, PPID: 1, RSS: 9},
		{PID: 41, PPID: 40, RSS: 1},
	}
	us := units(1000, below, map[int]bool{40: true})
	if len(us) != 1 || us[0].PID != 40 || us[0].RSS != 10 {
		t.Fatalf("units = %+v", us)
	}
}

// A mark made after a snapshot is not forgotten for the process missing
// from it: the snapshot could not have seen it.
func TestForgetKeepsNewMarks(t *testing.T) {
	since := time.Now()
	time.Sleep(time.Millisecond)
	Mark(50, Service)
	forget(map[int]bool{}, since)
	if c := classOf(Proc{PID: 50}); c != Service {
		t.Fatalf("class = %v, want the mark kept", c)
	}
	forget(map[int]bool{}, time.Now().Add(time.Second))
	if c := classOf(Proc{PID: 50}); c == Service {
		t.Fatal("a mark of a process gone before the snapshot stayed")
	}
}

// The app's setting wins over the deployment's, goes back to it when
// cleared, and is refused when the deployment locks the limit.
// The limits here stay under 2 GiB, which every machine the tests run on
// has: a limit above it would be held to it (applyLocked).
func TestSetAndLock(t *testing.T) {
	dir := t.TempDir()
	file := dir + "/memory-limit"
	t.Setenv(Env, "1536M")
	t.Setenv(envAtStart, "")
	t.Setenv(LockEnv, "")
	st.once = sync.Once{}
	Init(file)
	if l := Limit(); l != 1536<<20 || Current().Source != FromEnv {
		t.Fatalf("limit = %d from %s, want 1536M from the deployment", l, Current().Source)
	}
	var told uint64
	OnChange(func(l uint64) { told = l })
	if err := Set("1G"); err != nil {
		t.Fatal(err)
	}
	if Limit() != 1<<30 || Current().Source != FromApp || told != 1<<30 {
		t.Fatalf("after Set: %+v, told %d", Current(), told)
	}
	if os.Getenv(Env) != strconv.FormatUint(1<<30, 10) {
		t.Fatalf("programs started now would get %q", os.Getenv(Env))
	}
	// With the deployment's value it was set over.
	if b, _ := os.ReadFile(file); string(b) != "1G\n1536M\n" {
		t.Fatalf("kept %q", b)
	}
	if err := Set("100M"); err == nil {
		t.Fatal("a limit under the floor was taken")
	}
	if err := Set("lots"); err == nil {
		t.Fatal("a limit that cannot be read was taken")
	}
	if err := Set(""); err != nil || Limit() != 1536<<20 || Current().Source != FromEnv {
		t.Fatalf("cleared: %+v, %v", Current(), err)
	}
	t.Setenv(LockEnv, "1")
	Init(file)
	if err := Set("1G"); err == nil {
		t.Fatal("a locked limit was changed")
	}
	st.hooks = nil
}

// Work Run starts takes turns while the Studio has room for one at a time,
// and is answered Busy once the wait for room runs out.
func TestRunTakesTurns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	// A stop line of 112.5 MiB.
	t.Setenv(Env, "120M")
	Init("")
	t.Cleanup(func() { Init("") })
	publish(Usage{Studio: 30 << 20, At: time.Now()})
	old := workWait
	t.Cleanup(func() { workWait = old })

	// 30 MiB held, 64 MiB each: one fits, the second waits for it.
	start := time.Now()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Run(exec.Command("sh", "-c", "sleep 0.4"))
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	}
	if d := time.Since(start); d < 800*time.Millisecond {
		t.Fatalf("both ran at once: %v", d)
	}

	// The wait runs out while one is in flight.
	workWait = 200 * time.Millisecond
	done := make(chan error, 1)
	go func() { done <- Run(exec.Command("sh", "-c", "sleep 0.6")) }()
	time.Sleep(100 * time.Millisecond)
	var busy *BusyError
	if err := Run(exec.Command("true")); !errors.As(err, &busy) {
		t.Fatalf("second while full: %v, want Busy", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("first: %v", err)
	}

	// At the limit with nothing in flight, a run waits for the measure to
	// fall instead of refusing at once.
	workWait = 2 * time.Second
	publish(Usage{Studio: 95 << 20, At: time.Now()})
	go func() {
		time.Sleep(300 * time.Millisecond)
		publish(Usage{Studio: 30 << 20, At: time.Now()})
	}()
	if err := Run(exec.Command("true")); err != nil {
		t.Fatalf("after the measure fell: %v", err)
	}

	// A program that would not fit does not start, even alone.
	workWait = 200 * time.Millisecond
	publish(Usage{Studio: 50 << 20, At: time.Now()})
	if err := Run(exec.Command("true")); !errors.As(err, &busy) {
		t.Fatalf("50 MiB held, 64 MiB more under 112.5: %v, want Busy", err)
	}
}

// A limit saved in the app holds until the deployment sets another.
func TestDeploymentWinsWhenItChanges(t *testing.T) {
	file := t.TempDir() + "/memory-limit"
	t.Setenv(envAtStart, "")
	t.Setenv(LockEnv, "")
	t.Cleanup(func() { st.hooks = nil; Init("") })
	os.WriteFile(file, []byte("1G\n1536M\n"), 0o600)
	t.Setenv(Env, "1536M")
	Init(file)
	if Limit() != 1<<30 || Current().Source != FromApp {
		t.Fatalf("same deployment: %+v", Current())
	}
	t.Setenv(Env, "1792M")
	Init(file)
	if Limit() != 1792<<20 || Current().Source != FromEnv {
		t.Fatalf("new deployment: %+v", Current())
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the app's value stayed: %v", err)
	}
}

// Work waiting for room indexing holds asks for it (Wanted), and gets it
// once indexing gives it back; RoomForIndex counts indexing's own as room.
func TestAdmitWantsIndexingsRoom(t *testing.T) {
	t.Setenv(Env, "128M") // stop line 120 MiB
	Init("")
	t.Cleanup(func() { Init("") })
	old := workWait
	workWait = 3 * time.Second
	t.Cleanup(func() { workWait = old })
	publish(Usage{Studio: 90 << 20, ByClass: map[string]uint64{"indexing": 60 << 20}, At: time.Now()})
	if r := RoomForIndex(); r != 90<<20 {
		t.Fatalf("room for indexing %d MiB, want 90", r>>20)
	}
	got := make(chan bool, 1)
	go func() {
		release, ok := Admit(40 << 20)
		release()
		got <- ok
	}()
	deadline := time.Now().Add(time.Second)
	for Wanted() != 40<<20 {
		if time.Now().After(deadline) {
			t.Fatalf("wanted %d", Wanted())
		}
		time.Sleep(20 * time.Millisecond)
	}
	publish(Usage{Studio: 30 << 20, At: time.Now()})
	if !<-got {
		t.Fatal("not admitted once indexing gave its room back")
	}
	if Wanted() != 0 {
		t.Fatalf("still wanted %d", Wanted())
	}
	// Work that would not fit even with indexing stopped asks nothing.
	publish(Usage{Studio: 110 << 20, ByClass: map[string]uint64{"indexing": 10 << 20}, At: time.Now()})
	workWait = 300 * time.Millisecond
	go func() { release, ok := Admit(40 << 20); release(); got <- ok }()
	time.Sleep(100 * time.Millisecond)
	if Wanted() != 0 {
		t.Fatalf("wanted %d for work indexing cannot make room for", Wanted())
	}
	if <-got {
		t.Fatal("admitted past the stop line")
	}
}

// A class in the environment is the process's it was given to, not its
// children's, even once that process has ended.
func TestTagOwner(t *testing.T) {
	t.Cleanup(func() {
		forget(map[int]bool{}, time.Now().Add(time.Hour))
		reg.Lock()
		clear(reg.owner)
		clear(reg.seen)
		clear(reg.prepared)
		reg.Unlock()
	})
	classes := func(ps ...Proc) map[int]Class {
		got := map[int]Class{}
		for _, u := range units(1, ps, nil) {
			got[u.PID] = u.Class
		}
		return got
	}
	// Left by a server that died: the first started of those running the
	// program is it, not an older program that carries its tag.
	reg.Lock()
	reg.env[procKey{50, 100}] = "service:9.1.1:bridge"
	reg.env[procKey{51, 95}] = "service:9.1.1:bridge"  // a wrapper's child, started first
	reg.env[procKey{52, 105}] = "service:9.1.1:bridge" // a build it left running
	reg.cmd[procKey{50, 100}] = []string{"/opt/bridge"}
	reg.cmd[procKey{51, 95}] = []string{"sh"}
	reg.cmd[procKey{52, 105}] = []string{"make"}
	reg.Unlock()
	svc, wrap, build := Proc{PID: 50, PPID: 1, Start: 100}, Proc{PID: 51, PPID: 1, Start: 95}, Proc{PID: 52, PPID: 1, Start: 105}
	if got := classes(wrap, build, svc); got[50] != Service || got[51] != Work || got[52] != Work {
		t.Fatalf("leftovers %v", got)
	}
	// The service ended: what it left is still not it.
	if got := classes(build); got[52] != Work {
		t.Fatalf("after the service ended: %v", got)
	}
	// This server's own: the process it marked, not a fork of the same
	// program (a daemon it forked off); before the mark, the program.
	tag := ownID() + ".7"
	reg.Lock()
	reg.env[procKey{70, 200}] = "service:" + tag + ":node"
	reg.env[procKey{71, 210}] = "service:" + tag + ":node"
	reg.cmd[procKey{70, 200}] = []string{"node"}
	reg.cmd[procKey{71, 210}] = []string{"node"}
	reg.prepared[tag] = time.Now()
	reg.Unlock()
	node, fork := Proc{PID: 70, PPID: 1, Start: 200}, Proc{PID: 71, PPID: 1, Start: 210}
	if got := classes(node); got[70] != Service {
		t.Fatalf("before its mark: %v", got)
	}
	reg.Lock()
	reg.owner[tag] = procKey{71, 210}
	reg.Unlock()
	if got := classes(node, fork); got[71] != Service || got[70] != Work {
		t.Fatalf("marked: %v", got)
	}
}

// pw code's daemon a service started is a unit of its own, with its
// programs each a unit of Work, and the service's group is not stopped as
// a group.
func TestUnitsHostBelowService(t *testing.T) {
	t.Cleanup(func() { forget(map[int]bool{}, time.Now().Add(time.Hour)) })
	Mark(60, Service)
	reg.Lock()
	reg.cmd[procKey{61, 0}] = []string{"/usr/bin/pw", "code", "daemon"}
	reg.cmd[procKey{60, 0}] = []string{"bridge"}
	reg.cmd[procKey{62, 0}] = []string{"make"}
	reg.cmd[procKey{63, 0}] = []string{"helper"}
	reg.Unlock()
	below := []Proc{
		{PID: 60, PPID: 1, PGID: 60, RSS: 10},
		{PID: 61, PPID: 60, PGID: 60, RSS: 20},
		{PID: 62, PPID: 61, PGID: 60, RSS: 300},
		{PID: 63, PPID: 60, PGID: 60, RSS: 5},
	}
	got := map[int]unit{}
	for _, u := range units(1, below, nil) {
		got[u.PID] = u
	}
	if b := got[60]; b.Class != Service || b.RSS != 15 || !b.GroupShared {
		t.Fatalf("bridge = %+v", b)
	}
	if d := got[61]; d.Class != Service || d.RSS != 20 {
		t.Fatalf("daemon = %+v", d)
	}
	if w := got[62]; w.Class != Work || w.RSS != 300 {
		t.Fatalf("agent's build = %+v", w)
	}
}

// piko's daemon is known by its command line, started as pw piko or as pw
// code, and as a running one writes its own, in one argument.
func TestIsHost(t *testing.T) {
	t.Cleanup(func() { forget(map[int]bool{}, time.Now().Add(time.Hour)) })
	for i, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"/usr/bin/pw", "code", "daemon", "run"}, true},
		{[]string{"/usr/bin/pw", "piko", "daemon", "run", "--context", "mine"}, true},
		{[]string{"pw", "--context", "mine", "piko", "daemon", "run"}, true},
		{[]string{"/home/x/.local/bin/pw code[v8.3.0] daemon run --context mine"}, true},
		{[]string{"pw piko[v8.4.0] daemon run"}, true},
		{[]string{`C:\Program Files\pw\pw.exe`, "piko", "daemon", "run"}, true},
		{[]string{"/usr/bin/pw", "piko", "-r", "s1"}, false},
		{[]string{"/usr/bin/pw", "ssh", "box", "pikocam daemon"}, false},
		{[]string{"/usr/bin/vim", "pw piko daemon.md"}, false},
		{[]string{"dockerd", "code", "daemon"}, false},
		{nil, false},
	} {
		p := Proc{PID: 9000 + i}
		reg.Lock()
		reg.cmd[procKey{p.PID, 0}] = c.args
		reg.Unlock()
		if got := isHost(p); got != c.want {
			t.Errorf("%q: %v", c.args, got)
		}
	}
}

// A reservation counts until a measure taken settle after it was let in,
// which holds the program's own memory.
func TestReservationsSettle(t *testing.T) {
	t.Setenv(Env, "128M") // stop line 120 MiB
	Init("")
	t.Cleanup(func() { Init("") })
	old := settle
	settle = 200 * time.Millisecond
	t.Cleanup(func() { settle = old })
	publish(Usage{Studio: 20 << 20, At: time.Now()})
	r1, ok := Admit(64 << 20)
	if !ok {
		t.Fatal("first not let in")
	}
	defer r1()
	if r := RoomForIndex(); r != 36<<20 {
		t.Fatalf("room with the reservation %d MiB, want 36", r>>20)
	}
	time.Sleep(250 * time.Millisecond)
	// Measured now, with the render's 30 MiB in it: counted once.
	publish(Usage{Studio: 50 << 20, At: time.Now()})
	if r := RoomForIndex(); r != 70<<20 {
		t.Fatalf("room once measured %d MiB, want 70", r>>20)
	}
}

// The floor leaves an indexing pass its room beside the server and its
// services.
func TestFloorFitsIndexing(t *testing.T) {
	publish(Usage{Studio: 900 << 20, Server: 300 << 20, ByClass: map[string]uint64{"service": 200 << 20, "work": 400 << 20}, At: time.Now()})
	f := Floor()
	if StopLine(f) < 300<<20+200<<20+IndexNeed {
		t.Fatalf("floor %d MiB leaves indexing too little", f>>20)
	}
	publish(Usage{Server: 40 << 20, At: time.Now()})
	if Floor() != 512<<20 {
		t.Fatalf("small server: %d MiB", Floor()>>20)
	}
}

// A stop is the stopped pass's to answer for only when what lasts beside
// it, without work of the moment, took the Studio over its line.
func TestStopPassing(t *testing.T) {
	const l = 600 << 20 // stop line 562.5 MiB
	cases := []struct {
		s    Stop
		want bool
	}{
		{Stop{Cause: CauseRoom, Total: 300 << 20, Limit: l}, true},
		{Stop{Cause: CauseComputer, Total: 300 << 20, Limit: l}, true},
		// Pages held 150 MiB of 570: without them, under the line.
		{Stop{Cause: CauseLimit, Total: 570 << 20, Work: 150 << 20, RSS: 390 << 20, Limit: l}, true},
		// The pass and the server alone are over it.
		{Stop{Cause: CauseLimit, Total: 600 << 20, Work: 10 << 20, RSS: 520 << 20, Limit: l}, false},
	}
	for i, c := range cases {
		if got := c.s.Passing(); got != c.want {
			t.Errorf("%d: %+v passing %v, want %v", i, c.s, got, c.want)
		}
	}
}

// A limit above what the computer leaves the Studio is refused in the app
// and held to that from the deployment.
func TestAboveTotal(t *testing.T) {
	total := Total()
	if total == 0 {
		t.Skip("this computer's memory is not known here")
	}
	t.Setenv(envAtStart, "")
	t.Setenv(LockEnv, "")
	t.Setenv(Env, strconv.FormatUint(total*2, 10))
	t.Cleanup(func() { st.hooks = nil; Init("") })
	Init("")
	if Limit() != total {
		t.Fatalf("deployment's %d held to %d, want %d", total*2, Limit(), total)
	}
	if err := Set(strconv.FormatUint(total+1<<30, 10)); err == nil {
		t.Fatal("a limit above the computer's memory was taken")
	}
}

// Work the limit held back or stopped is a memory error, wrapped or not.
func TestIsMemory(t *testing.T) {
	if !IsMemory(&BusyError{}) || !IsMemory(fmt.Errorf("mesh: %w", &StoppedError{})) || IsMemory(errors.New("other")) {
		t.Fatal("IsMemory")
	}
}
