package kb

import (
	"net/http"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/links"
)

// siteStub is a library on another system.
type siteStub struct{ remoteStub }

func (s *siteStub) Library(_ *http.Request, id string) (Library, error) {
	if id != "far" {
		return Library{}, Error(404, "no library named %s", id)
	}
	return Library{ID: "far", Label: "Far", IndexRoot: remotePrefix + "far", Site: "host-a"}, nil
}

// unreachedLinks cannot look in the library.
type unreachedLinks struct{}

func (unreachedLinks) Place(*http.Request, Library, string) (links.Place, error) {
	return links.Place{}, nil
}
func (unreachedLinks) Find(*http.Request, links.Place) ([]LinkAt, error) { return nil, nil }
func (unreachedLinks) Look(*http.Request, Library, []string) (map[string]LinkStat, bool, error) {
	return nil, false, &LinkUnreached{Message: "Far could not be read on host-a now. Try again in a moment."}
}
func (unreachedLinks) NamesAsPerson(*http.Request, Library, []string) ([]LinkWay, bool, error) {
	return nil, false, &LinkUnreached{Message: "Far could not be read on host-a now. Try again in a moment."}
}

// Making a link where the library cannot be looked in answers as opening
// one does: 502, in words that name nothing in it.
func TestMakingALinkWhereTheLibraryCannotBeReached(t *testing.T) {
	h := newLinkHarness(t, false)
	LibraryResolver, Links = &siteStub{}, unreachedLinks{}
	code, out := h.do("POST", "/api/links", map[string]any{"path": "open/x\n/f.md", "library": "far"})
	if code != 502 || out["error"] != "Far could not be read on host-a now. Try again in a moment." {
		t.Errorf("%d %v", code, out)
	}
}
