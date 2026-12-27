package updates

import (
	"encoding/json"
	"regexp"
)

// A desktop app first started from a Preview build begins on the Preview
// channel (docs/UPDATES.md). Releases are numbered so that the version
// says the channel: a Preview is vX.Y.N, a Stable vX.Y (docs/RELEASING.md),
// and a build between releases carries a git describe suffix. Only a data
// folder's first start counts, where no channel was ever chosen; the
// channel is then saved as any choice is, and a Studio used before keeps
// what it has. A Studio people sign in to, one a workflow deploys and one
// in a container start on Stable whatever their build: one person trying a
// Preview there does not move everyone onto Previews.

// previewVersion is a Preview release's version, and nothing else.
var previewVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// PreviewBuild: version is that of a Preview release.
func PreviewBuild(version string) bool { return previewVersion.MatchString(version) }

// desktopApp: this server is one of the desktop apps on a computer of its
// own: the macOS app, or the Linux or Windows payload (the window, or the
// Linux app's browser mode), with nobody signing in, not launched by the
// platform or a workflow, and not in a container.
func (u *Updater) desktopApp() bool {
	if u.hosted() || u.env("STUDIO_HOSTED_UPDATES") == "1" || u.container() {
		return false
	}
	if u.appBundle() != "" {
		return true
	}
	p := u.payload()
	return p != nil && !u.fromWorkflow(p.root)
}

// FirstStart saves the Preview channel where first is true (state.Dir's
// FirstStart, read before the marker is written), the build is a Preview
// and this is a desktop app. Only the channel is saved, which is how
// channelFromInstall knows it: the page saves the whole policy. Preview is
// stored as "prerelease", as the settings route stores it (docs/UPDATES.md).
func (u *Updater) FirstStart(first bool) bool {
	if !first || u.o.Settings == nil {
		return false
	}
	v := u.running().Version
	if !PreviewBuild(v) || !u.desktopApp() {
		return false
	}
	if err := u.o.Settings.Update(map[string]any{"updates": map[string]any{"channel": "prerelease"}}); err != nil {
		u.log("updates: the Preview channel could not be saved at this Studio's first start: " + err.Error())
		return false
	}
	u.log("updates: this Studio was first started from a Preview (" + v + "), so it is on the Preview channel; Settings, Updates changes it")
	return true
}

// channelFromInstall: the saved updates policy is the channel alone, as
// FirstStart saves it; any save from Settings, Updates writes all of it.
func (u *Updater) channelFromInstall() bool {
	if u.o.Settings == nil {
		return false
	}
	raw, ok := u.o.Settings.Saved()["updates"]
	if !ok {
		return false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || len(m) != 1 {
		return false
	}
	ch := string(m["channel"])
	return ch == `"prerelease"` || ch == `"preview"`
}
