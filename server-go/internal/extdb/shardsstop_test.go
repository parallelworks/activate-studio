package extdb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A fill whose context has ended (the server stopping) writes no more
// shards and says so: it is not taken for a fill that ended, nor a
// gufi_sqlite3 it killed for a failure to write vectors.
func TestFillShardsStopsWhenItsContextEnds(t *testing.T) {
	art := artifactWith(t, map[Key]string{
		{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}: "kestrel over the moor",
		{Inode: 102, Mtime: 20, ExtraInfo: "fs1"}: "heron by the water",
	})
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	if _, err := LoadSpread(s, art); err != nil {
		t.Fatal(err)
	}
	ix := t.TempDir()
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o600}})
	fakeDir(t, filepath.Join(ix, "b"), uid, gid, [][5]int64{{102, 20, uid, gid, 0o600}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{Ctx: ctx})
	if !errors.Is(err, context.Canceled) || st.Shards != 0 || st.VectorError != "" {
		t.Fatalf("%+v %v", st, err)
	}
	for _, d := range []string{ix, filepath.Join(ix, "b")} {
		if got := shardsIn(t, d); len(got) != 0 {
			t.Errorf("%s: shards written after the stop: %v", d, got)
		}
	}
}
