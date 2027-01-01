package chat

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// A machine the person said not to add the Studio's tools on stays without
// them while the record of that cannot be read: a session there starts
// without them and says why, nothing is written over the record, and it is
// read again at the next try.
func TestToolsAreNotAddedWhileTheirRecordIsNotRead(t *testing.T) {
	for what, bad := range map[string]func(file string){
		"not JSON":     func(file string) { os.WriteFile(file, []byte("{not json"), 0o600) },
		"not readable": func(file string) { os.Chmod(file, 0) },
	} {
		local, remote := &fakePW{script: helloTurn}, &fakePW{script: helloTurn}
		m, _, plat, _ := relayModule(t, local, remote)
		canStart(plat, map[string]any{"sessionMCPCreate": true, "sessionMCPAttach": true})
		attached := toolsReach(m, nil)
		who := m.toolsWho(httptest.NewRequest("GET", "/", nil))
		if err := m.bridgePrefs().set(who, "m2", bridgePref{Declined: true}); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(m.A.Cfg.IndexBase, "studio-tools-machines.json")
		bad(file)
		t.Cleanup(func() { os.Chmod(file, 0o600) })
		if what == "not readable" {
			if _, err := os.ReadFile(file); err == nil {
				t.Skip("this account reads a file of mode 0")
			}
		}
		before, _ := os.ReadFile(file)
		// As at a restart of the Studio.
		m.bridgePrefStore = nil

		_, ok, err := codeStart(t, m, "m2", jsonv.NewObject("workspace", "/home/me/solver", "permissionMode", "read-only", "prompt", "hello"))
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", what, ok, err)
		}
		if servers := remote.created[0]["mcpServers"]; servers != nil || len(*attached) != 0 {
			t.Fatalf("%s: the tools were given (%v), attached %v", what, servers, *attached)
		}
		if l := chatOf(m, "s1").PWCode; l.HasTools || !strings.Contains(l.ToolsError, "could not be read") {
			t.Errorf("%s: %+v", what, l)
		}

		// A choice is refused, and nothing is written over the record.
		var ae *apierr.Error
		if err := m.bridgePrefs().set(who, "m2", bridgePref{Add: true}); !errors.As(err, &ae) || ae.Status != 409 {
			t.Errorf("%s: set %v", what, err)
		}
		os.Chmod(file, 0o600)
		if after, _ := os.ReadFile(file); string(after) != string(before) && what == "not JSON" {
			t.Errorf("%s: written over: %q", what, after)
		}
		if _, err := os.Stat(filepath.Join(m.A.Cfg.IndexBase, "unread")); err == nil {
			t.Errorf("%s: moved aside", what)
		}

		// Read again once it is put right.
		os.WriteFile(file, []byte(`{"`+who+`":{"m2":{"declined":true}}}`), 0o600)
		if p := m.bridgePrefs().get(who, "m2"); !p.Declined || p.Held != "" {
			t.Errorf("%s: not read again: %+v", what, p)
		}
		if err := m.bridgePrefs().set(who, "m2", bridgePref{Add: true}); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// A record holding null is none: the first choice is kept.
func TestToolsMachinesHoldingNullIsNone(t *testing.T) {
	m := bridgeStudio(t)
	file := filepath.Join(m.A.Cfg.IndexBase, "studio-tools-machines.json")
	os.WriteFile(file, []byte("null"), 0o600)
	if err := m.bridgePrefs().set("bob", "m1", bridgePref{Add: true}); err != nil {
		t.Fatal(err)
	}
	if p := m.bridgePrefs().get("bob", "m1"); !p.Add {
		t.Errorf("%+v", p)
	}
}
