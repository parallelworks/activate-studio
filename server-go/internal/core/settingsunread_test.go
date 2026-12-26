package core

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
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

// A form loaded while the file was not read holds what the Studio showed
// then: its save is refused once the file reads again, and nothing is
// written over the file. A save of single settings goes on as before.
func TestAFormLoadedWhileUnreadIsNotSavedOverTheFile(t *testing.T) {
	noRoot(t)
	e := signedIn(t)
	file := filepath.Join(e.ix, "settings.json")
	held := `{"appName":"Lab","mcpEnabled":true,"disabledTools":["run_shell"]}`
	os.WriteFile(file, []byte(held), 0)
	got := e.doAs("deputy", "GET", "/api/settings", nil).body
	if got["unread"] == nil {
		t.Fatal("not said")
	}
	form, _ := got["effective"].(map[string]any)
	form[LoadedWhileUnreadKey] = true
	if r := e.doAs("deputy", "PUT", "/api/settings", form); r.status != 409 || !strings.Contains(string(r.raw), "could not be read") {
		t.Errorf("while not read: %d %s", r.status, r.raw)
	}
	os.Chmod(file, 0o600)
	if r := e.doAs("deputy", "PUT", "/api/settings", form); r.status != 409 || !strings.Contains(string(r.raw), "reads again") {
		t.Errorf("once it reads: %d %s", r.status, r.raw)
	}
	if b, _ := os.ReadFile(file); string(b) != held {
		t.Errorf("written over: %s", b)
	}
	if r := e.doAs("deputy", "PUT", "/api/settings", map[string]any{"bannerText": "x"}); r.status != 200 {
		t.Errorf("a single setting: %d %s", r.status, r.raw)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), `"run_shell"`) || !strings.Contains(string(b), `"bannerText": "x"`) {
		t.Errorf("after a single setting: %s", b)
	}
}

// One read that fails, as one on a network file system can, refuses the
// change: it is never made to an empty object and written over the file.
// Someone who may not change settings still gets their answer first.
func TestASettingsSaveStartsFromAGoodRead(t *testing.T) {
	e := signedIn(t)
	file := filepath.Join(e.ix, "settings.json")
	held := `{"appName":"Lab","mcpEnabled":true,"disabledTools":["run_shell"]}`
	os.WriteFile(file, []byte(held), 0o600)
	e.doAs("deputy", "GET", "/api/settings", nil)
	// Changed since: the save reads it again, and that read fails.
	later := time.Now().Add(time.Minute)
	os.Chtimes(file, later, later)
	failOnce(t, file)
	if r := e.doAs("deputy", "PUT", "/api/settings", map[string]any{"bannerText": "x"}); r.status != 409 {
		t.Errorf("the save: %d %s", r.status, r.raw)
	}
	if b, _ := os.ReadFile(file); string(b) != held {
		t.Errorf("written over: %s", b)
	}
	// Not read: a member's form as shown is no change, and a change is
	// theirs to be refused.
	os.WriteFile(file, []byte(`{"appName": "La`), 0o600)
	form, _ := e.doAs("sam", "GET", "/api/settings", nil).body["effective"].(map[string]any)
	if r := e.doAs("sam", "PUT", "/api/settings", form); r.status != 200 {
		t.Errorf("a member's form with no change: %d %s", r.status, r.raw)
	}
	if r := e.doAs("sam", "PUT", "/api/settings", map[string]any{"appName": "Mine"}); r.status != 403 {
		t.Errorf("a member's change: %d %s", r.status, r.raw)
	}
}

func failOnce(t *testing.T, file string) {
	t.Helper()
	failed := false
	unread.ReadFile = func(name string) ([]byte, error) {
		if name == file && !failed {
			failed = true
			return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.EIO}
		}
		return os.ReadFile(name)
	}
	t.Cleanup(func() { unread.ReadFile = os.ReadFile })
}

func noRoot(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("modes")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 000")
	}
}
