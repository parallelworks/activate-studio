package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// Before it is turned on, the administrator asking must be able to read
// the library as themselves: the check says so, and turning it on waits.
// The index is not read yet; GUFI is, where every account may run it.
func TestTheReadCheckBeforeTurningOn(t *testing.T) {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	f.build()
	type call struct{ gufiDir, gufiWhy, indexRoot string }
	var calls []call
	var fail error
	f.a.Providers.SharedReadCheck = func(_ context.Context, owner, gufiDir, gufiWhy, indexRoot string) error {
		calls = append(calls, call{gufiDir, gufiWhy, indexRoot})
		return fail
	}
	sys := ""
	if posixaccess.RunnableByAll(f.ix.P.GufiBin) == "" {
		sys = f.ix.P.GufiBin
	}

	fail = apierr.New(409, "Your account on here may not open the top of Notes.")
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place()})
	if code != 200 || body["check"].(map[string]any)["readCheck"] != "Your account on here may not open the top of Notes." {
		t.Fatalf("%d %s", code, raw)
	}
	if code, _, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place(), "confirm": true}); code != 409 {
		t.Fatalf("turned on: %d %s", code, raw)
	}
	if a := f.ix.savedAccess(); a.On {
		t.Fatal("saved on")
	}
	if len(calls) != 2 {
		t.Errorf("%d calls", len(calls))
	}
	for _, c := range calls {
		if c != (call{sys, "", ""}) {
			t.Errorf("%+v", c)
		}
	}

	fail = nil
	code, body, raw = f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place()})
	if _, has := body["check"].(map[string]any)["readCheck"]; code != 200 || has {
		t.Fatalf("%d %s", code, raw)
	}
	code, body, raw = f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place(), "confirm": true})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	f.finished(int(body["job"].(map[string]any)["id"].(float64)))

	// No check: as before.
	f.a.Providers.SharedReadCheck = nil
	if code, _, raw := f.do("POST", "/api/index/access", map[string]any{"on": false}); code != 200 {
		t.Fatalf("off: %d %s", code, raw)
	}
}
