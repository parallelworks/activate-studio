package notices

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// An index connected as it is is checked, never updated, by the Studio.
func TestAConnectedIndexCouldNotBeChecked(t *testing.T) {
	why := "me@box did not answer."
	yes := true
	for _, c := range []struct {
		name string
		d    libraries.UserDef
		want string
	}{
		{"over ssh", libraries.UserDef{Transport: "ssh"}, "The index could not be checked: " + why},
		{"over pw ssh", libraries.UserDef{Transport: "pw", Existing: &yes}, "The index could not be checked: " + why},
		{"built there", libraries.UserDef{Transport: "ssh", Build: &libraries.RemoteBuild{}}, "The index could not be updated: " + why},
	} {
		c.d.ID, c.d.Label, c.d.State, c.d.Error = "l1", "Lab index", "ready", &why
		l, ok := failedUser(&c.d)
		if !ok {
			t.Fatalf("%s: no notice", c.name)
		}
		s := newStudio(t, false)
		s.people[""] = &person{libs: []Library{l}}
		if a := s.read(""); len(a.Items) != 1 || !strings.HasPrefix(a.Items[0].Text, c.want) {
			t.Errorf("%s: %+v", c.name, a.Items)
		}
	}
}
