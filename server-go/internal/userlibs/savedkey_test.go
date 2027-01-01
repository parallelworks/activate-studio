package userlibs

import "testing"

// On a Studio of one, the ACTIVATE key saved under Settings, Accounts is
// what pw ssh acts with, as Accounts says, in platform.KeyFor's order: it
// comes before the pw CLI's sign-in.
func TestTheOnePersonsSavedKeyReachesPwSsh(t *testing.T) {
	m := &Module{}
	w := who{Own: "pwt_saved.key"}
	owner, key, err := m.pwKey(w)
	if err != nil || owner != single || key != "pwt_saved.key" {
		t.Fatalf("%q %q %v", owner, key, err)
	}
	if why := m.keyOf(w, single); why != "pwt_saved.key" {
		t.Fatalf("keyOf %q", why)
	}
}
