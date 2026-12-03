package libapi

import (
	"path/filepath"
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
