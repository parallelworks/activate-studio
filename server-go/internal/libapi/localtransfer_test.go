package libapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// A transfer writes in a folder library on this computer only where its
// card says Read and write: one the person left Read only, one that can
// only be Read only, and an index connected as it is take nothing and give
// nothing up, and can still be copied out of. A plan made while it could
// be written is refused at the start once it is Read only.
func TestATransferKeepsToTheCard(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	ro, rw, conn := filepath.Join(f.dir, "ro"), filepath.Join(f.dir, "rw"), filepath.Join(f.dir, "conn")
	put(t, filepath.Join(ro, "r.md"), "r\n")
	put(t, filepath.Join(rw, "w.md"), "w\n")
	put(t, filepath.Join(conn, "c.md"), "c\n")
	roID, rwID := f.addLocal(ro, false), f.addLocal(rw, true)
	if code, b := f.call("POST", "/api/libraries", map[string]any{"id": "conn", "indexRoot": f.library(rwID)["indexRoot"], "sourceRoot": conn}); code != 200 {
		t.Fatalf("connect an index: %d %v", code, b)
	}
	var cantID, cant string
	if os.Geteuid() != 0 {
		cant = filepath.Join(f.dir, "cant")
		put(t, filepath.Join(cant, "x.md"), "x\n")
		os.Chmod(cant, 0o555)
		t.Cleanup(func() { os.Chmod(cant, 0o755) })
		cantID = f.addLocal(cant, false)
	}

	xs := transfers.Of(f.a)
	v, _ := xs.OwnerViewer()
	ctx := context.Background()
	at := func(id string) transfers.Location {
		for _, l := range xs.Locations(ctx, v) {
			if l.ID == "library:"+id {
				return l
			}
		}
		t.Fatalf("no location for %s", id)
		return transfers.Location{}
	}
	plan := func(action, src, path, dst string, replace ...bool) (*transfers.Plan, error) {
		var q transfers.Request
		q.Action = action
		q.Options.Replace = len(replace) > 0
		q.Source.Location, q.Source.Paths = "library:"+src, []string{path}
		q.Destination.Location = "library:" + dst
		return xs.Plan(ctx, v, q)
	}
	main := libraries.PrimaryID

	readOnly := map[string]string{
		roID:   transfers.ChosenReadOnly,
		"conn": "connected as it is",
	}
	file := map[string]string{roID: "r.md", "conn": "c.md"}
	if cantID != "" {
		readOnly[cantID] = "the account Studio runs as cannot change files in this folder"
		file[cantID] = "x.md"
	}
	for id, why := range readOnly {
		l := at(id)
		if l.Writable || !strings.Contains(l.ReadOnly, why) || l.Suggest != nil {
			t.Fatalf("%s is offered for transfers: %+v", id, l)
		}
		if _, err := plan(transfers.ActionCopy, main, "main.md", id); err == nil || !strings.Contains(err.Error(), why) {
			t.Fatalf("a copy into %s: %v", id, err)
		}
		if _, err := plan(transfers.ActionMove, id, file[id], rwID); err == nil || !strings.Contains(err.Error(), "copy instead") {
			t.Fatalf("a move out of %s: %v", id, err)
		}
		if _, err := plan(transfers.ActionCopy, id, file[id], rwID); err != nil {
			t.Fatalf("a copy out of %s: %v", id, err)
		}
	}
	// A copy that would replace a file there: refused, the file as it was.
	put(t, filepath.Join(ro, "main.md"), "theirs\n")
	if _, err := plan(transfers.ActionCopy, main, "main.md", roID, true); err == nil || !strings.Contains(err.Error(), transfers.ChosenReadOnly) {
		t.Fatalf("a copy replacing a file in a Read only library: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(ro, "main.md")); string(b) != "theirs\n" {
		t.Fatalf("replaced in a Read only library: %q", b)
	}

	// A move out of one added Read only, and of one made Read only later.
	was := filepath.Join(f.dir, "was")
	put(t, filepath.Join(was, "m.md"), "m\n")
	wasID := f.addLocal(was, true)
	if _, err := plan(transfers.ActionMove, wasID, "m.md", main); err != nil {
		t.Fatalf("a move out of Read and write: %v", err)
	}
	if code, b := f.call("PUT", "/api/libraries/"+wasID+"/write", map[string]any{"write": false}); code != 200 {
		t.Fatalf("turned off: %d %v", code, b)
	}
	for id, name := range map[string]string{roID: "r.md", wasID: "m.md"} {
		if _, err := plan(transfers.ActionMove, id, name, main); err == nil || !strings.Contains(err.Error(), transfers.ChosenReadOnly) {
			t.Fatalf("a move out of %s: %v", id, err)
		}
	}
	for _, p := range []string{filepath.Join(ro, "r.md"), filepath.Join(was, "m.md")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("an original left a Read only library: %v", err)
		}
	}

	if l := at(rwID); !l.Writable {
		t.Fatalf("Read and write is not offered: %+v", l)
	}
	if _, err := plan(transfers.ActionCopy, main, "main.md", rwID); err != nil {
		t.Fatalf("a copy into Read and write: %v", err)
	}

	// Planned while Read and write, started once Read only.
	p, err := plan(transfers.ActionCopy, main, "main.md", rwID)
	if err != nil {
		t.Fatal(err)
	}
	if code, b := f.call("PUT", "/api/libraries/"+rwID+"/write", map[string]any{"write": false}); code != 200 {
		t.Fatalf("turned off: %d %v", code, b)
	}
	if _, err := xs.Start(ctx, v, p.ID, transfers.ByUser, ""); err == nil || !strings.Contains(err.Error(), "Read only") {
		t.Fatalf("started into a library now Read only: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rw, "main.md")); !os.IsNotExist(err) {
		t.Fatal("written in a library now Read only")
	}
}
