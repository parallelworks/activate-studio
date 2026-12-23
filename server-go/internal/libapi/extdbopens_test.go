package libapi

import (
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
)

// The Studio's own write of a tree with nothing changed keeps every
// folder's shards as they are and counts them, as it always has: its
// shards step opens the db.db of no folder with shards, and each shard once. The converter's check
// (a db.db and every record read for each folder) is not its.
func TestExtdbOwnWriteOfAnUnchangedTreeOpensEachShardOnce(t *testing.T) {
	if out, err := exec.Command(filepath.Join(testGufi, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skip("no gufi_sqlite3 with sqlite-vec")
	}
	unsetVectorsEnv(t)
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "papers")
	put(t, filepath.Join(src, "a", "okapi.md"), "# Okapi\n\nnotes on the okapi enclosure\n")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	put(t, filepath.Join(src, "c", "d", "heron.md"), "the grey heron colony by the river")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	tree := f.library(id)["indexRoot"].(string)
	f.setPreview(true)
	write := func() map[string]any {
		t.Helper()
		before := f.extStatus(id)["writtenAt"]
		if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
			t.Fatalf("write now: %d %v", code, b)
		}
		for range 300 {
			if st := f.waitExtWrite(id); st["writtenAt"] != before {
				return st
			}
		}
		t.Fatal("the write did not end")
		return nil
	}
	if st := write(); st["files"] != float64(3) || st["error"] != nil || st["extOnly"] != true {
		t.Fatalf("first write: %v", st)
	}
	var shards []string
	filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && extdb.ShardPattern(extdb.Prefix).MatchString(d.Name()) {
			shards = append(shards, p)
		}
		return nil
	})
	if len(shards) == 0 {
		t.Fatal("no shards after the first write")
	}

	var mu sync.Mutex
	opened := map[string]int{}
	extdb.OpenedForTest = func(p string) {
		mu.Lock()
		opened[p]++
		mu.Unlock()
	}
	defer func() { extdb.OpenedForTest = nil }()
	if st := write(); st["files"] != float64(3) || st["error"] != nil {
		t.Fatalf("second write: %v", st)
	}
	extdb.OpenedForTest = nil
	mu.Lock()
	defer mu.Unlock()
	// A folder with no file has no shard, so it is written each time, as
	// always; one with shards has its db.db left unread.
	withShards := map[string]bool{}
	for _, s := range shards {
		withShards[filepath.Dir(s)] = true
	}
	for p, n := range opened {
		if filepath.Base(p) == "db.db" && withShards[filepath.Dir(p)] {
			t.Errorf("the shards step opened %s %d times", p, n)
		}
	}
	for _, s := range shards {
		if opened[s] != 1 {
			t.Errorf("%s opened %d times, want once", s, opened[s])
		}
	}
}
