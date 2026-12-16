//go:build !windows

package userlibs

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The folder picker's shortcuts name a library's folder from what the
// Studio keeps of it, without a session: the person's own and those shared
// with them, never another person's, nor one read through another host.
func TestALibrarysFolderIsNamedWithoutGoingThere(t *testing.T) {
	h := newHarness(t, nil)
	h.auth = true
	def := func(id, site, folder string) libraries.UserDef {
		return libraries.UserDef{ID: id, Label: id, Site: site, State: "ready", SourceRoot: &folder, IndexRoot: &folder, GufiBin: &folder}
	}
	space := def("u-space", "pw://ops/home-box", "/home/ada/space")
	space.Space = &libraries.SpaceInfo{Account: "ada"}
	shared := def("u-shared", "pw://eve/gpu-b", "/home/eve/proj/")
	shared.Shared = &libraries.SharedInfo{ShareID: "s-1", From: "eve", Access: "read"}
	through := def("u-through", "gpu-b", "/data")
	through.ReadThrough = &libraries.ReadThrough{}
	relative := def("u-rel", "gpu-b", "data")
	h.m.Users.Save("ada", []libraries.UserDef{space, shared, through, relative, def("u-runs", "gpu-b", "/home/ada/runs")})
	h.m.Users.Save("bob", []libraries.UserDef{def("u-bobs", "gpu-b", "/home/bob")})

	s := spaceFiles{h.m}
	root := func(who, owner, id string) (kb.LibraryRoot, bool) {
		r := auth.WithUser(httptest.NewRequest(http.MethodGet, "/", nil), &auth.User{ID: who, Username: who})
		return s.Root(r, kb.Library{ID: id, IndexRoot: libraries.RemoteRootOf(owner, id)})
	}
	for _, c := range []struct {
		who, owner, id, site, root string
	}{
		{"ada", "ada", "u-space", "pw://ops/home-box", "/home/ada/space"},
		{"ada", "ada", "u-shared", "pw://eve/gpu-b", "/home/eve/proj/"},
		{"ada", "ada", "u-runs", "gpu-b", "/home/ada/runs"},
	} {
		if at, ok := root(c.who, c.owner, c.id); !ok || at.Site != c.site || at.Root != c.root || at.SSH {
			t.Errorf("%s: %v %+v", c.id, ok, at)
		}
	}
	for _, c := range []struct{ who, owner, id string }{
		{"ada", "ada", "u-through"},
		{"ada", "ada", "u-rel"},
		{"ada", "bob", "u-bobs"},
		{"ada", "ada", "u-none"},
	} {
		if at, ok := root(c.who, c.owner, c.id); ok {
			t.Errorf("%s of %s for %s: %+v", c.id, c.owner, c.who, at)
		}
	}
}
