package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

func noRoot(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("modes")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 000")
	}
}

const saved = `{"appName":"Lab","mainLibraryAdders":"admins","mainLibraryEditors":"admins","disabledTools":["run_shell"],"mcpEnabled":false,"delegationEnabled":false,"claudeCodeAccounts":"off"}`

func openIn(dir string, auth bool, env map[string]string) *Store {
	return Open(dir, "/kb", auth, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

// refused checks that err is the refusal naming settings.json, and that the
// file holds what it held.
func refused(t *testing.T, err error, file, held string) {
	t.Helper()
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 409 || !strings.Contains(ae.Message, "settings.json") {
		t.Errorf("not refused: %v", err)
	}
	os.Chmod(file, 0o600)
	b, _ := os.ReadFile(file)
	if string(b) != held {
		t.Errorf("written over: %s", b)
	}
}

// A settings file that cannot be read, or is not JSON, is never written
// over; it is read again at the next try, and then saves keep what was in
// it.
func TestASettingsFileNotReadIsNotWrittenOver(t *testing.T) {
	noRoot(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(saved), 0)
	s := openIn(dir, true, nil)
	refused(t, s.Update(map[string]any{"bannerText": "x"}), file, saved)
	// refused put its mode right: the next save reads it first.
	if err := s.Update(map[string]any{"bannerText": "x"}); err != nil {
		t.Fatal(err)
	}
	if e := s.Effective(); e.AppName != "Lab" || e.BannerText != "x" {
		t.Errorf("after the save: %q %q", e.AppName, e.BannerText)
	}

	os.WriteFile(file, []byte(`{"appName":`), 0o600)
	s = openIn(dir, true, nil)
	refused(t, s.Update(map[string]any{"bannerText": "y"}), file, `{"appName":`)
	if left, _ := filepath.Glob(filepath.Join(dir, "unread", "*")); len(left) != 0 {
		t.Errorf("settings.json set aside: %v", left)
	}
}

// On a Studio people sign in to, settings not read close what an
// administrator may have closed; personal keys stay as the environment
// says. Administrators are told which file and why.
func TestSettingsNotReadCloseOnAStudioWithSignIn(t *testing.T) {
	ToolsAdminsTurnOff = func() []string { return []string{"search", "run_shell"} }
	defer func() { ToolsAdminsTurnOff = nil }()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte("not JSON"), 0o600)
	for _, key := range []string{"", "1"} {
		e := openIn(dir, true, map[string]string{"REQUIRE_PERSONAL_KEY": key}).Effective()
		if e.MainLibraryAdders != "admins" || e.MainLibraryEditors != "admins" || e.McpEnabled || e.DelegationEnabled ||
			e.ClaudeCodeAccounts != "off" || !slices.Equal(e.DisabledTools, []string{"search", "run_shell"}) || e.Updates.Install != "manual" {
			t.Errorf("not closed: %+v", e)
		}
		if e.RequirePersonalKey != (key == "1") {
			t.Errorf("personal keys %v with REQUIRE_PERSONAL_KEY=%q", e.RequirePersonalKey, key)
		}
	}
	s := openIn(dir, true, nil)
	if why := s.Unread(); !strings.Contains(why, "not JSON") || !s.Closed() {
		t.Errorf("Unread %q, closed %v", why, s.Closed())
	}
	// A Studio of one closes nothing, and saves nothing over it either.
	one := openIn(dir, false, nil)
	if e := one.Effective(); e.MainLibraryAdders != "everyone" || !e.McpEnabled {
		t.Errorf("a Studio of one closed: %+v", e)
	}
	if err := one.Update(map[string]any{"appName": "x"}); err == nil {
		t.Error("a Studio of one wrote over it")
	}
}

// A file that goes bad while the Studio runs keeps the last good read, and
// is not written over.
func TestSettingsGoneBadKeepTheLastGoodRead(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(saved), 0o600)
	s := openIn(dir, true, nil)
	if s.Effective().AppName != "Lab" {
		t.Fatal("not read")
	}
	os.WriteFile(file, []byte(`{"appName": "La`), 0o600)
	if e := s.Effective(); e.AppName != "Lab" || s.Closed() || !slices.Equal(e.DisabledTools, []string{"run_shell"}) {
		t.Errorf("the last good read: %+v closed %v", e, s.Closed())
	}
	refused(t, s.Update(map[string]any{"bannerText": "x"}), file, `{"appName": "La`)
}
