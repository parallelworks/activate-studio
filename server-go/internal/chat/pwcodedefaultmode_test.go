package chat

import (
	"testing"
)

// A new chat with no mode chosen starts in auto, or the widest mode below
// it the machine takes; never bypass-permissions, which only a person
// picks. The deployment's mode, where Settings names one, comes first.
func TestDefaultStartMode(t *testing.T) {
	all := func(string) bool { return true }
	old := func(m string) bool { return m != "auto" }
	for _, c := range []struct {
		deployed, ceiling string
		takes             func(string) bool
		want              string
	}{
		{"", "bypass-permissions", all, "auto"},
		{"", "auto", all, "auto"},
		{"", "accept-edits", all, "accept-edits"},
		{"", "read-only", all, "read-only"},
		{"", "auto", old, "accept-edits"},
		{"", "bypass-permissions", old, "accept-edits"},
		{"", "something-new", all, "read-only"},
		{"read-only", "bypass-permissions", all, "read-only"},
		{"accept-edits", "auto", all, "accept-edits"},
		{"auto", "accept-edits", all, "accept-edits"},
		{"auto", "read-only", all, "read-only"},
		{"plan", "read-only", all, "plan"},
		{"bypass-permissions", "bypass-permissions", all, "read-only"},
	} {
		if got := defaultStartMode(c.deployed, c.ceiling, c.takes); got != c.want {
			t.Errorf("deployed %q, ceiling %q: %q, want %q", c.deployed, c.ceiling, got, c.want)
		}
	}
}

// On the Studio's own machine a chat that names no mode is held to what
// that machine's pw code says it takes, as its composer shows it.
func TestANewChatOnTheStudiosMachineStartsInAuto(t *testing.T) {
	all := []any{"read-only", "accept-edits", "auto", "bypass-permissions", "plan"}
	for _, c := range []struct {
		name   string
		status map[string]any
		env    map[string]string
		chose  map[string]any
		want   any
	}{
		{"bypass allowed", map[string]any{"remoteMaxPermissionMode": "bypass-permissions", "permissionModes": all}, nil, nil, "auto"},
		{"ceiling auto", map[string]any{"remoteMaxPermissionMode": "auto", "permissionModes": all}, nil, nil, "auto"},
		{"ceiling accept-edits", map[string]any{"remoteMaxPermissionMode": "accept-edits", "permissionModes": all}, nil, nil, "accept-edits"},
		{"ceiling read-only", map[string]any{"remoteMaxPermissionMode": "read-only", "permissionModes": all}, nil, nil, "read-only"},
		{"too old for auto", map[string]any{"remoteMaxPermissionMode": "bypass-permissions"}, nil, nil, "accept-edits"},
		{"set in Settings", map[string]any{"remoteMaxPermissionMode": "bypass-permissions", "permissionModes": all}, map[string]string{"PWCODE_PERMISSION_MODE": "read-only"}, nil, "read-only"},
		{"Settings held to the ceiling", map[string]any{"remoteMaxPermissionMode": "accept-edits", "permissionModes": all}, map[string]string{"PWCODE_PERMISSION_MODE": "auto"}, nil, "accept-edits"},
		{"the person's pick", map[string]any{"remoteMaxPermissionMode": "bypass-permissions", "permissionModes": all}, map[string]string{"PWCODE_PERMISSION_MODE": "read-only"}, map[string]any{"pwcodeMode": "bypass-permissions"}, "bypass-permissions"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{script: helloTurn, status: c.status}
			m, base := pwModule(t, f, c.env)
			conv := m.Conv.Create(nil, "")
			startMessage(t, base, conv.ID, "u1", c.chose)
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.created) != 1 || f.created[0]["permissionMode"] != c.want {
				t.Fatalf("made %v, want %v", f.created, c.want)
			}
		})
	}
}

// The composer is told the mode Settings starts new chats in, which it
// shows before its own default.
func TestTheComposerIsToldTheModeSettingsStartsIn(t *testing.T) {
	for _, set := range []string{"", "accept-edits"} {
		local, remote := &fakePW{}, &fakePW{}
		m, base, plat, _ := relayModule(t, local, remote)
		canStart(plat, nil)
		if set != "" {
			m.A.Settings.Update(map[string]any{"pwcodePermissionMode": set})
		}
		out := get(t, base+"/api/chat/pwcode/start")
		if got, _ := out["permissionMode"].(string); got != set {
			t.Errorf("set %q: told %v", set, out["permissionMode"])
		}
	}
}
