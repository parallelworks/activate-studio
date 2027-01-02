package server

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// idsAsMainLeftOut are the routes that reach a library and are not in
// testdata/ids-as-main/routes.txt, with why. A new route that reaches one
// fails TestIDsAsMainCoversEveryRoute until it is in routes.txt (and
// answers.txt is recorded again on the Studio before the setting) or here.
var idsAsMainLeftOut = map[string]string{
	"GET /api/index/access":                      "the setting's own route; the Studio before the setting has none",
	"POST /api/index/access":                     "the setting's own route; the Studio before the setting has none",
	"DELETE /api/setup/icon":                     "the setup wizard's: takes no library, and changes the Studio's own setup",
	"GET /api/setup/browse":                      "the setup wizard's: takes no library, and lists the host's folders",
	"GET /api/setup/status":                      "the setup wizard's: takes no library",
	"POST /api/setup/complete":                   "the setup wizard's: takes no library, and changes the Studio's own setup",
	"POST /api/setup/icon":                       "the setup wizard's: takes no library, and changes the Studio's own setup",
	"POST /api/setup/index":                      "the setup wizard's: takes no library, and starts the whole index's build",
	"POST /api/setup/port":                       "the setup wizard's: takes no library, and changes the Studio's port",
	"POST /api/setup/primary-folder":             "the setup wizard's: takes no library, and moves the shared library's folder",
	"POST /api/chat/stream":                      "a chat turn answers from a model; the tools it calls are compared in chat's TestToolLibraryIDsAnswerAsBefore",
	"POST /api/chat/steer":                       "a chat turn answers from a model; the tools it calls are compared in chat's TestToolLibraryIDsAnswerAsBefore",
	"POST /api/chat/pwcode/restart":              "starts a piko session, which needs a platform",
	"POST /api/harness/{id}/v1/chat/completions": "a chat turn answers from a model; the tools it calls are compared in chat's TestToolLibraryIDsAnswerAsBefore",
	"POST /api/libraries/{id}/update":            "takes only a library made as a copy of a location, which reaches that location over ssh; neither test library is one",
	"PUT /api/libraries/{id}/write":              "takes only a library built here of a folder on this computer, on a Studio nobody signs in to (404 for any other, 403 with sign-in); neither test library is one, and the Studio before the setting has no such route",
	"GET /api/pages/read":                        "new with the reading of the remaining pages of scanned documents; the Studio before the setting has none, and kb's TestTheRouteOfTheRemainingPages asks it",
	"POST /api/pages/read":                       "new with the reading of the remaining pages of scanned documents; the Studio before the setting has none, and kb's TestTheRouteOfTheRemainingPages asks it",
	"DELETE /api/pages/read":                     "new with the reading of the remaining pages of scanned documents; the Studio before the setting has none, and kb's TestTheRouteOfTheRemainingPages asks it",
	"GET /api/extensions":                        "lists the personas and skills found in files outside the server (the home folder, the project), which differ from one machine to the next; takes no library",
}

// TestIDsAsMainCoversEveryRoute: TestLibraryIDsAnswerAsBefore asks every
// route that reaches a library, and only routes the server has.
func TestIDsAsMainCoversEveryRoute(t *testing.T) {
	have := muxPatterns(t, gateServer(t).ported)
	b, err := os.ReadFile("testdata/ids-as-main/routes.txt")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		listed[l] = true
		if !slices.Contains(have, l) {
			t.Errorf("routes.txt names %q, which the server does not have", l)
		}
		if foldergate.Routes[l].Reach == foldergate.None {
			t.Errorf("routes.txt names %q, which reaches no library", l)
		}
		if idsAsMainLeftOut[l] != "" {
			t.Errorf("%q is both asked and left out", l)
		}
	}
	for _, p := range have {
		if foldergate.Routes[p].Reach != foldergate.None && !listed[p] && idsAsMainLeftOut[p] == "" {
			t.Errorf("%q reaches a library and is not asked with every id: add it to routes.txt and record answers.txt again, or say in idsAsMainLeftOut why not", p)
		}
	}
	for p := range idsAsMainLeftOut {
		if !slices.Contains(have, p) {
			t.Errorf("idsAsMainLeftOut names %q, which the server does not have", p)
		}
	}
}
