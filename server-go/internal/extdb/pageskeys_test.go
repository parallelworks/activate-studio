package extdb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// In GUFI's format a scanned document read in part says so in its
// JSON: its page count in file_metadata and the pages not read in
// indexing_provenance, taken from the folder's pages table. A file read
// whole has exactly the JSON it had, with no key more. An artifact an
// earlier Studio wrote, whose index had no pages table, gets the record
// at the next write, for that file alone, and then puts nothing more.
func TestExportSaysThePagesNotRead(t *testing.T) {
	ix := filepath.Join(t.TempDir(), "ix")
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o644}, {102, 20, uid, gid, 0o644}})
	db, err := sql.Open("sqlite", filepath.Join(ix, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)",
		"INSERT INTO words VALUES ('101', 'f101', 'the heron colony, page one'), ('102', 'f102', 'kestrel survey')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	art := filepath.Join(t.TempDir(), "ext-text.db")
	o := ExportOptions{Fsid: "host:/data", Route: func(string) string { return "pdf" }}
	if st, err := ExportTree(context.Background(), ix, art, o); err != nil || st.Put != 2 {
		t.Fatalf("as an earlier Studio wrote it: %+v %v", st, err)
	}
	for _, q := range []string{
		"CREATE TABLE studio_pages (tinode TEXT, fname TEXT, pages INTEGER, unread INTEGER, record TEXT)",
		"INSERT INTO studio_pages VALUES ('101', 'f101', 180, 150, '<!-- studio pages 180, not read: p31-180 -->')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	if st, err := ExportTree(context.Background(), ix, art, o); err != nil || st.Put != 1 {
		t.Fatalf("with the pages table: %+v %v", st, err)
	}
	if st, err := ExportTree(context.Background(), ix, art, o); err != nil || st.Put != 0 {
		t.Fatalf("again: %+v %v", st, err)
	}
	out, _ := sql.Open("sqlite", "file:"+art+"?mode=ro")
	defer out.Close()
	rows, err := out.Query("SELECT inode, file_metadata, indexing_provenance FROM ext_assets ORDER BY inode")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	for rows.Next() {
		var ino, meta, prov string
		rows.Scan(&ino, &meta, &prov)
		got[ino] = [2]string{meta, prov}
	}
	rows.Close()
	partial, whole := got["101"], got["102"]
	if !strings.Contains(partial[0], `"pages":180`) || !strings.Contains(partial[1], `"text_pages":{"not_read":"31-180 (page limit)","unread":150}`) {
		t.Errorf("read in part: %q", partial)
	}
	if !strings.HasPrefix(whole[0], `{"bytes":`) || !strings.HasSuffix(whole[0], `,"chars":14,"chunks":1,"extension":"","reader":"pdf"}`) ||
		whole[1] != `{"bm25":{"chunk_chars":2000,"engine":"sqlite_fts5","tokenize":"unicode61"},"extractor":"studio-index","source":"the Studio's own index tables (words, gchunks, gvec)"}` {
		t.Errorf("read whole: %q", whole)
	}
}

func TestPagesKeysOnlyForAFileReadInPart(t *testing.T) {
	meta, prov := map[string]any{"bytes": 1}, map[string]any{"chars": 1}
	PagesKeys(meta, prov, pagesRecord(t, ""))
	if len(meta) != 1 || len(prov) != 1 {
		t.Errorf("read whole got keys: %v %v", meta, prov)
	}
	PagesKeys(meta, prov, pagesRecord(t, "<!-- studio pages 40, not read: f7 p31-40 -->"))
	if meta["pages"] != 40 || prov["text_pages"].(map[string]any)["not_read"] != "7 (failed), 31-40 (page limit)" || prov["text_pages"].(map[string]any)["unread"] != 11 {
		t.Errorf("read in part: %v %v", meta, prov)
	}
	// Failed pages the record counts without their numbers.
	meta, prov = map[string]any{}, map[string]any{}
	PagesKeys(meta, prov, pagesRecord(t, "<!-- studio pages 180, not read: f+12 p46-180 -->"))
	if tp := prov["text_pages"].(map[string]any); meta["pages"] != 180 || tp["not_read"] != "12 pages (failed), 46-180 (page limit)" || tp["unread"] != 147 {
		t.Errorf("counted: %v %v", meta, prov)
	}
}

func pagesRecord(t *testing.T, comment string) pagesread.Record {
	t.Helper()
	if comment == "" {
		return pagesread.Record{}
	}
	r, ok := pagesread.FromComment(comment)
	if !ok {
		t.Fatalf("no record in %q", comment)
	}
	return r
}
