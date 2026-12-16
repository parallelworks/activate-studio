package memlimit

import (
	"context"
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
	b3 := &Budget{Limit: 1000, RSS: func() uint64 { return 0 }, Whole: 2000, WholeRSS: func() uint64 { return 1900 }}
	r4, _ := b3.Room(ctx, 10)
	cctx2, cancel2 := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel2()
	if _, ok := b3.Room(cctx2, 200); ok {
		t.Fatal("a worker got in with the rest of the Studio leaving no room")
	}
	r4()
}
