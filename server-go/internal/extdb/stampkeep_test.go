package extdb

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/dbstamp"
)

// Shards stamped with their db.db's build are kept like any other, and a
// folder indexed again (a new build, whose stamp names no shards yet)
// has its kept shard stamped with the new build and named again.
func TestFillShardsKeepStampsKeptShards(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 2)
	for _, d := range []string{"d00", "d01"} {
		if err := dbstamp.Write(filepath.Join(ix, d, "db.db"), dbstamp.Stamp{Build: 7}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin}); err != nil {
		t.Fatal(err)
	}
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin, Keep: true}); err != nil || st.Reused != 2 {
		t.Fatalf("stamped shards not kept: %+v %v", st, err)
	}

	db01 := filepath.Join(ix, "d01", "db.db")
	if err := dbstamp.Write(db01, dbstamp.Stamp{Build: 8}); err != nil {
		t.Fatal(err)
	}
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin, Keep: true}); err != nil || st.Reused != 2 {
		t.Fatalf("fill after d01 was indexed again: %+v %v", st, err)
	}
	shard := shardIn(t, ix, "d01")
	if got, ok, err := dbstamp.Read(db01); err != nil || !ok || !slices.Equal(got.Ext, []string{filepath.Base(shard)}) {
		t.Errorf("d01's db.db names %+v (%v %v), want its shard %s", got, ok, err, filepath.Base(shard))
	}
	if got, ok, err := dbstamp.Read(shard); err != nil || !ok || got.Build != 8 {
		t.Errorf("d01's shard: %+v %v %v, want build 8", got, ok, err)
	}
}
