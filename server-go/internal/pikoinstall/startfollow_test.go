//go:build !windows

package pikoinstall

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// restarted is the bed's Studio started again, its endpoint now e: what it
// handed piko is on disk, and the sums kept in memory are gone.
func (b *endpointBed) restarted(e *StudioEndpoint) *Module {
	return &Module{Home: b.m.Home, Base: b.m.Base, Getenv: b.m.Getenv, FindPW: b.m.FindPW, keychainHere: b.m.keychainHere,
		StudioEndpoint: func() *StudioEndpoint {
			if e == nil {
				return nil
			}
			c := *e
			return &c
		}}
}

// keyWay sets where piko keeps the key: a file, or the Keychain (every
// Mac), where each key given is a piko command.
func keyWay(b *endpointBed, way string) {
	if way == "keychain" {
		b.m.keychainHere = true
		b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "")
		return
	}
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
}

// ranSince is the piko commands run after the first n.
func (b *endpointBed) ranSince(n int) []string {
	d, _ := os.ReadFile(b.ran)
	lines := strings.Split(strings.TrimSpace(string(d)), "\n")
	if len(d) == 0 || len(lines) <= n {
		return nil
	}
	return lines[n:]
}

func (b *endpointBed) ranCount() int { return len(b.ranSince(0)) }

// written is every file the Studio keeps for piko and piko's list, with
// its time and contents: what a start that writes nothing leaves the same.
func (b *endpointBed) written(t *testing.T) string {
	t.Helper()
	var out strings.Builder
	for _, root := range []string{b.m.pikoDir(), b.m.ListFile()} {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			fi, _ := d.Info()
			body, _ := os.ReadFile(p)
			fmt.Fprintf(&out, "%s %d %s\n%s\n", p, fi.Size(), fi.ModTime().Format(time.RFC3339Nano), body)
			return nil
		})
	}
	return out.String()
}

// A key the Studio does not keep on disk is not there after a restart:
// the Studio's endpoint has its address and no key. piko's entry keeps
// the key it holds, which works; the start runs no piko command.
func TestAKeyNotKeptOnDiskStaysWithPikoAfterARestart(t *testing.T) {
	skipWindows(t)
	for _, way := range []string{"file", "keychain"} {
		t.Run(way, func(t *testing.T) {
			b := newEndpointBed(t, "")
			keyWay(b, way)
			if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
				t.Fatal(err)
			}
			n := b.ranCount()
			unkept := lab
			unkept.Token, unkept.Kept = "", false
			next := b.restarted(&unkept)
			next.FollowAtStart(next.StudioEndpoint)
			if !next.Settled(10 * time.Second) {
				t.Fatal("the start did not settle")
			}
			if ran := b.ranSince(n); len(ran) != 0 {
				t.Errorf("the start ran %q", ran)
			}
			if _, ok := b.list(t)["lab"]; !ok {
				t.Fatalf("piko's entry is gone: %v", b.list(t))
			}
			if tok := b.heldToken(t, "lab"); tok != "tok-secret-1" {
				t.Errorf("piko's entry holds %q, not the key that works", tok)
			}
		})
	}
}

// A start with no change noted as pending runs no piko command and writes
// nothing, where piko keeps the key in a file and in the Keychain; and an
// unknown key is not an older one, so a key refused right after the start
// is put right in Settings, Accounts.
func TestAStartWithNothingPendingLeavesPikoAsItIs(t *testing.T) {
	skipWindows(t)
	for _, way := range []string{"file", "keychain"} {
		t.Run(way, func(t *testing.T) {
			b := newEndpointBed(t, "")
			keyWay(b, way)
			if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
				t.Fatal(err)
			}
			if b.m.readHanded()["lab"].Pending {
				t.Fatal("a hand-over left a change pending")
			}
			saved := lab
			saved.Token = "tok-other"
			for _, e := range []StudioEndpoint{lab, saved} {
				n, before := b.ranCount(), b.written(t)
				time.Sleep(20 * time.Millisecond) // a write would show in the times
				next := b.restarted(&e)
				next.FollowAtStart(next.StudioEndpoint)
				if !next.Settled(10 * time.Second) {
					t.Fatal("the start did not settle")
				}
				if ran := b.ranSince(n); len(ran) != 0 {
					t.Errorf("%s: the start ran %d piko commands: %q", e.Token, len(ran), ran)
				}
				if after := b.written(t); after != before {
					t.Errorf("%s: the start wrote:\n%s\nwas:\n%s", e.Token, after, before)
				}
				if next.OlderKey("lab") {
					t.Errorf("%s: an unknown key read as older after a start", e.Token)
				}
			}
		})
	}
}

