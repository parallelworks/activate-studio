package index

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// TestInUseIsTheFirstStartThatPutsItInUse: the choice's inUse is when the
// first start to put the folders' permissions in use began (app.StartedAt). Saved on, it is
// not yet in use, and the Studio that saved it does not say so; the next
// start sets it, the start after and Check again keep it (a rebuild for
// the library moved too: TestAMovedLibrary), off clears it, and on again
// it is the start after that.
func TestInUseIsTheFirstStartThatPutsItInUse(t *testing.T) {
	f := stepsFixture(t, false)
	g := f.boot(f.kb)
	g.switchAccess(true, "")
	if a := readAccess(t, f.base); !a.On || a.InUse != "" || g.a.FolderInUse() != "" {
		t.Fatalf("saved on, before the start that puts it in use: %+v %q", a, g.a.FolderInUse())
	}
	before := time.Now()
	h := g.boot(f.kb)
	first := readAccess(t, f.base).InUse
	at, err := time.Parse(time.RFC3339Nano, first)
	// This process's start, not when its index work began.
	if h.a.FolderState() != app.FoldersOn || err != nil || at.Before(before.Truncate(time.Millisecond)) || h.a.FolderInUse() != first || !at.Equal(h.a.StartedAt()) {
		t.Fatalf("the start that put it in use: %v %q %q %v", h.a.FolderState(), first, h.a.FolderInUse(), err)
	}
	// Started again, and checked again: in use since as before.
	k := h.boot(f.kb)
	if code, _, raw := k.do("POST", "/api/index/access", map[string]any{"recheck": true}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if got := readAccess(t, f.base).InUse; k.a.FolderState() != app.FoldersOn || got != first || k.a.FolderInUse() != first {
		t.Fatalf("the start after: %v %q %q, want %q", k.a.FolderState(), got, k.a.FolderInUse(), first)
	}
	k.switchAccess(false, "")
	if a := readAccess(t, f.base); a.InUse != "" {
		t.Fatalf("off: %+v", a)
	}
	off := k.boot(f.kb)
	if off.a.FolderState() != app.FoldersOff || off.a.FolderInUse() != "" {
		t.Fatalf("started off: %v %q", off.a.FolderState(), off.a.FolderInUse())
	}
	off.switchAccess(true, "")
	again := off.boot(f.kb)
	if got := again.a.FolderInUse(); got == "" || got <= first || readAccess(t, f.base).InUse != got {
		t.Fatalf("on again: %q, first %q", got, first)
	}
}

// TestInUseIsNotKnownWhereTheChoiceIsNot: where the start cannot trust
// the choice, or it is not on for this folder, nothing says since when the
// folders' permissions were in use (the chat then takes this start): the
// record unreadable, the choice lost, another main folder's choice, and
// the launch requiring it with nobody having chosen.
func TestInUseIsNotKnownWhereTheChoiceIsNot(t *testing.T) {
	f := stepsFixture(t, true)
	on := f.boot(f.kb)
	if on.a.FolderInUse() == "" {
		t.Fatal("on, in use, with no time")
	}
	choice := filepath.Join(f.base, "index-access.json")
	saved, _ := os.ReadFile(choice)
	os.WriteFile(choice, []byte("{"), 0o600)
	if g := on.boot(f.kb); g.a.FolderState() != app.FoldersNotKnown || g.a.FolderInUse() != "" {
		t.Errorf("record unreadable: %v %q", g.a.FolderState(), g.a.FolderInUse())
	}
	os.Remove(choice)
	if g := on.boot(f.kb); g.a.FolderState() == app.FoldersOn || g.a.FolderInUse() != "" {
		t.Errorf("choice lost: %v %q", g.a.FolderState(), g.a.FolderInUse())
	}
	os.WriteFile(choice, saved, 0o600)
	other := filepath.Join(filepath.Dir(f.kb), "other")
	write(t, filepath.Join(other, "o.md"), "qzjvother\n")
	if g := on.boot(other); g.a.FolderState() != app.FoldersOff || g.a.FolderInUse() != "" {
		t.Errorf("another main folder's choice: %v %q", g.a.FolderState(), g.a.FolderInUse())
	}

	r := stepsFixture(t, false)
	was, had := testEnv["STUDIO_FOLDER_PERMISSIONS"]
	testEnv["STUDIO_FOLDER_PERMISSIONS"] = "required"
	t.Cleanup(func() {
		if had {
			testEnv["STUDIO_FOLDER_PERMISSIONS"] = was
		} else {
			delete(testEnv, "STUDIO_FOLDER_PERMISSIONS")
		}
	})
	if g := r.boot(r.kb); g.a.FolderState() == app.FoldersOff || g.a.FolderInUse() != "" {
		t.Errorf("required, nobody having chosen: %v %q", g.a.FolderState(), g.a.FolderInUse())
	}
}
