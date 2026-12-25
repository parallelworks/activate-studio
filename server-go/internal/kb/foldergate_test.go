package kb

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/links"
)

// While the shared library follows its folders' permissions, the ids the
// server makes (an upload, a link, a job, a download's selection) are let
// through by the route table when they are a person's own, and refused
// when they belong to the shared library. An id that names nothing goes on
// to the route, which answers it as gone. Once a read is built, the shared
// library's ids go on to be read as the person.
func TestServerMadeIDsWithFolderPermissions(t *testing.T) {
	ix := t.TempDir()
	env := map[string]string{"KB_ROOT": t.TempDir(), "INDEX_BASE": ix, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(ix, "no-gufi")}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	m := New(app.New(cfg, slog.New(slog.DiscardHandler), nil, nil))
	prevOwner := JobOwner
	JobOwner = func(*http.Request) string { return "ada" }
	t.Cleanup(func() { JobOwner = prevOwner })

	m.up.mu.Lock()
	if m.up.open == nil {
		m.up.open = map[string]*partUpload{}
	}
	m.up.open["up-shared"] = &partUpload{id: "up-shared", owner: "ada", lib: Library{ID: PrimaryID, Primary: true}}
	m.up.open["up-own"] = &partUpload{id: "up-own", owner: "ada", lib: Library{ID: "u-space-studio"}, space: true}
	m.up.mu.Unlock()

	shared, _ := m.Links.Make(links.Place{Lib: PrimaryID, Rel: "a.txt"}, false, links.Same{}, "ada")
	own, _ := m.Links.Make(links.Place{Owner: "ada", Lib: "u-space-studio", Rel: "a.txt"}, false, links.Same{}, "ada")

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	wait := func(ctx context.Context, _ *JobHandle) (any, error) { <-ctx.Done(); return nil, ctx.Err() }
	sharedJob := m.Jobs.Start(ctx, "move", 1, nil, wait)
	ownJob := m.Jobs.StartFor("ada", ctx, "move", 1, nil, wait)
	jobID := func(o *Obj) string { v, _ := o.Get("id"); return fmt.Sprint(v) }

	selShared := m.sel.put(&selection{owner: "ada", name: "s", shared: true, expires: time.Now().Add(time.Hour)})
	selOwn := m.sel.put(&selection{owner: "ada", name: "o", expires: time.Now().Add(time.Hour)})

	for _, c := range []struct {
		pattern, path string
		refused       bool
	}{
		{"PUT /api/kb/upload-parts/{id}/{n}", "/api/kb/upload-parts/up-shared/1", true},
		{"PUT /api/kb/upload-parts/{id}/{n}", "/api/kb/upload-parts/up-own/1", false},
		{"PUT /api/kb/upload-parts/{id}/{n}", "/api/kb/upload-parts/up-none/1", false},
		{"GET /api/links/{id}", "/api/links/" + shared.ID, true},
		{"GET /api/links/{id}", "/api/links/" + own.ID, false},
		{"GET /api/links/{id}", "/api/links/no-such-link", false},
		{"GET /api/jobs/{id}", "/api/jobs/" + jobID(sharedJob), true},
		{"GET /api/jobs/{id}", "/api/jobs/" + jobID(ownJob), false},
		{"GET /api/jobs/{id}", "/api/jobs/99", false},
		{"GET /api/kb/download-items/{id}", "/api/kb/download-items/" + selShared, true},
		{"GET /api/kb/download-items/{id}", "/api/kb/download-items/" + selOwn, false},
	} {
		method := c.pattern[:indexSpace(c.pattern)]
		r := httptest.NewRequest(method, c.path, nil)
		e := foldergate.Routes[c.pattern]
		f := foldergate.Decide(true, e, c.pattern, r, false)
		// A read of the shared library that is built goes on, to be read
		// as the person (sharedFor); every other is refused here.
		want := c.refused && !foldergate.BuiltRead(e)
		if (f != nil) != want {
			t.Errorf("%s: refused %v, want %v", c.path, f != nil, want)
		}
	}
}

func indexSpace(s string) int {
	for i := range s {
		if s[i] == ' ' {
			return i
		}
	}
	return len(s)
}

// A download listed before the shared library followed its folders'
// permissions holds files found with the Studio's account: while it does,
// it is refused, whoever listed it.
func TestASelectionFromBeforeFolderPermissions(t *testing.T) {
	ix := t.TempDir()
	env := map[string]string{"KB_ROOT": t.TempDir(), "INDEX_BASE": ix, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(ix, "no-gufi")}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	m := New(a)
	os.WriteFile(filepath.Join(cfg.KBRoot, "a.txt"), []byte("zqbefore"), 0o644)
	os.WriteFile(filepath.Join(cfg.KBRoot, "b.txt"), []byte("zqbefore"), 0o644)
	r := httptest.NewRequest("POST", "/api/kb/download-items", strings.NewReader(`{"paths":["a.txt","b.txt"]}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	m.downloadItems(w, r)
	var v struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &v)
	if v.ID == "" {
		t.Fatalf("listing: %d %s", w.Code, w.Body)
	}
	get := func() (*httptest.ResponseRecorder, error) {
		r := httptest.NewRequest("GET", "/api/kb/download-items/"+v.ID, nil)
		r.SetPathValue("id", v.ID)
		w := httptest.NewRecorder()
		err := m.downloadSelection(w, r)
		return w, err
	}
	a.SetFolderState(app.FoldersOn)
	if w, err := get(); err == nil || w.Body.Len() > 0 || !strings.Contains(err.Error(), "download the items again") {
		t.Errorf("a selection from before, with the setting on: %v, %d bytes sent", err, w.Body.Len())
	}
	a.SetFolderState(app.FoldersOff)
	if w, err := get(); err != nil || w.Body.Len() == 0 {
		t.Errorf("the same selection with the setting off again: %v, %d bytes", err, w.Body.Len())
	}
}