// A save's change is noted as pending while it waits, and the note goes
// when piko's entry holds it. Noted when the Studio stops, the next start
// gives the key once; until then the key piko holds is the older one.
// Where the Studio cannot read its endpoint at that start, or has no key
// where piko's entry has one, the entry is left as it is and the note
// kept for a later start.
func TestAStartGivesAPendingChangeOnce(t *testing.T) {
	skipWindows(t)
	for _, way := range []string{"file", "keychain"} {
		t.Run(way, func(t *testing.T) {
			b := newEndpointBed(t, "")
			keyWay(b, way)
			if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
				t.Fatal(err)
			}
			b.m.StudioEndpoint = func() *StudioEndpoint { c := lab; return &c }

			// The save's change, held at its start: noted, and older.
			saved := lab
			saved.Token = "tok-saved"
			b.m.StudioEndpoint = func() *StudioEndpoint { c := saved; return &c }
			release := hold(t)
			b.m.FollowLater(b.m.StudioEndpoint)
			if !b.m.readHanded()["lab"].Pending || !b.m.OlderKey("lab") {
				t.Fatalf("a save's change waiting is not noted: %+v", b.m.readHanded()["lab"])
			}
			release()
			if !b.m.Settled(10*time.Second) || b.m.readHanded()["lab"].Pending || b.m.OlderKey("lab") {
				t.Fatalf("the note stays after the change: %+v %s", b.m.readHanded()["lab"], b.m.FollowError())
			}
			if tok := b.heldToken(t, "lab"); tok != "tok-saved" {
				t.Fatalf("token %q", tok)
			}

			// Another save noted, and the Studio stopped before it ran.
			later := lab
			later.Token = "tok-later"
			b.m.notePending(true)

			// A start that cannot read the endpoint, or has no key: left as
			// it is, the note kept.
			unkept := later
			unkept.Token = ""
			for _, e := range []*StudioEndpoint{nil, &unkept} {
				n := b.ranCount()
				next := b.restarted(e)
				next.FollowAtStart(next.StudioEndpoint)
				if !next.Settled(10 * time.Second) {
					t.Fatal("the start did not settle")
				}
				if ran := b.ranSince(n); len(ran) != 0 {
					t.Errorf("a start that cannot give the key ran %q", ran)
				}
				if tok := b.heldToken(t, "lab"); tok != "tok-saved" {
					t.Errorf("piko's entry holds %q", tok)
				}
				if !b.m.readHanded()["lab"].Pending {
					t.Fatal("the note went with nothing given")
				}
			}

			// A start that reads it gives it, once.
			n := b.ranCount()
			next := b.restarted(&later)
			if !next.OlderKey("lab") {
				t.Error("a noted change not older after a start")
			}
			next.FollowAtStart(next.StudioEndpoint)
			if !next.Settled(10 * time.Second) {
				t.Fatal("the start did not settle")
			}
			want := 0 // a key file is rewritten, with no piko command
			if way == "keychain" {
				want = 1
			}
			if ran := b.ranSince(n); len(ran) != want || (want == 1 && !strings.Contains(ran[0], " auth lab|tok-later")) {
				t.Errorf("the start ran %q, want %d key given", ran, want)
			}
			if tok := b.heldToken(t, "lab"); tok != "tok-later" {
				t.Errorf("piko's entry holds %q after the start", tok)
			}
			if next.readHanded()["lab"].Pending || next.OlderKey("lab") {
				t.Errorf("the note stays after the start gave the key: %s", next.FollowError())
			}
			// And the start after it runs nothing.
			n = b.ranCount()
			again := b.restarted(&later)
			again.FollowAtStart(again.StudioEndpoint)
			again.Settled(10 * time.Second)
			if ran := b.ranSince(n); len(ran) != 0 {
				t.Errorf("the next start ran %q", ran)
			}
		})
	}
}
