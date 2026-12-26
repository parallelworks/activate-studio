package libapi

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
