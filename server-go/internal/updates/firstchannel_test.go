package updates

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// savedUpdates is the updates policy as settings.json has it, nil with no
// file or no such key.
func (fx *fixture) savedUpdates() map[string]any {
	fx.t.Helper()
	b, err := os.ReadFile(filepath.Join(fx.data, "index", "settings.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		fx.t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		fx.t.Fatal(err)
	}
	var u map[string]any
	if raw, ok := m["updates"]; ok {
		json.Unmarshal(raw, &u)
	}
	return u
}

// desktop is a fixture for one of the desktop apps, as it runs on a
// computer of its own: no sign-in, no platform, no container.
func desktop(t *testing.T, kind, version string) *fixture {
	flavor := "linux"
	if kind == "mac" {
		flavor = "macos"
	}
	fx := newFixture(t, flavor, version, goLayout)
	fx.u.o.Container = func() bool { return false }
	switch kind {
	case "window":
		fx.inLoop("window")
	case "browser":
		fx.inLoop("")
	}
	return fx
}

// A desktop app whose first start on a data folder is a Preview build
// starts on Preview, and Settings, Updates can say why until the updates
// policy is saved.
func TestAPreviewBuildStartsAFreshDesktopAppOnPreview(t *testing.T) {
	for _, kind := range []string{"window", "browser", "mac"} {
		t.Run(kind, func(t *testing.T) {
			fx := desktop(t, kind, "v2.5.1")
			if !fx.u.FirstStart(true) {
				t.Fatal("FirstStart(true) saved no channel")
			}
			if got := fx.u.policy().Channel; got != "preview" {
				t.Fatalf("channel = %q, want preview", got)
			}
			if got := fx.savedUpdates(); len(got) != 1 || got["channel"] != "prerelease" {
				t.Fatalf("settings.json updates = %v, want only the channel, Preview (prerelease)", got)
			}
			if !fx.u.Status().ChannelFromInstall {
				t.Fatal("status does not say the channel came from the install")
			}
			// The page saves the whole policy on any change in Updates.
			if err := fx.u.o.Settings.Update(map[string]any{"updates": map[string]any{"check": true, "install": "manual", "channel": "preview"}}); err != nil {
				t.Fatal(err)
			}
			if fx.u.Status().ChannelFromInstall {
				t.Fatal("status still says the channel came from the install after the policy was saved")
			}
			if got := fx.u.policy().Channel; got != "preview" {
				t.Fatalf("channel after the save = %q, want preview", got)
			}
		})
	}
}

// A Stable build, a development build and any start after the first keep
// what a Studio has today.
func TestOnlyAPreviewBuildsFirstStartChangesTheChannel(t *testing.T) {
	cases := []struct {
		name, version string
		first         bool
	}{
		{"a Stable build", "v2.5", true},
		{"a development build", "dev", true},
		{"a build between releases", "v2.5.1-3-gabc1234", true},
		{"a Preview build on a folder used before", "v2.5.1", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := desktop(t, "window", c.version)
			if fx.u.FirstStart(c.first) {
				t.Fatal("FirstStart saved a channel")
			}
			if got := fx.u.policy().Channel; got != "stable" {
				t.Fatalf("channel = %q, want stable", got)
			}
			if got := fx.savedUpdates(); got != nil {
				t.Fatalf("settings.json updates = %v, want none written", got)
			}
			if fx.u.Status().ChannelFromInstall {
				t.Fatal("status says the channel came from the install")
			}
		})
	}
}

// One person trying a Preview on a Studio others use, or one a workflow or
// a container runs, does not move it onto Previews: it starts on Stable.
func TestAPreviewBuildKeepsSharedAndDeployedStudiosOnStable(t *testing.T) {
	cases := []struct {
		name string
		set  func(fx *fixture)
	}{
		{"sign-in on", func(fx *fixture) { fx.u.o.AuthEnabled = true }},
		{"sign-in on in the window", func(fx *fixture) { fx.inLoop("window"); fx.u.o.AuthEnabled = true }},
		{"a workflow deployment", func(fx *fixture) {
			fx.inLoop("")
			write(fx.t, filepath.Join(filepath.Dir(fx.app), ".bundle"), "linux\n", 0o644)
		}},
		{"a workflow deployment the platform names", func(fx *fixture) {
			fx.inLoop("")
			fx.setenv("PW_PLATFORM_HOST", "platform.example.com")
		}},
		{"a workflow deployment from before run loops", func(fx *fixture) { fx.setenv("STUDIO_HOSTED_UPDATES", "1") }},
		{"a container", func(fx *fixture) { fx.u.o.Container = func() bool { return true } }},
	}
	// The same payload on its own does start on Preview, so each case
	// stays on Stable for its own reason.
	control := newFixture(t, "linux", "v2.5.1", goLayout)
	control.u.o.Container = func() bool { return false }
	control.inLoop("")
	if !control.u.FirstStart(true) {
		t.Fatal("the payload on its own did not start on Preview")
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newFixture(t, "linux", "v2.5.1", goLayout)
			fx.u.o.Container = func() bool { return false }
			fx.inLoop("")
			c.set(fx)
			if fx.u.FirstStart(true) {
				t.Fatal("FirstStart saved a channel")
			}
			if got := fx.u.policy().Channel; got != "stable" {
				t.Fatalf("channel = %q, want stable", got)
			}
			if got := fx.savedUpdates(); got != nil {
				t.Fatalf("settings.json updates = %v, want none written", got)
			}
		})
	}
}
