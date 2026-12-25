//go:build !windows

package pikoinstall

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A save in Settings, Accounts notes its change for piko's entry without
// waiting for a piko command that another change is running: the note is
// the receipt's alone. And the end of that older change does not take the
// newer one's note away; the newer change's own end does.
func TestASaveNotesItsChangeWithoutWaitingForPiko(t *testing.T) {
	skipWindows(t)
	bin := t.TempDir()
	stand := filepath.Join(bin, "stand")
	if err := os.WriteFile(stand, []byte(standPW), 0o755); err != nil {
		t.Fatal(err)
	}
	// pw, as the stand-in, held while the gate file is there: a command
	// that takes its time, as piko's Keychain write may.
	gate, entered := filepath.Join(bin, "gate"), filepath.Join(bin, "entered")
	pw := filepath.Join(bin, "pw")
	if err := os.WriteFile(pw, []byte("#!/bin/sh\nd=$(dirname \"$0\")\nif [ -e \"$d/gate\" ]; then touch \"$d/entered\"; while [ -e \"$d/gate\" ]; do sleep 0.05; done; fi\nexec \"$d/stand\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b := newEndpointBed(t, pw)
	b.ran = filepath.Join(bin, "ran")
	keyWay(b, "keychain")
	if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
		t.Fatal(err)
	}
	saved := func(tok string) func() *StudioEndpoint {
		return func() *StudioEndpoint { c := lab; c.Token = tok; return &c }
	}

	// The worker's second change is held at its start, to look between the
	// two changes' ends.
	var calls int
	var mu sync.Mutex
	second, release := make(chan struct{}), make(chan struct{})
	holdFollow = func() {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 2 {
			close(second)
			<-release
		}
	}
	t.Cleanup(func() { holdFollow = nil })

	// The first save's change runs piko's command, held.
	os.WriteFile(gate, nil, 0o600)
	b.m.FollowLater(saved("tok-first"))
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(entered); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(entered); err != nil {
		t.Fatal("the first change did not run piko's command")
	}

	// The second save, meanwhile: it returns at once, noted.
	done := make(chan struct{})
	go func() { b.m.FollowLater(saved("tok-second")); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("the save waited for piko's command of the change before it")
	}
	if !b.m.readHanded()["lab"].Pending {
		t.Error("the second save's change is not noted")
	}

	// The first change ends: the second's note stays.
	os.Remove(gate)
	<-done
	select {
	case <-second:
	case <-time.After(10 * time.Second):
		t.Fatal("the second change did not start")
	}
	if !b.m.readHanded()["lab"].Pending {
		t.Error("the end of the older change took the newer change's note away")
	}

	// The second change ends: the note goes, and piko has its key.
	close(release)
	if !b.m.Settled(10 * time.Second) {
		t.Fatal("the changes did not settle")
	}
	if b.m.readHanded()["lab"].Pending {
		t.Errorf("the note stays after its change: %s", b.m.FollowError())
	}
	if tok := b.heldToken(t, "lab"); tok != "tok-second" {
		t.Errorf("piko holds %q", tok)
	}
}

// A change that read the Studio's endpoint before a save was noted does
// not take that save's note away when it ends: the save is still to reach
// piko. With the Studio stopped before the save's own change ran, the next
// start gives it.
func TestANoteStaysWhereTheChangeReadTheEndpointBeforeIt(t *testing.T) {
	skipWindows(t)
	for _, way := range []string{"file", "keychain"} {
		t.Run(way, func(t *testing.T) {
			b := newEndpointBed(t, "")
			keyWay(b, way)
			if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			now := lab
			now.Token = "tok-first"
			get := func() *StudioEndpoint { mu.Lock(); defer mu.Unlock(); c := now; return &c }

			// The first save's change, held between its read of the
			// endpoint and piko's entry.
			read, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			heldRead = func() { once.Do(func() { close(read); <-release }) }
			t.Cleanup(func() { heldRead = nil })
			b.m.FollowLater(get)
			select {
			case <-read:
			case <-time.After(10 * time.Second):
				t.Fatal("the first change did not read the endpoint")
			}

			// A second save, there: saved and noted. The Studio stops
			// before its own change runs.
			mu.Lock()
			now.Token = "tok-second"
			mu.Unlock()
			b.m.notePending()

			// The first change ends with what it read.
			close(release)
			if !b.m.Settled(10 * time.Second) {
				t.Fatal("the first change did not end")
			}
			if tok := b.heldToken(t, "lab"); tok != "tok-first" {
				t.Fatalf("piko holds %q: %s", tok, b.m.FollowError())
			}
			if !b.m.readHanded()["lab"].Pending {
				t.Fatal("a change that read the endpoint before the save took the save's note away")
			}

			// The next start gives the second save once.
			next := b.restarted(get())
			next.FollowAtStart(next.StudioEndpoint)
			if !next.Settled(10 * time.Second) {
				t.Fatal("the start's change did not end")
			}
			if tok := b.heldToken(t, "lab"); tok != "tok-second" {
				t.Errorf("after the start piko holds %q: %s", tok, next.FollowError())
			}
			if next.readHanded()["lab"].Pending {
				t.Error("the note stays after the start gave its change")
			}
		})
	}
}
