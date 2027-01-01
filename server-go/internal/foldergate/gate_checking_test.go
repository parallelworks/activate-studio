package foldergate

import (
	"strings"
	"testing"
)

// What people are told while the setting is not known: that it opens by
// itself only during an ordinary start's check; a sync, the next or one
// asked for, where the start's pass could not finish; else an administrator.
func TestTheRefusalSaysWhatTheLibraryWaitsFor(t *testing.T) {
	was := Wait
	t.Cleanup(func() { Wait = was })
	for _, c := range []struct {
		w        Waits
		has, not string
	}{
		{WaitAdministrator, "An administrator can check it", "by itself"},
		{WaitChecking, "opens by itself when that is done", "An administrator can"},
		{WaitNextSync, "The next sync tries again by itself", "Sync now"},
		{WaitSyncByHand, "start one with Sync now", "tries again by itself"},
	} {
		Wait = func() Waits { return c.w }
		r := NotKnownRefusal()
		if r.Status != 403 || !strings.Contains(r.Reason, c.has) || strings.Contains(r.Reason, c.not) {
			t.Errorf("%d: %d %q", c.w, r.Status, r.Reason)
		}
	}
}
