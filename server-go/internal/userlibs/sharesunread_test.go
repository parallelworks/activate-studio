package userlibs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The registry of shares records what was opened on the clusters: one the
// Studio cannot read, or that is not a list of shares, is never written
// over and never set aside, and nothing is taken back or removed on it.
func TestSharesNotReadAreNotWrittenOver(t *testing.T) {
	h := newHarness(t, nil)
	h.auth = true
	file := h.m.sharesFile()
	folder := t.TempDir()
	space := libraries.UserDef{ID: "u-space", Label: "space", Site: "cluster-a", State: "ready", SourceRoot: &folder, IndexRoot: &folder, GufiBin: &folder}
	space.Space = &libraries.SpaceInfo{Account: "ada", UID: os.Getuid()}
	h.m.Users.Save("ada", []libraries.UserDef{space})
	refused := func(err error, held string) {
		t.Helper()
		var ae *apierr.Error
		if !errors.As(err, &ae) || ae.Status != 409 || !strings.Contains(ae.Message, "shares.json") {
			t.Errorf("not refused: %v", err)
		}
		os.Chmod(file, 0o600)
		if b, _ := os.ReadFile(file); string(b) != held {
			t.Errorf("written over: %s", b)
		}
		if got, _ := filepath.Glob(filepath.Join(filepath.Dir(file), "unread", "*")); len(got) != 0 {
			t.Errorf("set aside: %v", got)
		}
	}
	add := func([]Share) ([]Share, error) { return []Share{{ID: "s-new"}}, nil }
	for _, held := range []string{`[{"id":"s-1",`, ""} {
		os.WriteFile(file, []byte(held), 0o600)
		refused(h.m.modifyShares(add), held)
		refused(h.m.remove(who{ID: "ada", Auth: true}, "u-space"), held)
		if len(h.m.Users.Load("ada")) != 1 {
			t.Fatal("the space was removed")
		}
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		held := `[{"id":"s-1","owner":"ada","space":"u-space"}]`
		os.WriteFile(file, []byte(held), 0o600)
		os.Chmod(file, 0)
		refused(h.m.modifyShares(add), held)
	}
}

// Sharing, taking a share back and removing a space while the person's
// own list cannot be read are refused as the other changes are, naming
// the file, not answered "no such space" or "no such library".
func TestSharingWhileTheOwnListIsNotReadIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	h := newHarness(t, nil)
	h.auth = true
	folder := t.TempDir()
	space := libraries.UserDef{ID: "u-space", Label: "space", Site: "cluster-a", State: "ready", SourceRoot: &folder, IndexRoot: &folder, GufiBin: &folder}
	space.Space = &libraries.SpaceInfo{Account: "ada", UID: os.Getuid()}
	h.m.Users.Save("ada", []libraries.UserDef{space})
	mine := filepath.Join(h.m.Users.IndexBase, "users", libraries.OwnerHash("ada"), "libraries.json")
	held, _ := os.ReadFile(mine)
	os.Chmod(mine, 0)
	t.Cleanup(func() { os.Chmod(mine, 0o600) })
	ada := who{ID: "ada", Auth: true}
	for name, err := range map[string]error{
		"share":     func() error { _, err := h.m.addShare(t.Context(), ada, "u-space", nil); return err }(),
		"take back": h.m.removeShare(t.Context(), ada, "u-space", "s-1"),
		"remove":    h.m.remove(ada, "u-space"),
	} {
		var ae *apierr.Error
		if !errors.As(err, &ae) || ae.Status != 409 || !strings.Contains(ae.Message, "libraries.json") {
			t.Errorf("%s: %v", name, err)
		}
	}
	os.Chmod(mine, 0o600)
	if b, _ := os.ReadFile(mine); string(b) != string(held) {
		t.Errorf("written over: %s", b)
	}
}
