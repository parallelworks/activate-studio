//go:build !windows

package pikoinstall

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// gatedBed is a bed whose pw, as the stand-in, holds a command naming the
// gate file's word while that file is there, touching "entered" first.
func gatedBed(t *testing.T) (b *endpointBed, bin string) {
	t.Helper()
	bin = t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "stand"), []byte(standPW), 0o755); err != nil {
		t.Fatal(err)
	}
	pw := filepath.Join(bin, "pw")
	if err := os.WriteFile(pw, []byte("#!/bin/sh\nd=$(dirname \"$0\")\nif [ -e \"$d/gate\" ]; then case \"$*\" in *$(cat \"$d/gate\")*) touch \"$d/entered\"; while [ -e \"$d/gate\" ]; do sleep 0.05; done;; esac; fi\nexec \"$d/stand\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	b = newEndpointBed(t, pw)
	b.ran = filepath.Join(bin, "ran")
	keyWay(b, "keychain")
	t.Cleanup(func() { os.Remove(filepath.Join(bin, "gate")); b.m.Settled(15 * time.Second) })
	return b, bin
}

// gate holds piko's next command with word in it until soon is called
// and 700ms have gone by: opened from its own goroutine, so a note that
// waits for the held command (as it did under listMu) does not keep it
// shut, and a note that waits for none is made while it is held.
func gate(t *testing.T, bin, word string) (soon func()) {
	t.Helper()
	g := filepath.Join(bin, "gate")
	if err := os.WriteFile(g, []byte(word), 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		go func() { time.Sleep(700 * time.Millisecond); os.Remove(g) }()
	}
}

func entered(t *testing.T, bin string) {
	t.Helper()
	p := filepath.Join(bin, "entered")
	for i := 0; i < 400; i++ {
		if _, err := os.Stat(p); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("piko's command did not run")
}

// movedLab is lab at a new address: a change that makes piko's entry again.
func movedLab() *StudioEndpoint { c := lab; c.URL = "https://lab.example.org/v2"; return &c }

// The person changes the endpoint's address, then removes the endpoint
// while piko is at the change (in its remove, or its add): the removal is
// done once the change ends.
func TestARemovalMadeWhileTheEntryIsMadeAgainIsNotLost(t *testing.T) {
	skipWindows(t)
	for _, at := range []string{"remove", "add"} {
		t.Run(at, func(t *testing.T) {
			b, bin := gatedBed(t)
			if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
				t.Fatal(err)
			}
			open := gate(t, bin, at)
			b.m.FollowLater(movedLab)
			entered(t, bin)
			open()
			b.m.RemoveHandedLater()
			if !b.m.Settled(15 * time.Second) {
				t.Fatal("the changes did not settle")
			}
			if n := b.m.Handed(); n != "" {
				t.Errorf("piko still has %q after the removal; receipt %+v; error %q", n, b.m.readHanded()[n], b.m.FollowError())
			}
		})
	}
}

// A key saved while piko is at an address change, and the Studio stopped
// before the save's own change ran: the note is there after the change.
func TestANoteMadeWhileTheEntryIsMadeAgainIsNotLost(t *testing.T) {
	skipWindows(t)
	for _, at := range []string{"remove", "add"} {
		t.Run(at, func(t *testing.T) {
			b, bin := gatedBed(t)
			if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
				t.Fatal(err)
			}
			open := gate(t, bin, at)
			b.m.FollowLater(movedLab)
			entered(t, bin)
			open()
			b.m.notePending()
			if !b.m.Settled(15 * time.Second) {
				t.Fatal("the change did not settle")
			}
			n := b.m.Handed()
			if h := b.m.readHanded()[n]; n == "" || h.URL != movedLab().URL || !h.Pending {
				t.Errorf("the save's note is lost: %q %+v %s", n, h, b.m.FollowError())
			}
		})
	}
}

