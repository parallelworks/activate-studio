package libapi

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A library converted by a Studio before v1.219 (v1.217 and v1.218): its
// shards written and its record in GUFI's format, with no extOnly, and the
// Studio's words, gchunks, gvec and gvecmodel still in its db.db files.

// leftInBothFormats makes a library what such a Studio left: the write as
// this Studio runs it, with a gufi_query that cannot read the shards back
// so nothing is dropped, and its record as an earlier Studio wrote it.
func (f *buildFixture) leftInBothFormats(id string) string {
	f.t.Helper()
	b := f.s.builds
	real := f.a.Cfg.GufiBin
	f.a.Cfg.GufiBin = f.blindGufi()
	b.extSchedule(id, 0)
	for i := 0; b.extWriting(id) || b.extRecordOf(id).Format != "ext"; i++ {
		if i > 600 {
			f.t.Fatalf("%s: the write did not end", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.a.Cfg.GufiBin = real
	rec := b.extRecordOf(id)
	if rec.ExtOnly || rec.Dropped != 0 || !strings.HasPrefix(rec.Error, "its text stays in the Studio's tables too") {
		f.t.Fatalf("%s: not left in both formats: %+v", id, rec)
	}
	rec.Error = ""
	if err := b.saveExtRecord(id, rec); err != nil {
		f.t.Fatal(err)
	}
	tree := f.extStatus(id)["index"].(string)
	if len(shardsIn(f.t, tree)) == 0 || !hasOwnTables(tree) {
		f.t.Fatalf("%s: shards %v and the Studio's tables %v", id, shardsIn(f.t, tree), hasOwnTables(tree))
	}
	return tree
}

// blindGufi is a GUFI bin directory whose gufi_query does not know
// --external-copy, so it cannot read GUFI's external databases back.
func (f *buildFixture) blindGufi() string {
	dir := filepath.Join(f.dir, "blind-gufi")
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	put(f.t, filepath.Join(dir, "gufi_query"), "#!/bin/sh\ncase \"$*\" in *--external-copy*) echo \"gufi_query: unrecognized option '--external-copy'\" >&2; exit 1 ;; esac\nexec '"+filepath.Join(testGufi, "gufi_query")+"' \"$@\"\n")
	os.Chmod(filepath.Join(dir, "gufi_query"), 0o755)
	os.Symlink(filepath.Join(testGufi, "gufi_sqlite3"), filepath.Join(dir, "gufi_sqlite3"))
	return dir
}

// folderLibrary builds a library of a folder here holding files.
func (f *buildFixture) folderLibrary(name string, files map[string]string) string {
	f.t.Helper()
	src := filepath.Join(f.dir, name)
	for p, text := range files {
		put(f.t, filepath.Join(src, p), text)
	}
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", name), "label": name, "create": true})
	if code != 200 {
		f.t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	return id
}

// indexMain indexes the main library with an index job.
func (f *buildFixture) indexMain(path string) {
	f.t.Helper()
	code, b := f.call("POST", "/api/index/job", map[string]any{"path": path})
	if code != 200 {
		f.t.Fatalf("index job: %d %v", code, b)
	}
	id := strconv.Itoa(int(b["id"].(float64)))
	for i := 0; i < 600; i++ {
		if _, j := f.call("GET", "/api/index/job/"+id, nil); j["finishedAt"] != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.t.Fatal("the index job did not end")
}

// startsAgain runs what a start runs for libraries an earlier Studio
// converted, at once.
func (f *buildFixture) startsAgain() {
	was := extEarlierDelay
	extEarlierDelay = 0
	defer func() { extEarlierDelay = was }()
	f.s.builds.extConvertEarlier(context.Background())
}

// writeEnded waits for a library's write to end.
func (f *buildFixture) writeEnded(id string) map[string]any {
	f.t.Helper()
	for i := 0; i < 600; i++ {
		if st := f.extStatus(id); st["writing"] == false && (st["extOnly"] == true || st["error"] != nil) {
			return st
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.t.Fatalf("%s: the write did not end: %v", id, f.extStatus(id))
	return nil
}

// At start, a folder library and the main library converted by an earlier
// Studio are written in GUFI's format alone, with the preview on or off:
// their shards read back, the Studio's tables dropped, and search reads
// them as before. A library never converted is left as it was.
func TestExtdbConvertsEarlierConversionsAtStart(t *testing.T) {
	for _, preview := range []bool{true, false} {
		t.Run("preview "+map[bool]string{true: "on", false: "off"}[preview], func(t *testing.T) {
			f := newBuildFixture(t)
			put(t, filepath.Join(f.kb, "notes", "egret.md"), "# Egret\n\nthe little egret roost count\n")
			f.indexMain("")
			f.indexMain("notes")
			papers := f.folderLibrary("papers", map[string]string{"a/heron.md": "# Heron\n\nnotes on the grey heron colony\n", "b.txt": "quarterly figures for the kestrel survey"})
			other := f.folderLibrary("other", map[string]string{"c.txt": "the osprey nest count"})
			f.setPreview(true)
			trees := map[string]string{"kb": f.leftInBothFormats("kb"), papers: f.leftInBothFormats(papers)}
			f.setPreview(preview)
			if got := f.hits("egret", "kb"); !slices.Equal(got, []string{"notes/egret.md"}) {
				t.Fatalf("search of the main library in both formats: %v", got)
			}

			f.startsAgain()
			for id, tree := range trees {
				st := f.writeEnded(id)
				if st["extOnly"] != true || st["error"] != nil || st["format"] != "ext" {
					t.Errorf("%s: written in GUFI's format alone: %v", id, st)
				}
				if hasOwnTables(tree) {
					t.Errorf("%s: the Studio's tables are still there", id)
				}
				if rec := f.s.builds.extRecordOf(id); rec.Dropped == 0 {
					t.Errorf("%s: no db.db recorded as dropped from: %+v", id, rec)
				}
			}
			for q, want := range map[string][]string{"heron": {"a/heron.md"}, "kestrel": {"b.txt"}} {
				if got := f.hits(q, papers); !slices.Equal(got, want) {
					t.Errorf("search for %s: %v", q, got)
				}
			}
			if got := f.hits("egret", "kb"); !slices.Equal(got, []string{"notes/egret.md"}) {
				t.Errorf("search of the main library: %v", got)
			}
			if out, err := runGufiQuery(trees[papers], "kestrel"); err != nil || strings.TrimSpace(out) != "b.txt" {
				t.Errorf("gufi_query: %q %v", out, err)
			}

			// Never converted: no record, no shards, its tables as they were.
			ot := f.extStatus(other)
			if ot["format"] != "studio" || ot["writing"] != false || len(shardsIn(t, ot["index"].(string))) != 0 || !hasOwnTables(ot["index"].(string)) {
				t.Errorf("a library never converted is touched: %v", ot)
			}
			if _, err := os.Stat(f.s.builds.extRecordFile(other)); err == nil {
				t.Errorf("a library never converted has a record")
			}

			// A second start finds nothing left to do.
			f.startsAgain()
			for id := range trees {
				if f.s.builds.extWriting(id) {
					t.Errorf("%s: written again", id)
				}
			}
		})
	}
}

// Where this computer's gufi_query cannot read the shards back, the write
// at start drops nothing: the library keeps both formats, says why, and is
// searched as before.
func TestExtdbEarlierConversionKeptWhereReadBackFails(t *testing.T) {
	f := newBuildFixture(t)
	papers := f.folderLibrary("papers", map[string]string{"a/heron.md": "# Heron\n\nnotes on the grey heron colony\n", "b.txt": "quarterly figures for the kestrel survey"})
	f.setPreview(true)
	tree := f.leftInBothFormats(papers)
	f.setPreview(false)
	real := f.a.Cfg.GufiBin
	f.a.Cfg.GufiBin = f.blindGufi()
	f.startsAgain()
	st := f.writeEnded(papers)
	f.a.Cfg.GufiBin = real
	if st["extOnly"] == true || !strings.HasPrefix(st["error"].(string), "its text stays in the Studio's tables too") {
		t.Errorf("kept in both formats, with why: %v", st)
	}
	if !hasOwnTables(tree) || len(shardsIn(t, tree)) == 0 {
		t.Errorf("both formats are not kept")
	}
	if got := f.hits("kestrel", papers); !slices.Equal(got, []string{"b.txt"}) {
		t.Errorf("search: %v", got)
	}
}
