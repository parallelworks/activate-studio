package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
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

// failOnce makes the next read of file fail, as one read on a network file
// system can, and the reads after it succeed.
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

// A change starts from a good read only: one read that fails is refused,
// never a change made to an empty object and written over the file once
// it reads again.
func TestAChangeStartsFromAGoodReadOnly(t *testing.T) {
	for _, auth := range []bool{true, false} {
		dir := t.TempDir()
		file := filepath.Join(dir, "settings.json")
		os.WriteFile(file, []byte(saved), 0o600)
		s := openIn(dir, auth, nil)
		failOnce(t, file)
		refused(t, s.Update(map[string]any{"bannerText": "x"}), file, saved)
		if err := s.Update(map[string]any{"bannerText": "x"}); err != nil {
			t.Fatal(err)
		}
		if e := s.Effective(); e.AppName != "Lab" || e.BannerText != "x" {
			t.Errorf("auth %v: after the save %q %q", auth, e.AppName, e.BannerText)
		}
	}
}

// AI features, the grounded model and its endpoint, the previews that
// run something, full exports, shared chat history, the update check and
// the terminal close too, whatever the environment opens.
func TestSettingsNotReadCloseWhatTheEnvironmentOpens(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte("not JSON"), 0o600)
	env := map[string]string{"AI_ENABLED": "1", "RAG_PROXY_ENABLED": "1", "RAG_ENDPOINT_AUTOSTART": "1", "VOICE_PREVIEW": "1",
		"URSA_PREVIEW": "1", "QUERY_EXPORTERS": "everyone", "CHAT_SHARED_HISTORY": "1", "STUDIO_SECTIONS": "chat,terminal,settings"}
	e := openIn(dir, true, env).Effective()
	if e.AiEnabled || e.RagProxyEnabled || e.RagEndpointAutoStart || e.VoicePreview || e.UrsaPreview || e.QueryExporters != "admins" ||
		e.ChatSharedHistory || e.Updates.Check || !e.TerminalClosed {
		t.Errorf("open: %+v", e)
	}
	// The pages stay as they are: the terminal is closed by itself.
	if !slices.Equal(e.Sections, []string{"chat", "terminal", "settings"}) {
		t.Errorf("sections %v", e.Sections)
	}
	if e := openIn(dir, false, env).Effective(); !e.AiEnabled || e.TerminalClosed {
		t.Errorf("a Studio of one closed: %+v", e)
	}
}

