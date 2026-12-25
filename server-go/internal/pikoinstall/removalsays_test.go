package pikoinstall

import (
	"path/filepath"
	"testing"
)

// Remove piko's question says that clusters and the ACTIVATE sign-in stop
// working here only where they go through that pw: the Studio's pw, and
// the Studio signed in to ACTIVATE or with a library on a cluster. A
// person with neither is not told of either.
func TestRemoveSaysClustersAndSignInStopOnlyWhereThereAreSome(t *testing.T) {
	m, mux, _ := installed(t)
	pw := filepath.Join(m.Dir(), "pw")
	m.StudioCLI = func() string { return pw }
	for _, c := range []struct {
		through, studio bool
	}{{false, false}, {true, true}} {
		m.ThroughPW = func() bool { return c.through }
		if o := offerOf(t, mux, "?look=1"); o.Removal == nil || o.Removal.Studio != c.studio {
			t.Errorf("through it %v: %+v", c.through, o.Removal)
		}
	}
	// Another pw than the Studio's: neither, whatever goes through that.
	m.StudioCLI = func() string { return "/elsewhere/pw" }
	if o := offerOf(t, mux, "?look=1"); o.Removal == nil || o.Removal.Studio {
		t.Errorf("another pw: %+v", o.Removal)
	}
}
