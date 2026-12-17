package memlimit

import (
	"context"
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
	us := units(1, below)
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
	forget(map[int]bool{})
}
