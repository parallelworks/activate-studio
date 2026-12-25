package index

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// The App says whether the shared library's index in use was built with its
// folders' permissions. It is fixed as the Studio starts: a choice saved is
// in use from the next start, on or off.
func TestTheIndexInUseFollowsFolders(t *testing.T) {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	passed(filepath.Dir(f.ix.P.GufiIndex))
	os.Chmod(f.kb, 0o755)
	f.build()
	if f.a.FolderPermissions() {
		t.Fatal("on before anyone turned it on")
	}
	if v := f.accessView(); v.On || v.InUse || v.State != "off" {
		t.Errorf("before: %+v", v)
	}
	f.switchAccess(true, "")
	if f.a.FolderPermissions() || f.ix.FollowsFiles() {
		t.Error("on before the index built with the folders' permissions is in use")
	}
	if v := f.accessView(); !v.On || v.InUse || !v.Moved {
		t.Errorf("saved, not in use yet: %+v", v)
	}
	f = f.started()
	if f.a.FolderState() != app.FoldersOn || !f.ix.FollowsFiles() || f.ix.P.GufiIndex != filepath.Join(f.place(), "kb") {
		t.Errorf("after a start: %v, the index at %s", f.a.FolderState(), f.ix.P.GufiIndex)
	}
	if v := f.accessView(); !v.On || !v.InUse || v.State != "on" {
		t.Errorf("in use: %+v", v)
	}
	f.switchAccess(false, "")
	if !f.a.FolderPermissions() || !f.ix.FollowsFiles() {
		t.Error("off before the plain index is in use")
	}
	f = f.started()
	if f.a.FolderPermissions() || f.ix.FollowsFiles() || f.ix.P.GufiIndex != f.ix.defaultTree() {
		t.Errorf("after a start: %v, the index at %s", f.a.FolderState(), f.ix.P.GufiIndex)
	}
}

// accessView is what GET /api/index/access answers.
func (f *fixture) accessView() accessView {
	f.t.Helper()
	code, _, raw := f.do("GET", "/api/index/access", nil)
	var v accessView
	if code != 200 || json.Unmarshal([]byte(raw), &v) != nil {
		f.t.Fatalf("%d %s", code, raw)
	}
	return v
}

// A Studio one person uses, with no sign-in, is not offered it, and the
// server refuses it.
func TestNotForAStudioOfOne(t *testing.T) {
	f := newFixture(t)
	f.build()
	if v := f.accessView(); v.Why == "" {
		t.Error("offered")
	}
	if code, _, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place(), "confirm": true}); code != 409 {
		t.Errorf("%d %s", code, raw)
	}
	if f.a.FolderPermissions() || exists(f.place()) {
		t.Error("on")
	}
}

// On, the index has a place of its own: none given is refused, with why.
func TestOnWithoutAPlace(t *testing.T) {
	f := newSignedIn(t)
	f.build()
	for _, confirm := range []bool{false, true} {
		code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": "", "confirm": confirm})
		if code != 400 || body["error"] != needsPlace {
			t.Errorf("%d %s", code, raw)
		}
	}
	if _, err := os.Stat(filepath.Join(f.base, "index-access.json")); err == nil {
		t.Error("a choice was saved")
	}
}

// The check says how many folders of the library are closed to some people,
// and who may open the first few: what people lose sight of once it is on.
func TestTheCheckSaysWhoLosesSightOfWhat(t *testing.T) {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	os.MkdirAll(filepath.Join(f.kb, "team", "inner"), 0o755)
	os.MkdirAll(filepath.Join(f.kb, "open"), 0o755)
	os.Chmod(filepath.Join(f.kb, "team"), 0o750)
	// Open by its mode, and closed to one account by its access list.
	os.MkdirAll(filepath.Join(f.kb, "denied"), 0o755)
	if out, err := exec.Command("setfacl", "-m", "u:65534:---", filepath.Join(f.kb, "denied")).CombinedOutput(); err != nil {
		t.Skipf("setfacl: %v %s", err, out)
	}
	// A name that would turn the page's text around.
	odd := "\u202ekcolb"
	os.MkdirAll(filepath.Join(f.kb, odd), 0o750)
	f.build()
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place()})
	check, _ := body["check"].(map[string]any)
	rep, _ := check["report"].(map[string]any)
	if code != 200 || rep == nil {
		t.Fatalf("%d %s", code, raw)
	}
	me, _ := user.Current()
	group, _ := user.LookupGroupId(strconv.Itoa(os.Getgid()))
	shut, _ := rep["shut"].([]any)
	if rep["restricted"] != 3.0 || len(shut) != 3 {
		t.Fatalf("%s", raw)
	}
	byPath := map[string]map[string]any{}
	for _, s := range shut {
		byPath[s.(map[string]any)["path"].(string)] = s.(map[string]any)
	}
	s := byPath["team"]
	if s == nil || fmt.Sprint(s["users"]) != "["+me.Username+"]" || group != nil && fmt.Sprint(s["groups"]) != "["+group.Name+"]" {
		t.Errorf("%v", shut)
	}
	if byPath["denied"] == nil {
		t.Errorf("a folder its access list closes to one account: %v", shut)
	}
	if byPath[`\u202Ekcolb`] == nil || strings.ContainsRune(raw, '\u202e') {
		t.Errorf("a direction character in a name: %v", shut)
	}
	if size, _ := check["size"].(float64); size <= 0 {
		t.Errorf("size %v", check["size"])
	}
}

// With a name service that hangs, the check still answers soon, with the
// accounts by number.
func TestTheCheckWithANameServiceThatHangs(t *testing.T) {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	os.MkdirAll(filepath.Join(f.kb, "team"), 0o750)
	f.build()
	hangs(t)
	t0 := time.Now()
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place()})
	if took := time.Since(t0); code != 200 || took > 8*time.Second {
		t.Fatalf("%d in %s: %s", code, took, raw)
	}
	shut := body["check"].(map[string]any)["report"].(map[string]any)["shut"].([]any)
	if users := fmt.Sprint(shut[0].(map[string]any)["users"]); users != fmt.Sprintf("[%d]", os.Geteuid()) {
		t.Errorf("%s", users)
	}
}
