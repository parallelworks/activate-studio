package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A settings file the Studio cannot read is said to its administrators in
// Settings, with the file and why, and not to the others; a change is
// refused and leaves the file as it is.
func TestSettingsNotReadAreSaidToAdministrators(t *testing.T) {
	e := signedIn(t)
	file := filepath.Join(e.ix, "settings.json")
	os.WriteFile(file, []byte(`{"appName": "La`), 0o600)
	got := e.doAs("deputy", "GET", "/api/settings", nil).body
	why, _ := got["unread"].(string)
	if !strings.Contains(why, file) || !strings.Contains(why, "not JSON") || !strings.Contains(why, "closed") {
		t.Errorf("the administrator's sentence: %q", why)
	}
	if got := e.doAs("sam", "GET", "/api/settings", nil).body; got["unread"] != nil {
		t.Errorf("told someone else: %v", got["unread"])
	}
	if r := e.doAs("deputy", "PUT", "/api/settings", map[string]any{"appName": "Lab"}); r.status != 409 || !strings.Contains(string(r.raw), "settings.json") {
		t.Errorf("the save: %d %s", r.status, r.raw)
	}
	if b, _ := os.ReadFile(file); string(b) != `{"appName": "La` {
		t.Errorf("written over: %s", b)
	}
}
