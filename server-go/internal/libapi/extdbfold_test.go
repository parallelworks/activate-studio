package libapi

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// A bucket library's artifact as a Studio before extdb.ArtifactFile names
// it (text.db, INTEGER inodes), in the Studio's own format and in GUFI's:
// an update takes it over with nothing read again; going back to that
// Studio (which writes text.db again) and coming forward, the objects it
// read are taken from it, again with nothing read, an object gone while
// back there is gone from search, and one artifact is left.
func TestBucketTextFoldsAnEarlierArtifact(t *testing.T) {
	if _, err := os.Stat(filepath.Join(testGufi, "gufi_trace2index")); err != nil {
		t.Skip("GUFI has no gufi_trace2index")
	}
	t.Run("studio", func(t *testing.T) { bucketTextEarlier(t, false) })
	t.Run("ext", func(t *testing.T) { bucketTextEarlier(t, true) })
}

func bucketTextEarlier(t *testing.T, ext bool) {
	unsetVectorsEnv(t)
	t.Setenv(ExtdbVectorsEnv, "0")
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	if ext {
		f.setPreview(true)
	}
	bucket, reads, clear := bucketRig(t, f)
	put(t, filepath.Join(bucket, "gone.txt"), "the axolotl notes")
	code, b := f.call("POST", "/api/libraries/bucket", map[string]any{"location": "rclone:store", "path": "research", "every": 0})
	if code != 200 {
		t.Fatalf("add: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitText(id)
	if code, b = f.call("PUT", "/api/libraries/"+id+"/bucket", map[string]any{"text": true}); code != 200 {
		t.Fatalf("text on: %d %v", code, b)
	}
	f.waitText(id)
	own := f.s.Reg.BuiltLibraryDir(id)
	art := filepath.Join(own, extdb.ArtifactFile)
	earlier := filepath.Join(own, extdb.EarlierBucketArtifactFile)
	if !exists(art) || exists(earlier) {
		t.Fatalf("the first pass's artifact: %v %v", exists(art), exists(earlier))
	}
	listAgain := func(what string) []string {
		t.Helper()
		clear()
		if code, b := f.call("POST", "/api/libraries/"+id+"/rebuild", nil); code != 200 {
			t.Fatalf("%s: list again: %d %v", what, code, b)
		}
		bk := f.waitText(id)
		if pass, _ := bk["textPass"].(map[string]any); pass == nil || pass["error"] != nil {
			t.Fatalf("%s: the pass: %v", what, bk)
		}
		return reads()
	}
	search := func(what string, want map[string][]string) {
		t.Helper()
		for q, w := range want {
			if h := f.hits(q, id); !slices.Equal(h, w) {
				t.Fatalf("%s: search for %s: %v, want %v", what, q, h, w)
			}
		}
	}
	oneArtifact := func(what string) {
		t.Helper()
		if exists(earlier) || !exists(art) {
			t.Fatalf("%s: the earlier artifact there %v, the artifact %v", what, exists(earlier), exists(art))
		}
		db, _ := sql.Open("sqlite", sqliteuri.File(art, "mode=ro"))
		defer db.Close()
		var notText int
		db.QueryRow("SELECT (SELECT count(*) FROM ext_assets WHERE typeof(inode) <> 'text') + (SELECT count(*) FROM studio_extract_files WHERE typeof(inode) <> 'text')").Scan(&notText)
		if notText != 0 {
			t.Fatalf("%s: %d inodes not text", what, notText)
		}
	}

	// An update: the earlier Studio's artifact under its name.
	if err := os.Rename(art, earlier); err != nil {
		t.Fatal(err)
	}
	toIntegerInodes(t, earlier)
	if got := listAgain("after an update"); len(got) != 0 {
		t.Fatalf("after an update, read again: %v", got)
	}
	oneArtifact("after an update")
	search("after an update", map[string][]string{"marmoset": {"projects/alpha/summary.txt"}, "axolotl": {"gone.txt"}})

	// What this Studio holds when it goes back.
	ahead, err := os.ReadFile(art)
	if err != nil {
		t.Fatal(err)
	}
	// Back there, an object changes, one is added and one goes; that
	// Studio reads them into its own artifact (this pass stands for it).
	put(t, filepath.Join(bucket, "projects", "beta", "plan.md"), "# Beta plan\n\nnow with the okapi rig\n")
	future := time.Now().Add(time.Hour)
	os.Chtimes(filepath.Join(bucket, "projects", "beta", "plan.md"), future, future)
	put(t, filepath.Join(bucket, "notes", "quokka.txt"), "the pangolin study")
	os.Remove(filepath.Join(bucket, "gone.txt"))
	if got := listAgain("back there"); !slices.Equal(got, []string{"store:research/notes/quokka.txt", "store:research/projects/beta/plan.md"}) {
		t.Fatalf("back there, read: %v", got)
	}
	if err := os.Rename(art, earlier); err != nil {
		t.Fatal(err)
	}
	toIntegerInodes(t, earlier)
	if err := os.WriteFile(art, ahead, 0o644); err != nil {
		t.Fatal(err)
	}

	// Forward again: both artifacts, each with what the other lacks.
	if got := listAgain("forward again"); len(got) != 0 {
		t.Fatalf("forward again, read again: %v", got)
	}
	oneArtifact("forward again")
	search("forward again", map[string][]string{
		"okapi": {"projects/beta/plan.md"}, "pangolin": {"notes/quokka.txt"}, "marmoset": {"projects/alpha/summary.txt"}, "axolotl": nil, "tunnel": nil})
	db, _ := sql.Open("sqlite", sqliteuri.File(art, "mode=ro"))
	var versions int
	db.QueryRow("SELECT count(*) FROM studio_extract_files").Scan(&versions)
	db.Close()
	if versions != 3 {
		t.Fatalf("the artifact records %d object versions, want the 3 listed now", versions)
	}
}

// A folder library this Studio wrote, then written by an earlier Studio
// (v1.235 and before), which keeps its own artifact, ext-text.db with
// INTEGER inodes, holding a file this artifact and the spread tree lack.
// At start, with no change to wait for, the write folds it in: the file's
// record comes into the artifact and the spread tree, and one artifact is
// left.
func TestExtdbStartFoldsAnEarlierArtifact(t *testing.T) {
	f := newBuildFixture(t)
	f.setPreview(true)
	id := f.folderLibrary("papers", map[string]string{"a/heron.md": "# Heron\n\nnotes on the grey heron colony\n", "b.txt": "quarterly figures for the kestrel survey"})
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, r)
	}
	f.writeEnded(id)
	dir := f.s.builds.extDir(id)
	art := filepath.Join(dir, extdb.ArtifactFile)
	earlier := filepath.Join(dir, extdb.EarlierArtifactFile)
	raw, err := os.ReadFile(art)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(earlier, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	toIntegerInodes(t, earlier)
	// b.txt's records, gone from this artifact and the spread tree.
	db, _ := sql.Open("sqlite", sqliteuri.File(art, ""))
	var uuid, ino string
	db.QueryRow("SELECT outer_file_uuid FROM ext_bm25 WHERE ext_bm25 MATCH 'kestrel'").Scan(&uuid)
	db.QueryRow("SELECT inode FROM ext_assets WHERE outer_file_uuid = ?", uuid).Scan(&ino)
	for _, q := range []string{"DELETE FROM ext_bm25 WHERE outer_file_uuid = ?", "DELETE FROM ext_assets WHERE outer_file_uuid = ?", "DELETE FROM studio_vectors WHERE outer_file_uuid = ?"} {
		db.Exec(q, uuid)
	}
	db.Exec("DELETE FROM studio_extract_files WHERE inode = ?", ino)
	db.Close()
	if uuid == "" || ino == "" {
		t.Fatal("no record of b.txt")
	}
	// spreadDBs calls fn with each db of the library's spread tree.
	spreadDBs := func(fn func(*sql.DB)) {
		filepath.WalkDir(filepath.Join(dir, "spread"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".db") {
				s, _ := sql.Open("sqlite", sqliteuri.File(p, ""))
				fn(s)
				s.Close()
			}
			return nil
		})
	}
	inSpread := func() int {
		n := 0
		spreadDBs(func(s *sql.DB) {
			var k int
			s.QueryRow("SELECT count(*) FROM ext_assets WHERE outer_file_uuid = ?", uuid).Scan(&k)
			n += k
		})
		return n
	}
	if inSpread() == 0 {
		t.Fatal("b.txt was not in the spread tree to begin with")
	}
	spreadDBs(func(s *sql.DB) {
		s.Exec("DELETE FROM ext_bm25 WHERE outer_file_uuid = ?", uuid)
		s.Exec("DELETE FROM ext_assets WHERE outer_file_uuid = ?", uuid)
	})
	if inSpread() != 0 {
		t.Fatal("b.txt is still in the spread tree")
	}

	before := f.s.builds.extRecordOf(id).WrittenAt
	time.Sleep(1100 * time.Millisecond)
	f.startsAgain()
	for i := 0; i < 600 && (f.s.builds.extRecordOf(id).WrittenAt == before || f.s.builds.extWriting(id)); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if f.s.builds.extRecordOf(id).WrittenAt == before {
		t.Fatal("no write at start")
	}
	if exists(earlier) || !exists(art) {
		t.Fatalf("the earlier artifact there %v, the artifact %v", exists(earlier), exists(art))
	}
	db, _ = sql.Open("sqlite", sqliteuri.File(art, "mode=ro"))
	var n int
	var typ string
	db.QueryRow("SELECT count(*), max(typeof(inode)) FROM ext_assets WHERE outer_file_uuid = ?", uuid).Scan(&n, &typ)
	db.Close()
	if n != 1 || typ != "text" {
		t.Fatalf("b.txt in the artifact: %d records, inode %s", n, typ)
	}
	if inSpread() == 0 {
		t.Fatal("b.txt is not in the spread tree again")
	}
	if got := f.hits("kestrel", id); !slices.Equal(got, []string{"b.txt"}) {
		t.Fatalf("search for kestrel: %v", got)
	}
}
