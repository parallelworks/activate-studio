package libraries

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A library over plain ssh is named by its host as it was added; its Site is
// the address ssh reaches. A cluster is its Site.
func TestLibraryHost(t *testing.T) {
	site, err := remote.SSHSite("me@labhost", 2222, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		l    Library
		want string
	}{
		{Library{Site: "me@127.0.0.1", SSHSite: site}, "me@labhost:2222"},
		{Library{Site: "cluster-a"}, "cluster-a"},
		{Library{}, ""},
	} {
		if got := c.l.Host(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.l.Site, got, c.want)
		}
	}
}
