package extdb

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Two loads in one process draw tokens of their own even on a clock
// coarser than the time between them (100 ns steps on some virtual
// machines, coarser on Windows).
func TestLoadTokensDifferOnACoarseClock(t *testing.T) {
	defer func(f func() time.Time) { loadClock = f }(loadClock)
	at := time.Unix(1_800_000_000, 0)
	loadClock = func() time.Time { return at }
	if a, b := newLoadToken(), newLoadToken(); a == b {
		t.Fatalf("both loads drew %s", a)
	}
}

// Two loads into one tree at once, on such a clock, keep every record and
// fail neither: the database is never found locked, no record is lost,
// and no new db is taken from under the other.
func TestLoadSpreadTwoAtOnceOnACoarseClock(t *testing.T) {
	defer func(f func() time.Time) { loadClock = f }(loadClock)
	at := time.Unix(1_800_000_000, 0)
	loadClock = func() time.Time { return at }
	for round := range 4 {
		a, b := map[Key]string{}, map[Key]string{}
		for i := uint64(0); i < 60; i++ {
			a[Key{Inode: 3_000_000 + i, Mtime: 10, ExtraInfo: "fs1"}] = fmt.Sprintf("heron %d", i)
			b[Key{Inode: 4_000_000 + i, Mtime: 20, ExtraInfo: "fs1"}] = fmt.Sprintf("kestrel %d", i)
		}
		arts := []string{artifactWith(t, a), artifactWith(t, b)}
		s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
		errs := make(chan error, 2)
		for _, art := range arts {
			go func() {
				_, err := LoadSpread(s, art)
				errs <- err
			}()
		}
		for range arts {
			if err := <-errs; err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		for i := uint64(0); i < 60; i++ {
			for _, ino := range []uint64{3_000_000 + i, 4_000_000 + i} {
				if n := inSpread(t, s, ino); n != 1 {
					t.Fatalf("round %d: %d: %d records", round, ino, n)
				}
			}
		}
		if left := leftIn(t, s.Top); len(left) != 0 {
			t.Errorf("round %d: left in the spread tree: %v", round, left)
		}
	}
}