// A removal, or a save, made while piko's entry is made the first time
// (the first hand-over, in piko's add): it is there in the entry made.
func TestAWishMadeDuringTheFirstHandOverIsNotLost(t *testing.T) {
	skipWindows(t)
	for _, wish := range []string{"removal", "save"} {
		t.Run(wish, func(t *testing.T) {
			b, bin := gatedBed(t)
			open := gate(t, bin, "add")
			handed := make(chan error, 1)
			go func() { _, err := b.m.Hand(context.Background(), lab, ""); handed <- err }()
			entered(t, bin)
			open()
			if wish == "removal" {
				b.m.RemoveHandedLater()
			} else {
				b.m.notePending()
			}
			if err := <-handed; err != nil {
				t.Fatal(err)
			}
			if !b.m.Settled(15 * time.Second) {
				t.Fatal("the changes did not settle")
			}
			if wish == "removal" {
				if n := b.m.Handed(); n != "" {
					t.Errorf("piko still has %q after the removal; receipt %+v; error %q", n, b.m.readHanded()[n], b.m.FollowError())
				}
				return
			}
			if n := b.m.Handed(); !b.m.readHanded()[n].Pending {
				t.Errorf("the save's note is lost: %q %+v", n, b.m.readHanded()[n])
			}
		})
	}
}

// A removal noted while piko is at an address change, and the Studio
// stopped after the change and before the removal ran: the next start
// takes piko's entry away (RemoveNoted).
func TestARemovalNotedBeforeAStopIsDoneAtTheNextStart(t *testing.T) {
	skipWindows(t)
	b, bin := gatedBed(t)
	if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
		t.Fatal(err)
	}
	// The worker's second change, the removal, is held at its start: the
	// Studio stops there.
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
	open := gate(t, bin, "add")
	b.m.FollowLater(movedLab)
	entered(t, bin)
	open()
	b.m.RemoveHandedLater()
	select {
	case <-second:
	case <-time.After(15 * time.Second):
		t.Fatal("the removal did not start")
	}
	if n := b.m.Handed(); n == "" || !b.m.readHanded()[n].Remove {
		t.Fatalf("the removal is not noted after the change: %q %+v", n, b.m.readHanded()[n])
	}

	next := b.restarted(movedLab())
	next.RemoveNoted()
	if !next.Settled(15 * time.Second) {
		t.Fatal("the start's removal did not settle")
	}
	if n := next.Handed(); n != "" {
		t.Errorf("piko still has %q after the start; error %q", n, next.FollowError())
	}
	close(release)
	if !b.m.Settled(15 * time.Second) {
		t.Fatal("the held removal did not settle")
	}
}

// An entry gone from piko's list (removed in a terminal, or no list at
// all) is not the Studio's to follow any more: nothing is done, the change
// does not fail, and the save's note stays with the receipt's row of it.
// Taken away between the change's first read of the list and a second
// one, it does not panic either: the entry and its row are one read.
func TestAChangeOfAnEntryGoneFromPikoDoesNothing(t *testing.T) {
	skipWindows(t)
	gone := map[string]func(list string) error{
		"removed in a terminal": func(list string) error {
			d, err := os.ReadFile(list)
			if err != nil {
				return err
			}
			var all map[string]json.RawMessage
			if err := json.Unmarshal(d, &all); err != nil {
				return err
			}
			delete(all, "lab")
			d, _ = json.Marshal(all)
			return os.WriteFile(list, d, 0o600)
		},
		"no list": os.Remove,
	}
	for what, take := range gone {
		for _, when := range []string{"before", "between its reads"} {
			t.Run(what+", "+when, func(t *testing.T) {
				b := newEndpointBed(t, "")
				keyWay(b, "file")
				if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
					t.Fatal(err)
				}
				list := b.m.ListFile()
				b.m.notePending()
				if when == "before" {
					if err := take(list); err != nil {
						t.Fatal(err)
					}
				} else {
					// At the second read of piko's list after the change
					// began: the first found the entry.
					base, n := b.m.Getenv, 0
					b.m.Getenv = func(k string) string {
						if k == "XDG_CONFIG_HOME" {
							if n++; n == 2 {
								if err := take(list); err != nil {
									t.Error(err)
								}
							}
						}
						return base(k)
					}
				}
				newKey := lab
				newKey.Token = "tok-new"
				err := func() (err error) {
					defer func() {
						if r := recover(); r != nil {
							err = fmt.Errorf("the change panicked: %v", r)
						}
					}()
					return b.m.followReading(context.Background(), reading{e: &newKey, since: b.m.pendingSince()})
				}()
				if err != nil {
					t.Fatal(err)
				}
				if when != "before" {
					// One read of the list now: the entry was there for
					// all of the change, which went on without a panic.
					return
				}
				h := b.m.readHanded()["lab"]
				if !h.Pending {
					t.Errorf("the note went with nothing given: %+v", h)
				}
				if tok, _ := os.ReadFile(h.File); strings.Contains(string(tok), "tok-new") {
					t.Error("the key of an entry gone from piko was written")
				}
			})
		}
	}
}
