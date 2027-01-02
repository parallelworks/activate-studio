package extractfiles

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// A scanned document read in part says so in GUFI's format, from the
// first line of its cache entry: its page count in file_metadata and the
// pages not read in indexing_provenance. One read whole has the keys it
// always had.
func TestGUFIFormatSaysThePagesNotRead(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	art := t.TempDir() + "/art.db"
	lines := tree(t, root, map[string][]byte{"part.pdf": []byte("%PDF-1.4 part\n"), "whole.pdf": []byte("%PDF-1.4 whole\n")})
	x := newX(t)
	time.Sleep(20 * time.Millisecond)
	prov := extract.ProvenancePrefix + x.Version() + " -->"
	for name, entry := range map[string]string{
		"part.pdf":  prov + " <!-- studio pages 180, not read: 31-180 (page limit) -->\nthe heron colony, page one\n",
		"whole.pdf": prov + "\nthe kestrel survey, every page\n",
	} {
		p := extract.CacheFile(cache, name)
		if err := os.WriteFile(p, []byte(entry), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := run(t, x, root, art, lines, func(o *Options) { o.Cache, o.Prefix = cache, extdb.Prefix })
	if s.States["text"] != 2 {
		t.Fatalf("states %v", s.States)
	}
	db, err := sql.Open("sqlite", art)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got := map[string][2]string{}
	rows, err := db.Query("SELECT b.content, a.file_metadata, a.indexing_provenance FROM ext_assets a JOIN ext_bm25 b ON a.asset_id = b.asset_id")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var content, meta, p string
		if err := rows.Scan(&content, &meta, &p); err != nil {
			t.Fatal(err)
		}
		got[strings.Fields(content)[1]] = [2]string{meta, p}
	}
	rows.Close()
	part, whole := got["heron"], got["kestrel"]
	if !strings.Contains(part[0], `"pages":180`) || !strings.Contains(part[1], `"text_pages":{"not_read":"31-180 (page limit)","unread":150}`) {
		t.Errorf("read in part: %q", part)
	}
	if strings.Contains(whole[0], "pages") || strings.Contains(whole[1], "pages") || !strings.Contains(whole[0], `"reader":"`) {
		t.Errorf("read whole: %q", whole)
	}
}
