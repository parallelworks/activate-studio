package userlibs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// GUFI's common external database schema, as GUFI's own tools leave it
// beside each db.db: no words or gvec in the index.
const gufiShard = "CREATE TABLE ext_assets (asset_id TEXT, inode TEXT, mtime INT64, extra_info TEXT, component_type TEXT, outer_file_uuid TEXT);" +
	"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, chunk_sequence UNINDEXED, content);" +
	"CREATE TABLE ext_vectors (inode TEXT, mtime INT64, vector_model_name TEXT, vector_native_dimensions INT, chunk_content TEXT, embedding BLOB);"

// The connection test of an index in GUFI's format alone finds its text and
// vectors in the external databases and no words or gvec in any folder,
// says so, and the library added from it is searched from them alone; a
// refresh after one folder gains the Studio's words marks it as mixed.
func TestSSHConnectionTestFindsGUFIsExternalDatabases(t *testing.T) {
	gufi := needGufi(t)
	if out, _ := exec.Command(filepath.Join(gufi, "gufi_query"), "-h").CombinedOutput(); !strings.Contains(string(out), "--external-copy") {
		t.Skip("gufi_query has no --external-copy")
	}
	h, _, index := sshHarness(t)
	var dbs []string
	filepath.Walk(index, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Name() == "db.db" {
			dbs = append(dbs, p)
			if out, err := exec.Command(filepath.Join(gufi, "gufi_sqlite3"), filepath.Join(filepath.Dir(p), "ext_ur.db"), gufiShard).CombinedOutput(); err != nil {
				t.Fatalf("shard: %v %s", err, out)
			}
		}
		return nil
	})
	if len(dbs) != 2 {
		t.Fatalf("folders: %v", dbs)
	}
	spec := map[string]any{"destination": "me@linux-box", "port": 2222, "label": "GUFI index", "indexRoot": "~/idx/proj", "gufiBin": gufi}
	r := h.post("/api/user-libraries/ssh/test", spec)
	if r.Body["ok"] != true {
		t.Fatalf("%d %v", r.Status, r.Body)
	}
	match(t, stepDetail(r, "index"), `with its text in GUFI's external databases, so search covers the words in its files, and vectors, so search by meaning covers it too\.$`, "index step")
	added := h.post("/api/user-libraries/ssh", spec)
	if added.Status != 200 {
		t.Fatalf("%v", added.Body)
	}
	defs := h.m.Users.Load("single")
	if len(defs) != 1 || defs[0].ExtFound == nil {
		t.Fatalf("stored: %+v", defs)
	}
	f := defs[0].ExtFound
	eq(t, *f, libraries.ExtFound{Text: true, Vectors: true}, "found")
	if !f.TextOnly() || !f.VectorsOnly() || defs[0].FullText == nil || !*defs[0].FullText {
		t.Errorf("text and vectors in the shards alone: %+v %v", f, defs[0].FullText)
	}

	// One folder gains the Studio's own words: mixed, so not the shards'
	// alone, and the words are searched where they are.
	if out, err := exec.Command(filepath.Join(gufi, "gufi_sqlite3"), dbs[1], "CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);").CombinedOutput(); err != nil {
		t.Fatalf("words: %v %s", err, out)
	}
	again := h.post("/api/user-libraries/"+defs[0].ID+"/refresh", map[string]any{})
	eq(t, again.Status, 200, "refresh")
	f = h.m.Users.Load("single")[0].ExtFound
	if f == nil || f.Words != 1 || f.TextOnly() || !f.VectorsOnly() {
		t.Errorf("mixed after the refresh: %+v", f)
	}
}
