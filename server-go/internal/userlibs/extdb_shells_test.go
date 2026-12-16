//go:build !windows

package userlibs

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A person's space on the Studio's cluster, reached over pw ssh with their
// own key and their login shell (bash, tcsh): a build with the GUFI preview
// off writes the Studio's format; Write now converts it there as them; its
// next build with the preview off again writes GUFI's format; and a new one
// with the preview on is written so from the first.
func TestRemoteBuildInGUFIFormatEachLoginShell(t *testing.T) {
	bin := extGufi(t)
	for _, sh := range []string{"bash", "tcsh"} {
		t.Run(sh, func(t *testing.T) {
			p := shellPath(t, sh)
			if p == "" {
				t.Skipf("%s is not installed here", sh)
			}
			b := newPlatformBed(t)
			if !b.gufi {
				t.Skip("GUFI not installed")
			}
			b.cfg.Account("bob").Shell = p
			b.save()
			b.as("bob")
			preview := false
			b.m.ExtPreview = func() bool { return preview }
			defOf := func(id string) libraries.UserDef {
				for _, d := range b.m.Users.Load("bob") {
					if d.ID == id {
						return d
					}
				}
				t.Fatalf("no %s", id)
				return libraries.UserDef{}
			}
			writeNow := func(id string) error {
				return b.m.ConvertRemote(auth.WithUser(httptest.NewRequest("POST", "/api/extdb/"+id+"/write", nil), b.user), id)
			}
			write(t, filepath.Join(b.homes, "bob", "work", "notes", "heron.md"), "the heron colony nests by the river\n")

			made := b.post("/api/user-libraries/space", map[string]any{"cluster": homeShort, "sourceRoot": "~/work", "create": true, "depth": "text"})
			noLeak(t, "bob", made, "build")
			if made.Status != 200 {
				t.Fatalf("build: %d %v", made.Status, made.Body)
			}
			id := made.Body["id"].(string)
			l := b.waitFor(id)
			eq(t, []any{l["state"], l["fullText"]}, []any{"ready", true}, "built")
			root := l["indexRoot"].(string)
			if !strings.HasPrefix(root, filepath.Join(b.homes, "bob")) {
				t.Fatalf("index %s is not in bob's home", root)
			}
			if tabs := studioTables(t, bin, root); len(tabs["."]) == 0 {
				t.Fatalf("the Studio's tables: %v", tabs)
			}
			if d := defOf(id); d.Ext != nil {
				t.Errorf("off: %+v", d.Ext)
			}

			preview = true
			if err := writeNow(id); err != nil {
				t.Fatal(err)
			}
			l = b.waitFor(id)
			eq(t, []any{l["state"], l["error"]}, []any{"ready", nil}, "written")
			d := defOf(id)
			if d.Ext == nil || d.Ext.Format != "ext" || !d.Ext.Converted || d.Ext.Files == 0 || d.Ext.Why != "" {
				t.Fatalf("written: %+v", d.Ext)
			}
			if tabs := studioTables(t, bin, root); len(tabs) != 0 {
				t.Errorf("the Studio's tables are left: %v", tabs)
			}
			if len(shardsUnder(root)) == 0 {
				t.Error("no shards")
			}
			files := d.Ext.Files

			preview = false
			write(t, filepath.Join(b.homes, "bob", "work", "notes", "kestrel.md"), "kestrel survey\n")
			if r := b.post("/api/user-libraries/"+id+"/refresh", map[string]any{}); r.Status != 200 {
				t.Fatalf("refresh: %v", r.Body)
			}
			l = b.waitFor(id)
			eq(t, l["state"], "ready", "rebuilt")
			if d := defOf(id); d.Ext == nil || d.Ext.Format != "ext" || d.Ext.Files != files+1 {
				t.Fatalf("rebuilt: %+v", d.Ext)
			}
			if tabs := studioTables(t, bin, root); len(tabs) != 0 {
				t.Errorf("rebuilt with the Studio's tables: %v", tabs)
			}
			for _, e := range b.sessionsBy("bob") {
				if e.As != "bob" || e.Site != homeCluster {
					t.Errorf("session %+v", e)
				}
			}
		})
	}
}
