//go:build !windows

package transfers

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A transfer to or from a folder on a host reaches it with one direct call
// per step, which the person's login shell reads first. People whose login
// shell is csh or tcsh got an "Unmatched" quote error from every step, as the helper
// script runs to several lines: listing, checking, writing and landing all
// work through each login shell installed here (CI installs them all,
// STUDIO_TEST_SHELLS=all).
func TestTransferStepsThroughEachLoginShell(t *testing.T) {
	for _, login := range []string{"bash", "sh", "dash", "zsh", "csh", "tcsh"} {
		p, err := exec.LookPath(login)
		if err != nil {
			if os.Getenv("STUDIO_TEST_SHELLS") == "all" {
				t.Fatalf("%s is not installed, and STUDIO_TEST_SHELLS=all", login)
			}
			t.Logf("%s is not installed here", login)
			continue
		}
		t.Run(login, func(t *testing.T) {
			ctx := context.Background()
			root, _ := tree(t)
			fs := &RemoteFS{R: &localRunner{login: p}, SiteID: "ssh://host-a", Dir: root, Name: "host-a"}
			if _, _, err := fs.List(ctx, "docs", 100); err != nil {
				t.Fatalf("list: %v", err)
			}
			if st, err := fs.Stat(ctx, []string{"top.txt", "docs"}); err != nil || len(st) != 2 {
				t.Fatalf("stat: %v %v", st, err)
			}
			w, err := fs.Walk(ctx, []string{"docs"}, 100)
			if err != nil || len(w.Files) != 3 {
				t.Fatalf("walk: %+v %v", w, err)
			}
			if err := fs.Mkdir(ctx, "in/coming"); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if n, err := fs.Write(ctx, "in/coming/.part-1", strings.NewReader("hello!\n"), 0, 0o644); err != nil || n != 7 {
				t.Fatalf("write: %d %v", n, err)
			}
			if got, err := fs.Land(ctx, []LandPair{{Staged: "in/coming/.part-1", Final: "in/coming/note.txt"}}); err != nil || len(got) != 1 {
				t.Fatalf("land: %v %v", got, err)
			}
			if b, err := os.ReadFile(filepath.Join(root, "in", "coming", "note.txt")); err != nil || string(b) != "hello!\n" {
				t.Fatalf("landed %q %v", b, err)
			}
		})
	}
}
