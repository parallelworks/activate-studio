package index

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// Launched with STUDIO_FOLDER_PERMISSIONS=required, a setting that is there
// but cannot be read (mode 000, or what it holds) is never written over by
// turning it on: refused with the file's name and why, and the page offers
// no Turn it on. With no file it is allowed, as before.
func TestRequiredAtLaunchDoesNotWriteOverASettingThatCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	testEnv["STUDIO_FOLDER_PERMISSIONS"] = "required"
	defer delete(testEnv, "STUDIO_FOLDER_PERMISSIONS")
	for _, c := range []struct {
		name, held, why string
		mode            os.FileMode
	}{
		{"not readable", `{"root": "/elsewhere", "on": false}`, "permission denied", 0},
		{"not a setting", `{"on": tru`, "cannot be read", 0o644},
		{"says no folder", `{}`, "does not say which folder it is for", 0o644},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSignedIn(t)
			passed(filepath.Dir(f.kb))
			os.Chmod(f.kb, 0o755)
			file := filepath.Join(f.base, "index-access.json")
			write(t, file, c.held)
			os.Chmod(file, c.mode)
			t.Cleanup(func() { os.Chmod(file, 0o644) })
			g := f.boot(f.kb).settled()
			if g.a.FolderState() != app.FoldersNotKnown {
				t.Fatalf("started: %v", g.a.FolderState())
			}
			if v := g.accessView(); v.CanTurnOn || !v.Unread || !v.Required {
				t.Fatalf("the page offers to turn it on: %+v", v)
			}
			held, _ := os.Stat(file)
			code, _, raw := g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place(), "confirm": true})
			if code != 409 || !strings.Contains(raw, file) || !strings.Contains(raw, c.why) || !strings.Contains(raw, "would write over the setting there") {
				t.Fatalf("turned on: %d %s", code, raw)
			}
			now, _ := os.Stat(file)
			if now.Mode() != held.Mode() || now.ModTime() != held.ModTime() || now.Size() != held.Size() {
				t.Fatal("the setting was written over")
			}
			os.Chmod(file, 0o644)
			if b, _ := os.ReadFile(file); string(b) != c.held {
				t.Fatalf("the setting is now %q", b)
			}

			// Readable now, it is still the setting there: not written
			// over until a start goes by it.
			if c.mode == 0 {
				code, _, raw := g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place(), "confirm": true})
				if code != 409 || !strings.Contains(raw, "can be read now") || !strings.Contains(raw, "Restart the Studio") {
					t.Fatalf("readable now: %d %s", code, raw)
				}
			}
			// With no file, turning it on is allowed, as before.
			os.Remove(file)
			if v := g.accessView(); !v.CanTurnOn {
				t.Fatalf("no file, and no Turn it on: %+v", v)
			}
			g.try(true)
			if h := f.boot(f.kb).settled(); h.a.FolderState() != app.FoldersOn {
				t.Fatalf("turned on with no file: %v %s", h.a.FolderState(), h.ix.unknown)
			}
		})
	}
}
