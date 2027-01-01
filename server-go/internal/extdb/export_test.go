package extdb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// vecSqlite3 is a gufi_sqlite3 with sqlite-vec, or the test is skipped.
func vecSqlite3(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("STUDIO_GUFI_BIN")
	if dir == "" {
		dir = "/opt/gufi/bin"
	}
	bin := filepath.Join(dir, "gufi_sqlite3")
	if out, err := exec.Command(bin, ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skipf("no gufi_sqlite3 with sqlite-vec in %s", dir)
	}
	return bin
}

// unit is a 384-float vector with a one in dimension d, as JSON.
func unit(d int) string {
	v := make([]string, 384)
	for i := range v {
		v[i] = "0"
	}
	v[d] = "2"
	return "[" + strings.Join(v, ",") + "]"
}

// A folder of a Studio index, as the indexer writes it: entries, words,
// gchunks and a vec0 gvec. Its text and vectors reach the artifact with
// nothing read from the files; vectors are made unit length and keep
// their passages; a second export with nothing changed puts nothing.
func TestExportTree(t *testing.T) {
	bin := vecSqlite3(t)
	ix := filepath.Join(t.TempDir(), "ix")
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o644}, {102, 20, uid, gid, 0o644}})
	sqlText := strings.Join([]string{
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
		"INSERT INTO words VALUES ('101', 'f101', 'the heron colony'), ('102', 'f102', 'kestrel survey');",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"INSERT INTO gchunks VALUES (1, '101', 'f101', 0, 'the heron colony', 'h1'), (2, '101', 'f101', 1, 'second passage', 'h2');",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"INSERT INTO gvec VALUES (1, '" + unit(3) + "'), (2, '" + unit(7) + "');",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('minilm384');",
	}, "\n")
	if out, err := exec.Command(bin, filepath.Join(ix, "db.db"), sqlText).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%s %v", out, err)
	}
	art := filepath.Join(t.TempDir(), "ext-text.db")
	// Text alone, unless vectors are asked for.
	o := ExportOptions{Fsid: "host:/data", Route: func(string) string { return "text" }}
	if st, err := ExportTree(context.Background(), ix, filepath.Join(t.TempDir(), "text.db"), o); err != nil || st.Put != 2 || st.Vectors != 0 {
		t.Fatalf("text alone: %+v %v", st, err)
	}
	o.Vectors = true
	st, err := ExportTree(context.Background(), ix, art, o)
	if err != nil || st.Files != 2 || st.Put != 2 || st.Vectors != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	db, _ := sql.Open("sqlite", "file:"+art+"?mode=ro")
	defer db.Close()
	var extra, content string
	db.QueryRow("SELECT group_concat(DISTINCT extra_info) FROM ext_assets").Scan(&extra)
	if extra != "host:/data" {
		t.Errorf("extra_info %q", extra)
	}
	db.QueryRow("SELECT group_concat(content, '|') FROM (SELECT b.content FROM ext_bm25 b ORDER BY b.inode)").Scan(&content)
	if content != "the heron colony|kestrel survey" {
		t.Errorf("text %q", content)
	}
	rows, err := db.Query("SELECT chunk_id, vector_model_name, vector_native_dimensions, embedding, chunk_content FROM studio_vectors ORDER BY chunk_id")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var id, dims int
		var model, text string
		var emb []byte
		rows.Scan(&id, &model, &dims, &emb, &text)
		var n float64
		hot := -1
		for i := 0; i+4 <= len(emb); i += 4 {
			f := float64(math.Float32frombits(binary.LittleEndian.Uint32(emb[i:])))
			n += f * f
			if f != 0 {
				hot = i / 4
			}
		}
		got = append(got, fmt.Sprintf("%d %s %d %d %.3f %s", id, model, dims, hot, math.Sqrt(n), text))
	}
	rows.Close()
	want := []string{"0 " + DefaultModelName + " 384 3 1.000 the heron colony", "1 " + DefaultModelName + " 384 7 1.000 second passage"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("vectors:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if st, err = ExportTree(context.Background(), ix, art, o); err != nil || st.Put != 0 {
		t.Errorf("again: %+v %v", st, err)
	}
}
