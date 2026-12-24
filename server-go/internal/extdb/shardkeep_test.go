package extdb

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// shardIn is d's one shard, as vecTree's folders hold one each.
func shardIn(t *testing.T, ix, d string) string {
	t.Helper()
	got := shardsIn(t, filepath.Join(ix, d))
	if len(got) != 1 {
		t.Fatalf("%s: shards %v", d, got)
	}
	return filepath.Join(ix, d, got[0])
}

func execShard(t *testing.T, shard, stmt string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(shard, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(stmt); err != nil {
		t.Fatalf("%s: %v", stmt, err)
	}
}

// With Keep, a fill keeps each shard already in place that is whole and
// holds what it would write now, and writes every other again: one torn,
// one short of a file, one whose file's text changed in the spread tree,
// one whose mode changed, one beside a shard no file needs, one whose
// vector's bytes changed in it, one whose vector changed in the spread
// tree since (its count the same in both). Without Keep,
// it writes them all, as before.
func TestFillShardsKeepsOnlyProvenShards(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 10)
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin}); err != nil || st.Vectors != 10 {
		t.Fatalf("first fill: %+v %v", st, err)
	}
	clean := shardFacts(t, ix)

	// d01: torn, as a power cut after its rename but not its sync never
	// leaves (it is synced first), and as a disk may.
	f, _ := os.OpenFile(shardIn(t, ix, "d01"), os.O_WRONLY, 0)
	f.WriteAt(make([]byte, 4096), 4096)
	f.Close()
	// d02: one file's records gone from it.
	execShard(t, shardIn(t, ix, "d02"), "DELETE FROM ext_assets WHERE inode = '1005'")
	// d03: its first file's text changed in the spread tree since.
	sp, err := openShard(s.Path(1006), false, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec("UPDATE ext_bm25 SET content = 'heron colony moved' WHERE inode = '1006' OR inode = 1006"); err != nil {
		t.Fatal(err)
	}
	sp.Close()
	// d04: its mode changed.
	fi, _ := os.Stat(shardIn(t, ix, "d04"))
	d04Mode := fi.Mode().Perm()
	os.Chmod(shardIn(t, ix, "d04"), d04Mode|0o040)
	// d05: a shard no file needs beside its own.
	extra := filepath.Join(ix, "d05", "ext_99999_99999.db")
	data, _ := os.ReadFile(shardIn(t, ix, "d05"))
	os.WriteFile(extra, data, 0o644)
	// d08: its first vector's first float changed in it.
	execShard(t, shardIn(t, ix, "d08"), "UPDATE ext_vectors_vector_chunks00 SET vectors = x'0000803f' || substr(vectors, 5)")
	// d09: its first file's vector changed in the spread tree since.
	sp, err = openShard(s.Path(1018), false, false)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := sp.Exec("UPDATE studio_vectors SET embedding = x'0000803f' || substr(embedding, 5) WHERE asset_id IN (SELECT asset_id FROM ext_assets WHERE inode = '1018' OR inode = 1018)"); err != nil {
		t.Fatal(err)
	} else if n, _ := res.RowsAffected(); n == 0 {
		t.Fatal("d09: no vector changed in the spread tree")
	}
	sp.Close()

	before := map[string]os.FileInfo{}
	for p := range clean {
		before[p] = statOf(t, p)
	}
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin, Keep: true})
	if err != nil || st.Shards != 10 || st.Vectors != 10 || st.Reused != 3 {
		t.Fatalf("fill with Keep: %+v %v", st, err)
	}
	for p := range clean {
		d := filepath.Base(filepath.Dir(p))
		kept := os.SameFile(statOf(t, p), before[p])
		want := d == "d00" || d == "d06" || d == "d07"
		if kept != want {
			t.Errorf("%s: kept %v, want %v", d, kept, want)
		}
	}
	if _, err := os.Stat(extra); err == nil {
		t.Error("the shard no file needs was left")
	}
	got := shardFacts(t, ix)
	if factsList(got) != factsList(clean) {
		t.Errorf("after the fill:\n%s\nwant\n%s", factsList(got), factsList(clean))
	}
	if fi, _ := os.Stat(shardIn(t, ix, "d04")); fi.Mode().Perm() != d04Mode {
		t.Errorf("d04's mode: %v, want %v", fi.Mode(), d04Mode)
	}

	// Without Keep every shard is written again.
	for p := range clean {
		before[p] = statOf(t, p)
	}
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin}); err != nil || st.Reused != 0 {
		t.Fatalf("fill without Keep: %+v %v", st, err)
	}
	for p := range clean {
		if os.SameFile(statOf(t, p), before[p]) {
			t.Errorf("%s kept without Keep", p)
		}
	}
}

