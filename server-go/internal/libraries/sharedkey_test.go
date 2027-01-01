package libraries

import (
	"strings"
	"testing"
)

// A person with no ACTIVATE sign-in of their own in the Studio is told the
// two ways to give it one, Sign in with ACTIVATE first.
func TestTheSharedLibraryAsYouNamesSignInFirst(t *testing.T) {
	u := &Users{Shared: func() *SharedReading {
		return &SharedReading{Label: "Notes", Site: "teamcluster", IndexRoot: "/ix", SourceRoot: "/kb", GufiBin: "/opt/gufi/bin"}
	}}
	_, ok, err := u.sharedTarget(u.SharedRootOf("eve"), DeploymentKeys{AuthEnabled: true})
	if !ok || err == nil {
		t.Fatalf("%v %v", ok, err)
	}
	msg := err.Error()
	in, key := strings.Index(msg, "sign in with ACTIVATE"), strings.Index(msg, "add your ACTIVATE API key")
	if !strings.HasPrefix(msg, "Notes is read as you") || in < 0 || key < in {
		t.Fatalf("%q", msg)
	}
}
