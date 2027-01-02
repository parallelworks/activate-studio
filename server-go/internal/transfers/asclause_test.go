package transfers

import "testing"

// A cut upload's record says the computer's name once and ends its
// sentence with one full stop.
func TestAMessageInsideARecordIsAClause(t *testing.T) {
	for in, want := range map[string]string{
		"me@lab: me@lab did not answer in 30 seconds. Check the address, and that this machine can reach it (a VPN, for example).": "me@lab did not answer in 30 seconds. Check the address, and that this machine can reach it (a VPN, for example)",
		"me@lab: the ssh connection failed": "me@lab: the ssh connection failed",
		"no connection open there":          "no connection open there",
	} {
		if got := asClause(in); got != want {
			t.Errorf("asClause(%q) = %q, want %q", in, got, want)
		}
	}
}
