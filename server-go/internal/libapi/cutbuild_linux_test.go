package libapi

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// A person's library built here, its build killed once its names are in
// place: the next start builds it again, and its words are searched.
func TestALibraryBuildKilledIsBuiltAtTheNextStart(t *testing.T) {
	dir := t.TempDir()
	papers := filepath.Join(dir, "papers")
	put(t, filepath.Join(papers, "intro.md"), "# Introduction\nThe turbine blade study.\n")
	put(t, filepath.Join(papers, "deep", "census.md"), "# Census\nA quokka census.\n")
	hold, said := filepath.Join(dir, "hold"), filepath.Join(dir, "said")
	put(t, hold, "")
	cmd := exec.Command(os.Args[0], "-test.run", "^TestALibraryBuildChild$")
	cmd.Env = append(os.Environ(), "LIBAPI_CUT_DIR="+dir, "LIBAPI_CUT_SAID="+said, "STUDIO_INDEX_HOLD_FILE="+hold)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var id, root string
	end := time.Now().Add(60 * time.Second)
	for {
		if b, err := os.ReadFile(said); err == nil {
			if l := strings.Split(strings.TrimSpace(string(b)), "\n"); len(l) == 2 {
				id, root = l[0], l[1]
				if _, err := os.Stat(filepath.Join(root, "db.db")); err == nil {
					break
				}
			}
		}
		select {
		case err := <-exited:
			t.Fatalf("the child ended first: %v", err)
		default:
		}
		if time.Now().After(end) {
			cmd.Process.Kill()
			t.Fatal("the build's names were never in place")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Held at the start of its text phase, after its documents.
	time.Sleep(time.Second)
	cmd.Process.Kill()
	var ee *exec.ExitError
	if err := <-exited; !errors.As(err, &ee) {
		t.Fatalf("the child: %v", err)
	}
	// Cut short: its names in place, no words yet.
	db, _ := sql.Open("sqlite", sqliteuri.File(filepath.Join(root, "deep", "db.db"), "mode=ro"))
	var words int
	err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'words'").Scan(&words)
	db.Close()
	if err != nil || words != 0 {
		t.Fatalf("after the kill, the tree has words (%d, %v)", words, err)
	}
	f := newBuildFixtureIn(t, dir)
	if l := f.library(id); l == nil || l["build"].(map[string]any)["state"] != "building" {
		t.Fatalf("after the kill: %v", l)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.s.builds.startSync(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	time.Sleep(200 * time.Millisecond)
	l := f.waitReady(id)
	if l["build"].(map[string]any)["state"] != "ready" || !slices.Contains(f.hits("quokka", id), "deep/census.md") {
		t.Fatalf("after the start: %v, hits %v", l["build"], f.hits("quokka", id))
	}
}

// TestALibraryBuildChild is the Studio TestALibraryBuildKilledIsBuiltAtTheNextStart kills.
func TestALibraryBuildChild(t *testing.T) {
	dir := os.Getenv("LIBAPI_CUT_DIR")
	if dir == "" {
		t.Skip("run by TestALibraryBuildKilledIsBuiltAtTheNextStart")
	}
	f := newBuildFixtureIn(t, dir)
	code, r := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": filepath.Join(dir, "papers"), "label": "Papers", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, r)
	}
	lib := r["library"].(map[string]any)
	d := f.s.Reg.AddedDef(lib["id"].(string))
	put(t, os.Getenv("LIBAPI_CUT_SAID"), d.ID+"\n"+d.IndexRoot+"\n")
	select {}
}

// The main library converted to GUFI's format keeps its text in its
// shards, and words, gchunks and gvec are dropped from its db.db files.
// The first start of this version, after an earlier one, must not take it
// for a first build cut off: it begins no build, and does not look again.
func TestAConvertedMainLibraryIsNotTakenForAShortIndex(t *testing.T) {
	for _, c := range []struct {
		name    string
		vectors string // EXTDB_VECTORS
		partway bool   // the write ended by a crash after its shards, every table dropped
		record  bool   // extdb.json kept
	}{
		{"converted", "", false, true},
		{"converted, EXTDB_VECTORS=0", "0", false, true},
		{"stopped partway", "", true, true},
		{"converted, its record gone", "", false, false},
		{"converted with EXTDB_VECTORS=0, its record gone", "0", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.vectors == "" {
				unsetVectorsEnv(t)
			} else {
				t.Setenv(ExtdbVectorsEnv, c.vectors)
			}
			f := newBuildFixture(t)
			put(t, filepath.Join(f.kb, "notes", "egret.md"), "# Egret\n\nthe little egret roost count\n")
			put(t, filepath.Join(f.kb, "plans", "budget.txt"), "the observatory budget")
			ix := f.s.builds.ix()
			if _, err := ix.StartBuild(); err != nil {
				t.Fatal(err)
			}
			for i := 0; ix.Running(); i++ {
				if i > 1200 {
					t.Fatal("the build did not end")
				}
				time.Sleep(50 * time.Millisecond)
			}
			tree := f.a.Cfg.GufiIndex
			f.setPreview(true)
			if c.partway {
				crashWriteAt(f, "kb", "filled")
				dropStudioTables(t, tree)
			} else {
				if code, b := f.call("POST", "/api/extdb/kb/write", nil); code != 200 {
					t.Fatalf("write now: %d %v", code, b)
				}
				if st := f.writeEnded("kb"); st["extOnly"] != true {
					t.Fatalf("not converted: %v", st)
				}
			}
			if left := studioTablesLeft(t, tree); len(left) == len(dbFiles(t, tree)) {
				t.Fatalf("no db.db lost its tables: %v", left)
			}
			record := filepath.Join(f.a.Cfg.IndexDir, "extdb", extdb.RecordFile)
			if _, err := os.Stat(record); err != nil {
				t.Fatal(err)
			}
			if !c.record {
				os.Remove(record)
			}
			// As an earlier version leaves it: no build record, no runs.
			mark := filepath.Join(f.a.Cfg.IndexBase, "index-build.json")
			os.Remove(mark)
			os.Remove(filepath.Join(f.a.Cfg.IndexBase, "index-runs.json"))
			f.restarted()
			ix = f.s.builds.ix()
			ix.StartedForTests(context.Background())
			if ix.Running() || strings.Contains(ix.Log.Tail(50), "finishing it once") {
				t.Fatalf("a build began: %s", ix.Log.Tail(50))
			}
			if b, err := os.ReadFile(mark); err != nil || !strings.Contains(string(b), `"whole"`) {
				t.Fatalf("the record: %s %v", b, err)
			}
		})
	}
}

// crashWriteAt runs Write now on id and ends it at step, as a killed
// process ends it: its mark stays and nothing after step is done.
func crashWriteAt(f *buildFixture, id, step string) {
	f.t.Helper()
	b := f.s.builds
	cut := make(chan struct{})
	extWriteStep = func(s string) {
		if s == step {
			close(cut)
			runtime.Goexit()
		}
	}
	defer func() { extWriteStep = func(string) {} }()
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		f.t.Fatalf("write now: %d %v", code, r)
	}
	select {
	case <-cut:
	case <-time.After(60 * time.Second):
		f.t.Fatal("the write did not reach " + step)
	}
	// The main library's write is one of its index jobs, which the crash
	// leaves running in this process: the restart after ends it.
	if rec := b.extRecordOf(id); rec.ExtOnly || rec.Writer == nil {
		f.t.Fatalf("not a write stopped partway: %+v", rec)
	}
}

// dropStudioTables drops words, gchunks, gvec and gvecmodel from every
// db.db of tree, as a write stopped after its drop leaves them.
func dropStudioTables(t *testing.T, tree string) {
	t.Helper()
	for _, p := range dbFiles(t, tree) {
		db, err := sql.Open("sqlite", sqliteuri.File(p, ""))
		if err != nil {
			t.Fatal(err)
		}
		for _, tb := range []string{"words", "wordf", "gchunks", "gvec", "gvecmodel"} {
			if _, err := db.Exec("DROP TABLE IF EXISTS " + tb); err != nil {
				db.Close()
				t.Fatal(p, err)
			}
		}
		db.Close()
	}
}

func dbFiles(t *testing.T, tree string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" {
			out = append(out, p)
		}
		return nil
	})
	return out
}
