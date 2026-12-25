package updates

import (
	"strings"
	"testing"
)

// While the shared library's index follows its folders' permissions, or
// whether it does is not known, a version without the setting is not
// installed, picked, rolled back to or downloaded: it would open the whole
// library. With the setting off, nothing changes.
func TestNoVersionWithoutTheFolderPermissions(t *testing.T) {
	on := true
	fx := newFixture(t, "macos", "v1.142", nodeLayout)
	fx.u.o.FolderPermissions = func() bool { return on }
	fx.u.o.FirstFolderPermissionsRelease = "v1.141"
	fx.feed.set(fx.rel("v1.141", nodeLayout, relOpts{}), fx.rel("v1.140", nodeLayout, relOpts{}))
	fx.u.Check()

	if code, body := fx.install(map[string]any{"version": "v1.140"}); code != 409 || !strings.Contains(body, "Turn them off first") {
		t.Errorf("picked, before the setting: %d %s", code, body)
	}
	// Downloaded by any other way, it is refused before it is put in.
	rel := fx.u.pickable("v1.140", fx.u.policy().Channel)
	if rel == nil {
		t.Fatal("v1.140 not offered")
	}
	if _, err := fx.u.prepare(*rel, installOpts{allowOlder: true}); err == nil || !isRefused(err) || !strings.Contains(err.Error(), "Turn them off first") {
		t.Errorf("prepared: %v", err)
	}
	fx.u.mu.Lock()
	fx.u.st = status{State: "idle"}
	fx.u.mu.Unlock()

	// One that knows it is installed.
	if code, body := fx.install(map[string]any{"version": "v1.141"}); code != 200 {
		t.Fatalf("picked, with the setting: %d %s", code, body)
	}
	if fx.settle(); fx.versionIn(fx.app) != "v1.141" {
		t.Fatalf("installed %s", fx.versionIn(fx.app))
	}

	// With no release named as the first, none older than this one.
	fx.u.o.FirstFolderPermissionsRelease = ""
	if !fx.u.losesFolderPermissions("v1.141") || fx.u.losesFolderPermissions("v1.142") || fx.u.losesFolderPermissions("v1.143") {
		t.Error("with no first release: only older versions are refused")
	}
	// Off: as before.
	on = false
	if fx.u.losesFolderPermissions("v1.0") {
		t.Error("off, and refused")
	}
}

// Rolling back is refused the same way, and allowed once it is off.
func TestNoRollbackWithoutTheFolderPermissions(t *testing.T) {
	fx := updated(t, "linux")
	on := true
	fx.u.o.FolderPermissions = func() bool { return on }
	fx.u.o.FirstFolderPermissionsRelease = "v1.140"
	if code, body := call(fx, "POST", "/api/updates/rollback", nil); code != 409 || !strings.Contains(body, "v1.139 does not know") {
		t.Fatalf("rollback: %d %s", code, body)
	}
	on = false
	if code, body := call(fx, "POST", "/api/updates/rollback", nil); code != 200 {
		t.Fatalf("rollback, off: %d %s", code, body)
	}
	fx.settle()
}
