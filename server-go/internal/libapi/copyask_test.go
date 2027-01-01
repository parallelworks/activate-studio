//go:build !windows

package libapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// Making a copy library asks only the computer of the location it names:
// a saved location on another computer, whose key is refused, has no login
// from it. An id not in Transfers is still a 400, and asks nobody.
func TestACopyAsksOnlyItsLocationsComputer(t *testing.T) {
	f := newBuildFixture(t)
	logs := filepath.Join(f.dir, "logins")
	os.MkdirAll(logs, 0o755)
	data := filepath.Join(f.dir, "far-data")
	os.MkdirAll(filepath.Join(data, "f"), 0o755)
	// The stand-in for ssh: each login is a line in its computer's file;
	// box.example.com refuses the key, disk.example.com runs the command.
	spawn := filepath.Join(f.dir, "spawn")
	put(t, spawn, "#!/bin/sh\ncase \"$1\" in *box.example.com*) h=box;; *) h=disk;; esac\necho x >> '"+logs+"'/$h\n"+
		"if [ $h = box ]; then echo 'ada@box.example.com: Permission denied (publickey).' >&2; exit 255; fi\nexec bash -c \"$2\"\n")
	os.Chmod(spawn, 0o755)
	t.Setenv("STUDIO_REMOTE_SPAWN", spawn)
	logins := func(h string) int {
		b, _ := os.ReadFile(filepath.Join(logs, h))
		return strings.Count(string(b), "x\n")
	}
	xs := transfers.Of(f.a)
	v, _ := xs.OwnerViewer()
	for _, l := range []transfers.SavedLocation{
		{Label: "File drop", Host: "ada@box.example.com", Root: data},
		{Label: "Lab disk", Host: "ada@disk.example.com", Root: data},
	} {
		if _, err := xs.AddSavedLocation(context.Background(), v, l); err != nil {
			t.Fatal(err)
		}
	}

	code, b := f.call("POST", "/api/libraries/copy", map[string]any{"location": "saved:nowhere", "path": "f"})
	if code != 400 || !strings.Contains(b["error"].(string), "saved:nowhere is not in Transfers") {
		t.Fatalf("an unknown id: %d %v", code, b)
	}
	if logins("box")+logins("disk") != 0 {
		t.Fatalf("an unknown id asked box %d, disk %d", logins("box"), logins("disk"))
	}
	// A folder not there on Lab disk: refused, and only Lab disk's
	// computer was asked.
	code, b = f.call("POST", "/api/libraries/copy", map[string]any{"location": "saved:lab-disk", "path": "nowhere"})
	if code < 400 || logins("disk") == 0 || logins("box") != 0 {
		t.Fatalf("a copy of Lab disk: %d %v; box %d, disk %d", code, b, logins("box"), logins("disk"))
	}
	// File drop's computer refuses: one login there, none at the other.
	disk := logins("disk")
	code, b = f.call("POST", "/api/libraries/copy", map[string]any{"location": "saved:file-drop", "path": "f"})
	if code != 502 || !strings.Contains(b["error"].(string), "Permission denied (publickey)") || logins("box") != 1 || logins("disk") != disk {
		t.Fatalf("a copy of File drop: %d %v; box %d, disk %d more", code, b, logins("box"), logins("disk")-disk)
	}
	if f.library("f") != nil || f.library("nowhere") != nil {
		t.Fatal("a refused copy was kept")
	}
}