// A shard written without vectors (no gufi_sqlite3 then) is not kept by a
// fill that would give it them.
func TestFillShardsKeepWritesVectorsAShardLacks(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 2)
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{}); err != nil || st.Vectors != 0 {
		t.Fatalf("text alone: %+v %v", st, err)
	}
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin, Keep: true})
	if err != nil || st.Reused != 0 || st.Vectors != 2 {
		t.Fatalf("with vectors: %+v %v", st, err)
	}
}

// A shard whose ext_vectors or ext_vectors_v is declared otherwise than
// VectorsSchema declares them now is not kept, its rows the same: d01 with
// a view as an earlier schema had it (no asset_route), d02 with its
// inodes declared INTEGER in ext_vectors. Nor is d03, with a vector
// marked live in its chunk that no row names, nor d04, with a vector's
// passage changed in it (its text the same in ext_bm25).
func TestFillShardsKeepWritesAShardDeclaredOrHeldOtherwise(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 5)
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin}); err != nil || st.Vectors != 5 {
		t.Fatalf("first fill: %+v %v", st, err)
	}
	clean := shardFacts(t, ix)
	view := "DROP VIEW ext_vectors_v; CREATE VIEW ext_vectors_v AS SELECT s.inode,s.mtime,s.extra_info,s.outer_file_uuid,s.asset_id,s.embedding_id,s.chunk_id," +
		"s.vector_mechanism,s.vector_model_name,s.vector_native_dimensions,s.vector_stored_dimensions,s.page_number,s.audio_start_sec,s.video_start_sec,s.video_end_sec," +
		"s.chunk_content,s.chunk_prefix,s.chunk_overlap,s.embedding,a.component_type,a.member_path_json,a.file_metadata,a.indexing_provenance,a.mimetype " +
		"FROM ext_vectors s JOIN ext_assets a ON s.asset_id=a.asset_id AND s.outer_file_uuid=a.outer_file_uuid;"
	if out, err := exec.Command(bin, shardIn(t, ix, "d01"), view).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("d01's view: %s %v", out, err)
	}
	execShard(t, shardIn(t, ix, "d02"), "PRAGMA writable_schema = ON; UPDATE sqlite_master SET sql = replace(sql, 'inode TEXT', 'inode INTEGER') WHERE name = 'ext_vectors'")
	execShard(t, shardIn(t, ix, "d03"), "UPDATE ext_vectors_chunks SET validity = x'07' WHERE validity = x'03'")
	// value09 is chunk_content, the tenth + column (vectors.sql).
	execShard(t, shardIn(t, ix, "d04"), "UPDATE ext_vectors_auxiliary SET value09 = 'heron colony moved' WHERE rowid = 1")
	for _, d := range []string{"d01", "d02", "d03", "d04"} {
		db, err := sql.Open("sqlite", sqliteuri.File(shardIn(t, ix, d), "mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		var check string
		var live, moved int
		err = db.QueryRow("PRAGMA quick_check").Scan(&check)
		db.QueryRow("SELECT count(*) FROM ext_vectors_chunks WHERE validity = x'07'").Scan(&live)
		db.QueryRow("SELECT count(*) FROM ext_vectors_auxiliary WHERE value09 = 'heron colony moved'").Scan(&moved)
		db.Close()
		if d == "d03" && live != 1 {
			t.Fatal("d03: no third vector marked live")
		}
		if d == "d04" && moved != 1 {
			t.Fatal("d04: no passage changed")
		}
		if err != nil || check != "ok" {
			t.Fatalf("%s is not whole: %s %v", d, check, err)
		}
	}
	if facts := shardFacts(t, ix); factsList(facts) != factsList(clean) {
		t.Fatalf("the changes changed a shard's rows:\n%s\nwant\n%s", factsList(facts), factsList(clean))
	}
	before := map[string]os.FileInfo{}
	for p := range clean {
		before[p] = statOf(t, p)
	}
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin, Keep: true})
	if err != nil || st.Shards != 5 || st.Vectors != 5 || st.Reused != 1 {
		t.Fatalf("fill with Keep: %+v %v", st, err)
	}
	for p := range clean {
		d := filepath.Base(filepath.Dir(p))
		if kept := os.SameFile(statOf(t, p), before[p]); kept != (d == "d00") {
			t.Errorf("%s: kept %v", d, kept)
		}
	}
	table, view := vectorsWant(8)
	for _, d := range []string{"d01", "d02"} {
		db, err := sql.Open("sqlite", sqliteuri.File(shardIn(t, ix, d), "mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		_, vectors, err := shardSchema(db)
		db.Close()
		if err != nil || vectors["ext_vectors"] != table || vectors["ext_vectors_v"] != view {
			t.Errorf("%s after the fill: %q %q %v", d, vectors["ext_vectors"], vectors["ext_vectors_v"], err)
		}
	}
}
