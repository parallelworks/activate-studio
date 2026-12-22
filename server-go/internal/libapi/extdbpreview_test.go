package libapi

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// conceptEmbed stands in for the Studio's embedder: a text's vector has a
// one in the dimension of each concept it names, so a query that names a
// concept in other words is near the text by meaning alone.
type conceptEmbed struct{}

var concepts = [][]string{
	{"marmoset", "primate", "monkey"},
	{"narwhal", "okapi", "whale"},
	{"axolotl", "pangolin", "salamander", "scaly"},
	{"tapir", "hoofed"},
}

func (conceptEmbed) Present() bool { return true }

func (conceptEmbed) Embed(_ context.Context, texts []string) ([][]byte, error) {
	out := make([][]byte, len(texts))
	for i, t := range texts {
		v := make([]float64, 384)
		lower := strings.ToLower(t)
		for c, words := range concepts {
			for _, w := range words {
				if strings.Contains(lower, w) {
					v[c] = 1
				}
			}
		}
		v[383] = 0.05
		var n float64
		for _, x := range v {
			n += x * x
		}
		b := make([]byte, 384*4)
		for d, x := range v {
			binary.LittleEndian.PutUint32(b[d*4:], math.Float32bits(float32(x/math.Sqrt(n))))
		}
		out[i] = b
	}
	return out, nil
}

// kinds is a search's hits with how each was found, sorted by path.
func (f *buildFixture) kinds(q, lib string) map[string][]string {
	f.t.Helper()
	_, b := f.call("GET", "/api/search?q="+url.QueryEscape(q)+"&library="+lib, nil)
	out := map[string][]string{}
	hs, _ := b["hits"].([]any)
	for _, h := range hs {
		m := h.(map[string]any)
		var ks []string
		for _, k := range m["kinds"].([]any) {
			ks = append(ks, k.(string))
		}
		out[m["path"].(string)] = ks
	}
	return out
}

// shardsIn are the names of the external databases beside the db.db
// files of an index tree.
func shardsIn(t *testing.T, tree string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".db") && d.Name() != "db.db" {
			if _, e := os.Stat(filepath.Join(filepath.Dir(p), "db.db")); e == nil {
				out = append(out, d.Name())
			}
		}
		return nil
	})
	slices.Sort(out)
	return slices.Compact(out)
}

func (f *buildFixture) setPreview(on bool) {
	f.t.Helper()
	if err := f.a.Settings.Update(map[string]any{"extdbPreview": on}); err != nil {
		f.t.Fatal(err)
	}
	if f.a.Settings.Effective().ExtdbPreview != on {
		f.t.Fatal("the setting did not take")
	}
}

func (f *buildFixture) extStatus(id string) map[string]any {
	f.t.Helper()
	code, b := f.call("GET", "/api/extdb", nil)
	if code != 200 {
		f.t.Fatalf("GET /api/extdb: %d %v", code, b)
	}
	for _, l := range b["libraries"].([]any) {
		if m := l.(map[string]any); m["id"] == id {
			return m
		}
	}
	f.t.Fatalf("no %s in %v", id, b)
	return nil
}

// bucketRig is TestBucketText's fake bucket, rclone and index-extract.
func bucketRig(t *testing.T, f *buildFixture) (bucket string, reads func() []string, clear func()) {
	t.Helper()
	remotes := filepath.Join(f.dir, "remotes")
	bucket = filepath.Join(remotes, "store", "research")
	put(t, filepath.Join(bucket, "projects", "alpha", "summary.txt"), "alpha results: the marmoset trials")
	put(t, filepath.Join(bucket, "projects", "beta", "plan.md"), "# Beta plan\n\nwind tunnel runs with the narwhal rig\n")
	exe, _ := os.Executable()
	bin := filepath.Join(f.dir, "bin")
	put(t, filepath.Join(bin, "rclone"), "#!/bin/sh\nLIBAPI_TEST_CHILD=rclone exec '"+exe+"' \"$@\"\n")
	put(t, filepath.Join(bin, "index-extract"), "#!/bin/sh\nLIBAPI_TEST_CHILD=index-extract exec '"+exe+"' \"$@\"\n")
	os.Chmod(filepath.Join(bin, "rclone"), 0o755)
	os.Chmod(filepath.Join(bin, "index-extract"), 0o755)
	log := filepath.Join(f.dir, "rclone.log")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_RCLONE_DIR", remotes)
	t.Setenv("FAKE_RCLONE_LOG", log)
	t.Setenv("STUDIO_INDEX_EXTRACT_BIN", filepath.Join(bin, "index-extract"))
	reads = func() []string {
		var out []string
		for _, a := range fakeRcloneLog(t, log) {
			if a[0] == "cat" && !slices.Contains(a, "--count") {
				out = append(out, a[len(a)-1])
			}
		}
		slices.Sort(out)
		return out
	}
	return bucket, reads, func() { os.Truncate(log, 0) }
}

