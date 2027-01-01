package libapi

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// shardFiles is each shard of an index and its file's facts.
func shardFiles(t *testing.T, tree string) map[string]os.FileInfo {
	t.Helper()
	out := map[string]os.FileInfo{}
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && extName.MatchString(d.Name()) {
			if fi, e := os.Stat(p); e == nil {
				out[p] = fi
			}
		}
		return nil
	})
	return out
}

// A write cut after its shards are in place (a crash, here) leaves them;
// the next Write now keeps them, proven whole and what it would write,
// and finishes the write: the Studio's tables go and search reads the
// shards. (Its library has no vectors; the extdb tests prove those.)
func TestExtdbWriteNowKeepsTheShardsACutWriteLeft(t *testing.T) {
	unsetVectorsEnv(t)
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "papers")
	for i := range 4 {
		put(t, filepath.Join(src, fmt.Sprintf("d%d", i), "note.txt"), fmt.Sprintf("field note %d on the kestrel survey", i))
	}
	put(t, filepath.Join(src, "heron.txt"), "the grey heron colony")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	tree := f.library(id)["indexRoot"].(string)

	f.setPreview(true)
	cut := make(chan struct{})
	extWriteStep = func(step string) {
		if step == "filled" {
			close(cut)
			runtime.Goexit()
		}
	}
	t.Cleanup(func() { extWriteStep = func(string) {} })
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, r)
	}
	select {
	case <-cut:
	case <-time.After(60 * time.Second):
		t.Fatal("the write did not reach its shards")
	}
	extWriteStep = func(string) {}
	for f.s.builds.extWriting(id) {
		time.Sleep(10 * time.Millisecond)
	}
	before := shardFiles(t, tree)
	if len(before) < 5 {
		t.Fatalf("the cut write left %d shards", len(before))
	}
	if st := f.extStatus(id); st["format"] != "studio" {
		t.Fatalf("after the cut: %v", st)
	}

	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now again: %d %v", code, r)
	}
	st := f.writeEnded(id)
	if st["format"] != "ext" || st["error"] != nil {
		t.Fatalf("after Write now: %v", st)
	}
	after := shardFiles(t, tree)
	for p, fi := range before {
		if a, ok := after[p]; !ok || !os.SameFile(a, fi) {
			t.Errorf("%s written again", p)
		}
	}
	if len(after) != len(before) {
		t.Errorf("shards %d, were %d", len(after), len(before))
	}
	want := fmt.Sprintf("%d of its %d shards were already in place, whole and as they would be written; kept", len(before), len(before))
	if log := f.s.builds.ix().Log.Tail(80); !strings.Contains(log, want) {
		t.Errorf("log lacks %q:\n%s", want, log)
	}
	if got := f.hits("heron", id); !slices.Equal(got, []string{"heron.txt"}) {
		t.Fatalf("search: %v", got)
	}
}
