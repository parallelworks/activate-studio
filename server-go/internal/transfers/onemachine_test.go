package transfers

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Libraries on one host added as host, user@host and an ssh config alias
// are one machine (ssh -G lands each on me@host-a.example.org): one home
// location, one detected host, named as the library lists name it.
func TestLibraryHostsOneMachine(t *testing.T) {
	r := newRig(t)
	a := newAPI(t, r)
	home := filepath.Join(r.dir, "host-a-home")
	os.MkdirAll(home, 0o755)
	r.runner.home = home
	lands := map[string]string{}
	for i, dest := range []string{"host-a.example.org", "me@host-a.example.org", "ha"} {
		site, err := remote.SSHSite(dest, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		lands[site] = "me@host-a.example.org"
		root := filepath.Join(r.dir, "lib", dest)
		os.MkdirAll(root, 0o755)
		r.more = append(r.more, LibraryLoc{ID: "far" + itoa(i), Label: "On " + dest, FS: &RemoteFS{R: r.runner, SiteID: site, Dir: root, Name: remote.SiteName(site)}})
	}
	r.s.d.Machine = func(site string) string { return lands[site] }
	var hosts []Location
	for _, l := range r.s.Locations(context.Background(), single) {
		if l.Kind == KindHost {
			hosts = append(hosts, l)
		}
	}
	if len(hosts) != 1 || hosts[0].Label != "me@host-a.example.org home" || hosts[0].ID != KindHost+":"+slugID("host-a.example.org") {
		t.Fatalf("host locations %+v", hosts)
	}
	// Each library's line names the same machine.
	for _, l := range r.s.Locations(context.Background(), single) {
		if l.Kind == KindLibrary && regexp.MustCompile(`^library:far[0-2]$`).MatchString(l.ID) && !strings.HasPrefix(l.Detail, "me@host-a.example.org, ") {
			t.Fatalf("library location %s: %q", l.ID, l.Detail)
		}
	}
	_, out := a.do("GET", "/api/transfers/settings", "", nil)
	if lh := out["detected"].(map[string]any)["libraryHosts"].([]any); len(lh) != 1 || lh[0] != "me@host-a.example.org" {
		t.Fatalf("libraryHosts %v", lh)
	}
	// Settings shows it by the hosts as they were added, the address ssh
	// reaches staying its key.
	if sh := out["detected"].(map[string]any)["libraryHostShown"]; !reflect.DeepEqual(sh, map[string]any{"me@host-a.example.org": "host-a.example.org, me@host-a.example.org, ha"}) {
		t.Fatalf("libraryHostShown %v", sh)
	}
	// A host hidden by the name one of its sites had before is still hidden.
	r.set.S.HostLocations.Hidden = []string{"ha"}
	if hasLoc(r.s.Locations(context.Background(), single), hosts[0].ID) {
		t.Fatal("hidden host offered")
	}
}