var legacyName = regexp.MustCompile(`^studio_(OR|GR|UR|NA)_[0-9]+_[0-9]+\.db$`)
var extName = regexp.MustCompile(`^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)

func allMatch(names []string, re *regexp.Regexp) bool {
	if len(names) == 0 {
		return false
	}
	for _, n := range names {
		if !re.MatchString(n) {
			return false
		}
	}
	return true
}

// With the preview off, a bucket library's text is written as before it:
// studio_XX_<uid>_<gid>.db shards, a spread tree under studio/, an empty
// extra_info, no record. Turned on, its next listing moves that text to
// GUFI's names and schema with nothing read again, and, unless
// EXTDB_VECTORS=0, its chunks get vectors; search finds it by its words,
// and by meaning where it has vectors. Turned off again, the library
// stays in GUFI's format: a new object is read into it, and search goes
// on finding everything; on again, the same.
func TestExtdbPreviewBucket(t *testing.T) {
	if _, err := os.Stat(filepath.Join(testGufi, "gufi_trace2index")); err != nil {
		t.Skip("GUFI has no gufi_trace2index")
	}
	t.Run("text", func(t *testing.T) { extdbPreviewBucket(t, false) })
	t.Run("vectors", func(t *testing.T) { extdbPreviewBucket(t, true) })
}

func extdbPreviewBucket(t *testing.T, vectors bool) {
	unsetVectorsEnv(t)
	if !vectors {
		t.Setenv(ExtdbVectorsEnv, "0")
	}
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	f.s.Engine.Embed = conceptEmbed{}
	bucket, reads, clear := bucketRig(t, f)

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
	tree := f.library(id)["indexRoot"].(string)

	// Off: the Studio's own format, exactly as before the preview.
	if got := shardsIn(t, tree); !allMatch(got, legacyName) {
		t.Fatalf("shards with the preview off: %v", got)
	}
	if _, err := os.Stat(filepath.Join(own, "spread", extdb.LegacyPrefix)); err != nil {
		t.Fatalf("no studio/ spread tree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(own, "spread", extdb.Prefix)); err == nil {
		t.Fatal("an ext/ spread tree with the preview off")
	}
	if _, err := os.Stat(filepath.Join(own, "extdb.json")); err == nil {
		t.Fatal("a format record with the preview off")
	}
	art, _ := sql.Open("sqlite", "file:"+filepath.Join(own, extdb.ArtifactFile)+"?mode=ro")
	var keyed int
	art.QueryRow("SELECT count(*) FROM ext_assets WHERE extra_info <> ''").Scan(&keyed)
	var vecTable int
	art.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&vecTable)
	art.Close()
	if keyed != 0 || vecTable != 0 {
		t.Fatalf("the artifact changed with the preview off: %d keyed, %d vector tables", keyed, vecTable)
	}
	if st := f.extStatus(id); st["format"] != "studio" || st["kind"] != "bucket" || st["index"] != tree {
		t.Fatalf("status off: %v", st)
	}
	if got := f.hits("marmoset", id); !slices.Equal(got, []string{"projects/alpha/summary.txt"}) {
		t.Fatalf("search, off: %v", got)
	}
	// Writing now is refused with the preview off.
	if code, _ := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 409 {
		t.Fatalf("write with the preview off: %d", code)
	}

	search := func(when string, want map[string]string) {
		t.Helper()
		for q, p := range want {
			got := f.kinds(q, id)
			if p == "" {
				if len(got) != 0 {
					t.Fatalf("%s: %q found %v", when, q, got)
				}
				continue
			}
			if _, ok := got[p]; !ok {
				t.Fatalf("%s: %q did not find %s: %v", when, q, p, got)
			}
		}
		// By meaning alone: no word of the query is in the text. Text
		// alone, the shards have no ext_vectors.
		tree := f.library(id)["indexRoot"].(string)
		if out, _ := exec.Command("sh", "-c", "for f in $(find '"+tree+"' -name 'ext_*.db'); do "+filepath.Join(testGufi, "gufi_sqlite3")+" $f \"SELECT count(*) FROM sqlite_master WHERE name = 'ext_vectors'\"; done | sort -u").Output(); strings.TrimSpace(string(out)) != map[bool]string{true: "1", false: "0"}[vectors] {
			t.Fatalf("%s: ext_vectors in the shards: %q", when, out)
		}
		got := f.kinds("which notes are about primate studies", id)
		if !vectors {
			if len(got) != 0 {
				t.Fatalf("%s: found by meaning with text alone: %v", when, got)
			}
			return
		}
		if ks := got["projects/alpha/summary.txt"]; !slices.Contains(ks, "vector") {
			if os.Getenv("EXTDB_DEBUG") != "" {
				l := f.library(id)
				t.Logf("caps %v meaning %v status %v", l["caps"], l["meaning"], f.extStatus(id))
				tree := l["indexRoot"].(string)
				ls, _ := exec.Command("sh", "-c", "for f in $(find '"+tree+"' -name 'ext_*.db'); do echo $f; "+filepath.Join(testGufi, "gufi_sqlite3")+" $f \"select name from sqlite_master where name like 'ext%' or name like 'studio%'\" 2>&1 | tr '\\n' ' '; echo; done").CombinedOutput()
				t.Log(string(ls))
				_, raw := f.call("GET", "/api/search?q="+url.QueryEscape("which notes are about primate studies")+"&library="+id, nil)
				t.Logf("raw %v", raw)
			}
			t.Fatalf("%s: search by meaning: %v", when, got)
		}
	}

	// On: the next listing moves the text over, reading nothing.
	f.setPreview(true)
	clear()
	if code, b := f.call("POST", "/api/libraries/"+id+"/rebuild", nil); code != 200 {
		t.Fatalf("list again: %d %v", code, b)
	}
	f.waitText(id)
	if got := reads(); len(got) != 0 {
		t.Fatalf("read again on turning the preview on: %v", got)
	}
	if got := shardsIn(t, tree); !allMatch(got, extName) {
		t.Fatalf("shards with the preview on: %v", got)
	}
	if _, err := os.Stat(filepath.Join(own, "spread", extdb.LegacyPrefix)); err == nil {
		t.Fatal("the studio/ spread tree is still there")
	}
	st := f.extStatus(id)
	if st["format"] != "ext" || st["fsid"] != "s3_research" || st["files"] != float64(2) || (st["vectors"] == float64(0)) == vectors || st["error"] != nil {
		t.Fatalf("status on: %v", st)
	}
	search("on", map[string]string{"marmoset": "projects/alpha/summary.txt", "narwhal": "projects/beta/plan.md"})

	// Off again: the library stays in GUFI's format, and a new object is
	// read into it alone.
	f.setPreview(false)
	put(t, filepath.Join(bucket, "notes", "later.txt"), "the tapir log")
	clear()
	f.call("POST", "/api/libraries/"+id+"/rebuild", nil)
	f.waitText(id)
	if got := reads(); !slices.Equal(got, []string{"store:research/notes/later.txt"}) {
		t.Fatalf("read with the preview off again: %v", got)
	}
	if got := shardsIn(t, tree); !allMatch(got, extName) {
		t.Fatalf("shards off again: %v", got)
	}
	if st := f.extStatus(id); st["format"] != "ext" || st["files"] != float64(3) {
		t.Fatalf("status off again: %v", st)
	}
	search("off again", map[string]string{"marmoset": "projects/alpha/summary.txt", "tapir": "notes/later.txt"})

	// On again: nothing changes, and nothing is read.
	f.setPreview(true)
	clear()
	f.call("POST", "/api/libraries/"+id+"/rebuild", nil)
	f.waitText(id)
	if got := reads(); len(got) != 0 {
		t.Fatalf("read on again: %v", got)
	}
	search("on again", map[string]string{"marmoset": "projects/alpha/summary.txt", "tapir": "notes/later.txt", "narwhal": "projects/beta/plan.md"})
}

// A folder library: off, its index has no external databases and no
// record; on, writing it now exports the text its index holds into GUFI's
// format, which gufi_query reads with --external-copy ext; off and on
// again, search finds its files throughout.
func TestExtdbPreviewFolder(t *testing.T) {
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "papers")
	put(t, filepath.Join(src, "a", "heron.md"), "# Heron\n\nnotes on the grey heron colony\n")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	tree := f.library(id)["indexRoot"].(string)
	waitWrite := func() map[string]any {
		t.Helper()
		for i := 0; i < 300; i++ {
			st := f.extStatus(id)
			if st["writing"] == false && st["format"] == "ext" {
				return st
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the write did not end")
		return nil
	}
	if got := shardsIn(t, tree); len(got) != 0 {
		t.Fatalf("external databases with the preview off: %v", got)
	}
	if st := f.extStatus(id); st["format"] != "studio" || st["kind"] != "folder" {
		t.Fatalf("status off: %v", st)
	}
	if got := f.hits("heron", id); !slices.Equal(got, []string{"a/heron.md"}) {
		t.Fatalf("search off: %v", got)
	}

	f.setPreview(true)
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	st := waitWrite()
	if st["files"] != float64(2) || st["error"] != nil || !strings.HasSuffix(st["extTree"].(string), filepath.Join("spread", "ext")) {
		t.Fatalf("status on: %v", st)
	}
	if got := shardsIn(t, tree); !allMatch(got, extName) {
		t.Fatalf("shards on: %v", got)
	}
	if _, err := os.Stat(st["extTree"].(string)); err != nil {
		t.Fatalf("no ext spread tree: %v", err)
	}
	// GUFI's own reading of what was written.
	out, err := runGufiQuery(tree, "kestrel")
	if err != nil || strings.TrimSpace(out) != "b.txt" {
		if os.Getenv("EXTDB_DEBUG") != "" {
			ls, _ := exec.Command("sh", "-c", "find '"+tree+"' -name '*.db' | xargs ls -la; for f in $(find '"+tree+"' -name 'ext_*.db'); do echo $f; "+filepath.Join(testGufi, "gufi_sqlite3")+" $f 'select inode, mtime, extra_info, chunk_sequence from ext_bm25'; done").CombinedOutput()
			t.Log(string(ls))
		}
		t.Fatalf("gufi_query --external-copy ext: %q %v", out, err)
	}
	if got := f.hits("kestrel", id); !slices.Equal(got, []string{"b.txt"}) {
		t.Fatalf("search on: %v", got)
	}

	// Off: the library stays in GUFI's format; a change is written into it.
	f.setPreview(false)
	put(t, filepath.Join(src, "c.txt"), "the osprey nest count")
	if code, _ := f.call("POST", "/api/libraries/"+id+"/rebuild", nil); code != 200 {
		t.Fatal("rebuild")
	}
	f.waitReady(id)
	for i := 0; i < 300; i++ {
		if st = f.extStatus(id); st["files"] == float64(3) && st["writing"] == false {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st["format"] != "ext" || st["files"] != float64(3) {
		t.Fatalf("status off again: %v", st)
	}
	if got := shardsIn(t, tree); !allMatch(got, extName) {
		t.Fatalf("shards off again: %v", got)
	}
	for q, want := range map[string][]string{"heron": {"a/heron.md"}, "osprey": {"c.txt"}} {
		if got := f.hits(q, id); !slices.Equal(got, want) {
			t.Fatalf("search off again for %s: %v", q, got)
		}
	}
	f.setPreview(true)
	if got := f.hits("osprey", id); !slices.Equal(got, []string{"c.txt"}) {
		t.Fatalf("search on again: %v", got)
	}
}

// runGufiQuery is the names of the files whose text in an index's
// external databases matches, as GUFI's own tools read them.
func runGufiQuery(tree, word string) (string, error) {
	out, err := exec.Command(filepath.Join(testGufi, "gufi_query"), "-I", "CREATE TABLE c (n TEXT);",
		"--external-copy", extdb.Prefix, "INSERT INTO c SELECT e.name FROM extdb.ext_bm25 b JOIN vrpentries e ON CAST(b.inode AS INT64) = e.inode AND CAST(b.mtime AS INT64) = e.mtime WHERE ext_bm25 MATCH '"+word+"';",
		"-E", "SELECT n FROM c; DELETE FROM c;", tree).Output()
	return string(out), err
}

func init() { extDelay = 200 * time.Millisecond }

// The main library: off, an index job writes no external databases; on,
// the next change to its index writes them, by itself, and search finds
// its files in them.
func TestExtdbPreviewMainLibrary(t *testing.T) {
	f := newBuildFixture(t)
	put(t, filepath.Join(f.kb, "notes", "egret.md"), "# Egret\n\nthe little egret roost count\n")
	job := func(path string) {
		t.Helper()
		code, b := f.call("POST", "/api/index/job", map[string]any{"path": path})
		if code != 200 {
			t.Fatalf("index job: %d %v", code, b)
		}
		id := int(b["id"].(float64))
		for i := 0; i < 600; i++ {
			_, j := f.call("GET", "/api/index/job/"+strconv.Itoa(id), nil)
			if j["finishedAt"] != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the index job did not end")
	}
	job("")
	job("notes")
	tree := f.a.Cfg.GufiIndex
	if got := shardsIn(t, tree); len(got) != 0 {
		t.Fatalf("external databases with the preview off: %v", got)
	}
	if st := f.extStatus("kb"); st["format"] != "studio" || st["index"] != tree {
		t.Fatalf("status off: %v", st)
	}

	f.setPreview(true)
	put(t, filepath.Join(f.kb, "notes", "ibis.md"), "# Ibis\n\nthe glossy ibis flock\n")
	job("notes")
	var st map[string]any
	for i := 0; i < 300; i++ {
		if st = f.extStatus("kb"); st["format"] == "ext" && st["writing"] == false {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st["format"] != "ext" || st["error"] != nil {
		t.Fatalf("status on: %v", st)
	}
	if got := shardsIn(t, tree); !allMatch(got, extName) {
		t.Fatalf("shards on: %v", got)
	}
	if out, err := runGufiQuery(tree, "egret"); err != nil || strings.TrimSpace(out) != "egret.md" {
		t.Fatalf("gufi_query: %q %v", out, err)
	}
	if got := f.hits("ibis", "kb"); !slices.Equal(got, []string{"notes/ibis.md"}) {
		t.Fatalf("search on: %v", got)
	}
}

// unsetVectorsEnv leaves EXTDB_VECTORS unset for a test, as a server
// whose environment does not name it, and puts it back after.
func unsetVectorsEnv(t *testing.T) {
	t.Helper()
	t.Setenv(ExtdbVectorsEnv, "")
	os.Unsetenv(ExtdbVectorsEnv)
}

// Vectors are written by default in GUFI's format; EXTDB_VECTORS=0 is the
// way to leave them out, and any other value writes them.
func TestExtVectorsDefault(t *testing.T) {
	unsetVectorsEnv(t)
	if !extVectors() {
		t.Fatal("unset: no vectors")
	}
	for v, want := range map[string]bool{"0": false, "1": true, "": true} {
		t.Setenv(ExtdbVectorsEnv, v)
		if got := extVectors(); got != want {
			t.Errorf("EXTDB_VECTORS=%q: %v", v, got)
		}
	}
}

// shardVectors is how many of an index tree's ext shards have an
// ext_vectors table, as gufi_sqlite3 reads them.
func shardVectors(t *testing.T, tree string) (with, all int) {
	t.Helper()
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !extName.MatchString(d.Name()) {
			return nil
		}
		all++
		out, _ := exec.Command(filepath.Join(testGufi, "gufi_sqlite3"), p, "SELECT count(*) FROM sqlite_master WHERE name = 'ext_vectors'").Output()
		if strings.TrimSpace(string(out)) == "1" {
			with++
		}
		return nil
	})
	return with, all
}

// waitExtWrite waits for a library's write in GUFI's format to end.
func (f *buildFixture) waitExtWrite(id string) map[string]any {
	f.t.Helper()
	for i := 0; i < 300; i++ {
		if st := f.extStatus(id); st["writing"] == false && st["format"] == "ext" {
			return st
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.t.Fatal("the write did not end")
	return nil
}

// A folder library converted without vectors (EXTDB_VECTORS=0, or a
// Studio before vectors were on by default) gets the ones its index holds
// at its next Write now, with no file read: the export passes by a file
// only when the artifact holds as many vectors for it as its index.
func TestExtdbPreviewFolderVectorsBackfill(t *testing.T) {
	sqlite3 := filepath.Join(testGufi, "gufi_sqlite3")
	if out, err := exec.Command(sqlite3, ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skip("no gufi_sqlite3 with sqlite-vec")
	}
	unsetVectorsEnv(t)
	t.Setenv(ExtdbVectorsEnv, "0")
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "papers")
	put(t, filepath.Join(src, "a", "heron.md"), "# Heron\n\nnotes on the grey heron colony\n")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	tree := f.library(id)["indexRoot"].(string)
	f.setPreview(true)
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	st := f.waitExtWrite(id)
	if st["files"] != float64(2) || st["vectors"] != float64(0) || st["error"] != nil {
		t.Fatalf("written without vectors: %v", st)
	}

	// The index's vectors for heron.md, as its embedder writes them: two
	// passages in gchunks and their vectors in gvec.
	var dir string
	var ino uint64
	extdb.WalkIndex(tree, func(d string, files []extdb.IndexEntry) error {
		for _, e := range files {
			if e.Name == "heron.md" {
				dir, ino = d, e.Inode
			}
		}
		return nil
	})
	if ino == 0 {
		t.Fatal("heron.md is not in the index")
	}
	vec := func(d int) string {
		v := make([]string, 384)
		for i := range v {
			v[i] = "0"
		}
		v[d] = "1"
		return "[" + strings.Join(v, ",") + "]"
	}
	in := strconv.FormatUint(ino, 10)
	sqlText := strings.Join([]string{
		"DROP TABLE IF EXISTS gchunks; DROP TABLE IF EXISTS gvec; DROP TABLE IF EXISTS gvecmodel;",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"INSERT INTO gchunks VALUES (1, '" + in + "', 'heron.md', 0, 'Heron', 'h1'), (2, '" + in + "', 'heron.md', 1, 'notes on the grey heron colony', 'h2');",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"INSERT INTO gvec VALUES (1, '" + vec(3) + "'), (2, '" + vec(7) + "');",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('minilm-l6-mean-int8');",
	}, "\n")
	if out, err := exec.Command(sqlite3, filepath.Join(tree, filepath.FromSlash(dir), "db.db"), sqlText).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("adding vectors to the index: %s %v", out, err)
	}

	// Vectors on, as by default: Write now puts heron.md again with its
	// two vectors, and its shard has ext_vectors.
	os.Unsetenv(ExtdbVectorsEnv)
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now again: %d %v", code, b)
	}
	// Wait on the write's own flag, not a listing, and check the
	// capabilities as the write left them: the write refreshes them
	// itself, as a build and a bucket text pass do, so its map reads the
	// shards it just made rather than the gvec it dropped.
	for f.s.builds.extWriting(id) {
		time.Sleep(2 * time.Millisecond)
	}
	if k := f.s.Reg.Known(tree); k == nil || k.Stale || !k.Caps.ExtVectors {
		t.Fatalf("the write left the library's capabilities stale: %+v", k)
	}
	st = f.waitExtWrite(id)
	if st["files"] != float64(2) || st["vectors"] != float64(1) || st["error"] != nil {
		t.Fatalf("written with vectors: %v", st)
	}
	if with, all := shardVectors(t, tree); with != 1 || all < 1 {
		t.Fatalf("shards with ext_vectors: %d of %d", with, all)
	}
	art, _ := sql.Open("sqlite", "file:"+st["artifact"].(string)+"?mode=ro")
	defer art.Close()
	var n int
	var model string
	art.QueryRow("SELECT count(*), group_concat(DISTINCT vector_model_name) FROM studio_vectors").Scan(&n, &model)
	if n != 2 || model != extdb.DefaultModelName {
		t.Fatalf("the artifact's vectors: %d of %q", n, model)
	}
	// Nothing new: a third write puts nothing and keeps them.
	f.call("POST", "/api/extdb/"+id+"/write", nil)
	time.Sleep(300 * time.Millisecond)
	if st = f.waitExtWrite(id); st["vectors"] != float64(1) {
		t.Fatalf("written a third time: %v", st)
	}
	// The probes' whole-tree counts write beside the index; let them finish
	// so the test's temporary folder is empty when it is removed.
	f.s.Reg.CountedForTests()
}

// A bucket library converted without vectors gets them at its next Write
// now: its chunks are embedded from the text it already holds, with no
// object read again, and search finds it by meaning.
func TestExtdbPreviewBucketVectorsBackfill(t *testing.T) {
	if _, err := os.Stat(filepath.Join(testGufi, "gufi_trace2index")); err != nil {
		t.Skip("GUFI has no gufi_trace2index")
	}
	unsetVectorsEnv(t)
	t.Setenv(ExtdbVectorsEnv, "0")
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	f.s.Engine.Embed = conceptEmbed{}
	_, reads, clear := bucketRig(t, f)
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
	tree := f.library(id)["indexRoot"].(string)
	f.setPreview(true)
	f.call("POST", "/api/libraries/"+id+"/rebuild", nil)
	f.waitText(id)
	st := f.waitExtWrite(id)
	if st["files"] != float64(2) || st["vectors"] != float64(0) {
		t.Fatalf("converted without vectors: %v", st)
	}
	if with, all := shardVectors(t, tree); with != 0 || all == 0 {
		t.Fatalf("shards with ext_vectors, EXTDB_VECTORS=0: %d of %d", with, all)
	}
	const meaning = "which notes are about primate studies"
	if got := f.kinds(meaning, id); len(got) != 0 {
		t.Fatalf("found by meaning with text alone: %v", got)
	}

	os.Unsetenv(ExtdbVectorsEnv)
	clear()
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	time.Sleep(300 * time.Millisecond)
	f.waitText(id)
	st = f.waitExtWrite(id)
	if st["vectors"] == float64(0) || st["error"] != nil {
		t.Fatalf("written with vectors: %v", st)
	}
	if got := reads(); len(got) != 0 {
		t.Fatalf("read again for its vectors: %v", got)
	}
	if with, all := shardVectors(t, tree); with == 0 || with != all {
		t.Fatalf("shards with ext_vectors: %d of %d", with, all)
	}
	if ks := f.kinds(meaning, id)["projects/alpha/summary.txt"]; !slices.Contains(ks, "vector") {
		t.Fatalf("search by meaning after the write: %v", f.kinds(meaning, id))
	}
}

// A Write now that gives a bucket library its vectors leaves the library's
// capabilities fresh when it returns: the very next search by meaning reads
// the shards it just wrote. The write refreshes the probe itself, as a
// build and a bucket text pass do, rather than leaving it to a background
// probe that lands after a search has gone out without vectors.
func TestExtdbWriteNowRefreshesItsCapabilities(t *testing.T) {
	if _, err := os.Stat(filepath.Join(testGufi, "gufi_trace2index")); err != nil {
		t.Skip("GUFI has no gufi_trace2index")
	}
	unsetVectorsEnv(t)
	t.Setenv(ExtdbVectorsEnv, "0")
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	f.s.Engine.Embed = conceptEmbed{}
	_, _, clear := bucketRig(t, f)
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
	tree := f.library(id)["indexRoot"].(string)
	f.setPreview(true)
	f.call("POST", "/api/libraries/"+id+"/rebuild", nil)
	f.waitText(id)
	if st := f.waitExtWrite(id); st["vectors"] != float64(0) {
		t.Fatalf("converted without vectors: %v", st)
	}

	// Vectors on: Write now, and wait for the write to return by its own
	// flag, so no library listing (which probes by itself) hides the state
	// the write left behind.
	os.Unsetenv(ExtdbVectorsEnv)
	clear()
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	for f.s.builds.extWriting(id) || f.s.builds.texts.isReading(id) {
		time.Sleep(2 * time.Millisecond)
	}
	if k := f.s.Reg.Known(tree); k == nil || k.Stale || !k.Caps.ExtVectors {
		t.Fatalf("the write left the library's capabilities stale: %+v", k)
	}
	const meaning = "which notes are about primate studies"
	if ks := f.kinds(meaning, id)["projects/alpha/summary.txt"]; !slices.Contains(ks, "vector") {
		t.Fatalf("search by meaning right after the write: %v", f.kinds(meaning, id))
	}
	// The probe's whole-tree count writes beside the index; let it finish so
	// the test's temporary folder is empty when it is removed.
	f.s.Reg.CountedForTests()
}
