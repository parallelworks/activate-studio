package libapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/dataless"
	"golang.org/x/sys/unix"
)

// A folder whose files a cloud storage provider keeps online only (here
// the Linux stand-in, an extended attribute) is indexed by name, its text
// read from the files on this computer alone, and its card says how many
// were left; Download reads them too.
func TestOnlineOnlyFilesAreLeftUntilDownloaded(t *testing.T) {
	f := newBuildFixture(t)
	cloud := filepath.Join(f.dir, "Cloud")
	put(t, filepath.Join(cloud, "here.md"), "alpha kept on this computer\n")
	put(t, filepath.Join(cloud, "away.md"), "bravo kept online\n")
	if err := unix.Setxattr(filepath.Join(cloud, "away.md"), "user.studio.test-dataless", []byte("1"), 0); err != nil {
		t.Skipf("no user extended attributes here: %v", err)
	}
	t.Setenv(dataless.MarkEnv, "user.studio.test-dataless")
	code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": cloud, "label": "Cloud", "depth": "text"})
	if code != 200 {
		t.Fatalf("build: %d %v", code, r)
	}
	id := r["library"].(map[string]any)["id"].(string)
	b := f.waitReady(id)["build"].(map[string]any)
	if b["state"] != "ready" || b["onlineOnly"] != float64(1) || b["download"] != nil {
		t.Fatalf("%v", b)
	}
	if got := f.hits("alpha", id); len(got) != 1 {
		t.Fatalf("alpha: %v", got)
	}
	if got := f.hits("bravo", id); len(got) != 0 {
		t.Fatalf("the online only file was read: %v", got)
	}
	code, r = f.call("PUT", "/api/libraries/"+id+"/download", map[string]any{"download": true})
	if code != 200 || r["job"] == nil {
		t.Fatalf("download: %d %v", code, r)
	}
	b = f.waitReady(id)["build"].(map[string]any)
	if b["download"] != true || b["onlineOnly"] != nil {
		t.Fatalf("%v", b)
	}
	if got := f.hits("bravo", id); len(got) != 1 {
		t.Fatalf("bravo after download: %v", got)
	}
	if code, _ := f.call("PUT", "/api/libraries/"+id+"/download", map[string]any{"download": "yes"}); code != 400 {
		t.Fatalf("a bad value: %d", code)
	}
	if code, _ := f.call("PUT", "/api/libraries/no-such/download", map[string]any{"download": true}); code != 404 {
		t.Fatalf("no such library: %d", code)
	}
}

// A library of a cloud storage provider's folder keeps its download switch
// with nothing online only, either way, and turned back on reads what is
// online only again. Its card names the documents it could not read, with
// why: one kept behind a password, one whose download failed (the
// stand-in's Unavailable).
func TestCloudFolderSwitchAndUnreadFiles(t *testing.T) {
	f := newBuildFixture(t)
	cloud := filepath.Join(f.dir, "Library", "CloudStorage", "OneDrive-Contoso")
	put(t, filepath.Join(cloud, "here.md"), "alpha kept on this computer\n")
	put(t, filepath.Join(cloud, "gone.md"), "bravo the provider cannot send\n")
	locked, err := os.ReadFile(filepath.Join("..", "extract", "testdata", "locked", "locked.docx"))
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(cloud, "Finance", "locked.docx"), string(locked))
	mark := func(name, v string) {
		t.Helper()
		if err := unix.Setxattr(filepath.Join(cloud, name), "user.studio.test-dataless", []byte(v), 0); err != nil {
			t.Skipf("no user extended attributes here: %v", err)
		}
	}
	mark("gone.md", dataless.Unavailable)
	t.Setenv(dataless.MarkEnv, "user.studio.test-dataless")
	code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": cloud, "label": "OneDrive", "depth": "text"})
	if code != 200 {
		t.Fatalf("build: %d %v", code, r)
	}
	id := r["library"].(map[string]any)["id"].(string)
	unread := func(b map[string]any) string {
		var out []string
		for _, u := range asList(b["unreadFiles"]) {
			m := u.(map[string]any)
			out = append(out, m["path"].(string)+": "+m["reason"].(string))
		}
		return strings.Join(out, "; ")
	}
	b := f.waitReady(id)["build"].(map[string]any)
	if b["cloud"] != true || b["onlineOnly"] != float64(1) || b["unread"] != float64(1) || unread(b) != "Finance/locked.docx: password protected" {
		t.Fatalf("%v", b)
	}
	// Downloading: the file the provider cannot send is named too.
	if code, r = f.call("PUT", "/api/libraries/"+id+"/download", map[string]any{"download": true}); code != 200 || r["job"] == nil {
		t.Fatalf("download: %d %v", code, r)
	}
	b = f.waitReady(id)["build"].(map[string]any)
	if b["download"] != true || b["onlineOnly"] != nil || unread(b) != "Finance/locked.docx: password protected; gone.md: could not be downloaded from the provider" {
		t.Fatalf("%v", b)
	}
	// The provider sends it after all; then downloads stop, with nothing
	// online only: the switch is still offered (cloud), off.
	unix.Removexattr(filepath.Join(cloud, "gone.md"), "user.studio.test-dataless")
	f.call("POST", "/api/libraries/"+id+"/rebuild", nil)
	f.waitReady(id)
	if code, r = f.call("PUT", "/api/libraries/"+id+"/download", map[string]any{"download": false}); code != 200 || r["job"] != nil {
		t.Fatalf("stop: %d %v", code, r)
	}
	b = r["library"].(map[string]any)["build"].(map[string]any)
	if b["cloud"] != true || b["download"] != nil || b["onlineOnly"] != nil || b["unread"] != float64(1) {
		t.Fatalf("%v", b)
	}
	if got := f.hits("bravo", id); len(got) != 1 {
		t.Fatalf("bravo once downloaded: %v", got)
	}
	// A file goes online only; the next pass leaves it, and turning
	// downloads on again reads it.
	put(t, filepath.Join(cloud, "new.md"), "charlie in the cloud\n")
	mark("new.md", "1")
	f.call("POST", "/api/libraries/"+id+"/rebuild", nil)
	if b = f.waitReady(id)["build"].(map[string]any); b["onlineOnly"] != float64(1) || len(f.hits("charlie", id)) != 0 {
		t.Fatalf("%v", b)
	}
	if code, r = f.call("PUT", "/api/libraries/"+id+"/download", map[string]any{"download": true}); code != 200 || r["job"] == nil {
		t.Fatalf("download again: %d %v", code, r)
	}
	f.waitReady(id)
	if got := f.hits("charlie", id); len(got) != 1 {
		t.Fatalf("charlie after download: %v", got)
	}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}
