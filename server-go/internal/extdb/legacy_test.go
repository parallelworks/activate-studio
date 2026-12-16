package extdb

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// names are the tables and views of a database, sorted.
func names(t *testing.T, file string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type IN ('table','view') ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		out = append(out, n)
	}
	return out
}

// LegacyPrefix writes what the Studio wrote before GUFI's common schema
// was offered: an artifact with no vector or metadata tables, a spread
// tree under studio/ with studio.sql, shards named studio_XX_<uid>_<gid>.db
// with the owner's modes and the earlier schema, and no extra_info.
func TestLegacyPrefixIsTheStudiosOwnFormat(t *testing.T) {
	dir := t.TempDir()
	art := filepath.Join(dir, "text.db")
	a, err := CreateAs(art, LegacyPrefix)
	if err != nil {
		t.Fatal(err)
	}
	vec := make([]byte, 384*4)
	if err := a.Put(File{Key: Key{Inode: 101, Mtime: 10}, State: StateText, Reader: "text", Chunks: Split("alpha text", 100),
		Vectors: []Vector{{ChunkID: 0, ModelName: DefaultModelName, Dims: 384, Embedding: vec, Content: "alpha text"}}}); err != nil {
		t.Fatal(err)
	}
	a.Close()
	for _, n := range names(t, art) {
		if n == "studio_vectors" || n == "file_metadata" {
			t.Errorf("the artifact has %s", n)
		}
	}

	s := Spread{Top: filepath.Join(dir, "spread"), Prefix: LegacyPrefix, Fsid: "local"}
	if _, err := LoadSpread(s, art); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Top, "studio.sql")); err != nil {
		t.Error("no studio.sql")
	}
	if _, err := os.Stat(filepath.Join(s.Top, "ext.sql")); err == nil {
		t.Error("an ext.sql in the Studio's own format")
	}
	ix := filepath.Join(dir, "ix")
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o600}})
	// A shard in GUFI's names is not the Studio's own here, and stays.
	os.WriteFile(filepath.Join(ix, "ext_ur.db"), []byte("not ours"), 0o600)
	fs, err := FillShardsWith(s, ix, "", ShardOptions{GufiSqlite3: "/no/gufi_sqlite3"})
	if err != nil || fs.Files != 1 || fs.Shards != 1 || fs.Legacy != 0 || fs.Vectors != 0 {
		t.Fatalf("%+v %v", fs, err)
	}
	shard := "studio_UR_" + itoa(uid) + "_" + itoa(gid) + ".db"
	if got := shardsIn(t, ix); !slices.Equal(got, []string{"ext_ur.db", shard}) {
		t.Fatalf("shards: %v", got)
	}
	if st, _ := os.Stat(filepath.Join(ix, shard)); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if got := texts(t, filepath.Join(ix, shard)); got[101] != "alpha text" {
		t.Errorf("text: %v", got)
	}
	// The shard's schema is the earlier one, LegacySchema, to the table.
	want := filepath.Join(dir, "want.db")
	db, _ := sql.Open("sqlite", want)
	if _, err := db.Exec(LegacySchema); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if got, w := names(t, filepath.Join(ix, shard)), names(t, want); !slices.Equal(got, w) {
		t.Errorf("schema:\n got %v\nwant %v", got, w)
	}
	db, _ = sql.Open("sqlite", "file:"+filepath.Join(ix, shard)+"?mode=ro")
	var extra string
	db.QueryRow("SELECT group_concat(extra_info) FROM ext_assets").Scan(&extra)
	db.Close()
	if extra != "" {
		t.Errorf("extra_info %q", extra)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