// Each field of Effective is closed while the settings file is not read,
// or named here as one that opens nothing (or would change an index), so
// a setting added later has to be put on one list or the other.
func TestEveryEffectiveFieldIsClosedOrOpensNothing(t *testing.T) {
	closed := []string{"mainLibraryAdders", "mainLibraryEditors", "queryExporters", "disabledTools", "aiEnabled", "ragProxyEnabled",
		"ragEndpointAutoStart", "voicePreview", "ursaPreview", "delegationEnabled", "mcpEnabled", "claudeCodeAccounts",
		"chatSharedHistory", "TerminalClosed", "updates"}
	opensNothing := []string{
		// How the Studio looks and is named.
		"appName", "kbLabel", "theme", "accent", "surface", "navWidth", "iconUrl", "iconUrlDark", "bannerText", "bannerColor",
		"bannerWhenEmbedded", "kbMission", "suggestedPrompts",
		// The pages: the terminal is TerminalClosed, the rest are views.
		"sections",
		// Would change an index, or how a search runs.
		"sweepIntervalSec", "historyIntervalSec", "searchTimeLimitSec", "searchEngine", "gufiLog", "extdbPreview", "embedEndpointPreview",
		// Of what is closed above, or a list whose default is empty.
		"visionModel", "mcpServers", "customTools", "delegationMaxAgents", "maxToolRounds", "delegationMaxDepth", "agentExecution",
		"voiceService", "ursaDashboard", "ragDefaultModel", "ragTopK", "ragAdvertiseRagModel", "ragAdvertiseAgentModel", "ragEndpointName",
		"chatTemplateKwargs", "chatModelWindows", "serveWorkflows", "workflowCollection", "hpcStatusUrl", "hpcStatusWorkflow",
		// Defaults, not limits: a person picks another in the chat.
		"chatEngine", "pwcodeModel", "pwcodePermissionMode",
		// Stays as the environment says, so the assistant still answers.
		"requirePersonalKey",
		// Setup is for a Studio of one, which closes nothing.
		"setupDone",
		// The environment's, not a setting.
		"CustomToolsOff",
	}
	ty := reflect.TypeOf(Effective{})
	for i := range ty.NumField() {
		f := ty.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "-" || name == "" {
			name = f.Name
		}
		if slices.Contains(closed, name) == slices.Contains(opensNothing, name) {
			t.Errorf("%s: put it on one list (closed in closedWhileUnread, or opensNothing)", name)
		}
	}
	// What is on the closed list changes from an open value.
	ToolsAdminsTurnOff = func() []string { return []string{"search"} }
	defer func() { ToolsAdminsTurnOff = nil }()
	open := Effective{MainLibraryAdders: "everyone", MainLibraryEditors: "everyone", QueryExporters: "everyone", DisabledTools: []string{},
		AiEnabled: true, RagProxyEnabled: true, RagEndpointAutoStart: true, VoicePreview: true, UrsaPreview: true, DelegationEnabled: true,
		McpEnabled: true, ClaudeCodeAccounts: "on", ChatSharedHistory: true, Updates: UpdatePolicy{Check: true, Install: "auto"}}
	got, was := reflect.ValueOf(closedWhileUnread(open)), reflect.ValueOf(open)
	for i := range ty.NumField() {
		f := ty.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "-" {
			name = f.Name
		}
		if slices.Contains(closed, name) && reflect.DeepEqual(got.Field(i).Interface(), was.Field(i).Interface()) {
			t.Errorf("%s is on the closed list but closedWhileUnread leaves it", name)
		}
	}
}

// Once the file is not there, what was read before is forgotten: one put
// back that cannot be read closes, with no last good read to keep.
func TestSettingsRemovedThenUnreadableForgetTheLastRead(t *testing.T) {
	noRoot(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(saved), 0o600)
	s := openIn(dir, true, nil)
	if s.Effective().AppName != "Lab" {
		t.Fatal("not read")
	}
	os.Remove(file)
	s.Effective()
	os.WriteFile(file, []byte(saved), 0)
	if e := s.Effective(); !s.Closed() || e.McpEnabled || e.MainLibraryAdders != "admins" {
		t.Errorf("open after the file came back unreadable: closed %v %+v", s.Closed(), e)
	}
	refused(t, s.Update(map[string]any{"bannerText": "x"}), file, saved)
}

// An empty settings file, as a power cut can leave it: on a Studio of one
// there is nothing in it to keep, so it counts as none and the next save
// writes it; with sign-in it stays closed and refused.
func TestAnEmptySettingsFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, nil, 0o600)
	if err := openIn(dir, false, nil).Update(map[string]any{"appName": "x"}); err != nil {
		t.Errorf("a Studio of one: %v", err)
	}
	os.WriteFile(file, nil, 0o600)
	s := openIn(dir, true, nil)
	refused(t, s.Update(map[string]any{"appName": "x"}), file, "")
	if !s.Closed() {
		t.Error("with sign-in, not closed")
	}
}

// On a Studio of one, a file that was not JSON and is then emptied while
// the Studio runs (a person's own repair) is none: the next save works.
func TestASettingsFileEmptiedAfterItWasNotJSON(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(`{"appName":`), 0o600)
	s := openIn(dir, false, nil)
	if s.Unread() == "" {
		t.Fatal("not JSON read as good")
	}
	os.WriteFile(file, nil, 0o600)
	if err := s.Update(map[string]any{"appName": "x"}); err != nil {
		t.Errorf("the save after it was emptied: %v", err)
	}
	if why := s.Unread(); why != "" {
		t.Errorf("still not read: %q", why)
	}
}
