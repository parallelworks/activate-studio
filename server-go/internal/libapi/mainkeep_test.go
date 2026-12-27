package libapi

import (
	"bytes"
	"context"
	"io/fs"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/appstore"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// treeOf is every file and folder under dir, folders with a slash after.
func treeOf(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			rel += "/"
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	slices.Sort(out)
	return out
}

// job is an async job's end, by its id.
func (f *buildFixture) job(b map[string]any) map[string]any {
	f.t.Helper()
	id, ok := b["id"].(float64)
	if !ok {
		f.t.Fatalf("no job: %v", b)
	}
	var j map[string]any
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		_, j = f.call("GET", "/api/jobs/"+strconv.Itoa(int(id)), nil)
		if j["state"] != "running" && j["state"] != "queued" {
			return j
		}
	}
	f.t.Fatalf("job %v did not end", b)
	return nil
}

// A library of a folder inside the main library, one level down (inner)
// and two (notes/deep): the main library does not rename, move or delete
// its folder, or one that holds it, by any way in, and says which library
// and what to do. Moves inside it, and of the files in it, go on.
func TestTheMainLibraryKeepsTheLibrariesInIt(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	put(t, filepath.Join(f.kb, "inner", "a.md"), "a\n")
	put(t, filepath.Join(f.kb, "notes", "deep", "b.md"), "b\n")
	put(t, filepath.Join(f.kb, "notes", "plain.md"), "p\n")
	put(t, filepath.Join(f.kb, "other", "o.md"), "o\n")
	innerID := f.addLocal(filepath.Join(f.kb, "inner"), true)
	deepID := f.addLocal(filepath.Join(f.kb, "notes", "deep"), false)
	inner, deep := f.s.Reg.BuiltDef(innerID).Label, f.s.Reg.BuiltDef(deepID).Label
	const what = ", a library of this Studio. Remove that library first, in Settings, Indexing, Libraries."
	isInner := "This folder is the folder of " + inner + what
	isDeep := "This folder is the folder of " + deep + what
	holdsDeep := "This folder holds " + deep + what
	words := map[string]string{"inner": isInner, "notes/deep": isDeep, "notes": holdsDeep}

	before := treeOf(t, f.kb)
	same := func(way string) {
		t.Helper()
		if got := treeOf(t, f.kb); !slices.Equal(got, before) {
			t.Fatalf("%s changed the main library: %q, was %q", way, got, before)
		}
	}
	skipped := func(way string, b map[string]any, path string) {
		t.Helper()
		for _, s := range b["skipped"].([]any) {
			m := s.(map[string]any)
			if m["path"] == path {
				if m["reason"] != words[path] {
					t.Fatalf("%s of %s: %q", way, path, m["reason"])
				}
				return
			}
		}
		t.Fatalf("%s of %s was not skipped: %v", way, path, b)
	}

	for path, why := range words {
		if code, b := f.call("POST", "/api/kb/rename", map[string]any{"path": path, "name": "renamed"}); code != 409 || !strings.Contains(b["error"].(string), why) {
			t.Fatalf("rename of %s: %d %v", path, code, b)
		}
		same("rename of " + path)
		if code, b := f.call("DELETE", "/api/kb/dir?path="+url.QueryEscape(path), nil); code != 409 || !strings.Contains(b["error"].(string), why) {
			t.Fatalf("delete of %s: %d %v", path, code, b)
		}
		same("delete of " + path)
		if code, b := f.call("DELETE", "/api/kb/dir?async=1&path="+url.QueryEscape(path), nil); code != 409 {
			t.Fatalf("delete in the background of %s: %d %v", path, code, b)
		}
		same("delete in the background of " + path)
		_, b := f.call("POST", "/api/kb/delete", map[string]any{"paths": []string{path}})
		skipped("delete of the paths", b, path)
		same("delete of the paths " + path)
	}
	paths := []string{"inner", "notes/deep", "notes"}
	_, b := f.call("POST", "/api/kb/move", map[string]any{"paths": paths, "dest": "other"})
	for _, p := range paths {
		skipped("move", b, p)
	}
	same("move")
	_, b = f.call("POST", "/api/kb/move", map[string]any{"paths": paths, "dest": "other", "async": true})
	res := f.job(b)["result"].(map[string]any)
	for _, p := range paths {
		skipped("move in the background", res, p)
	}
	same("move in the background")

	// An upload of a file of the folder's name does not take its place.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("files", "inner")
	fw.Write([]byte("x"))
	mw.Close()
	if code, _ := f.raw("POST", "/api/kb/upload?dir=", mw.FormDataContentType(), &buf); code == 200 {
		t.Fatal("an upload replaced a library's folder")
	}
	same("upload")

	// Transfers: a move out, and a sync that deletes, are refused; a copy
	// out is not, and a Replace cannot put a file in the folder's place.
	xs := transfers.Of(f.a)
	v, _ := xs.OwnerViewer()
	ctx := context.Background()
	other := filepath.Join(f.dir, "elsewhere")
	put(t, filepath.Join(other, "inner"), "a file\n")
	os.MkdirAll(filepath.Join(other, "copies"), 0o755)
	elsewhere := f.addLocal(other, true)
	plan := func(action, src string, p []string, dst string, opt func(*transfers.Request)) error {
		var q transfers.Request
		q.Action = action
		q.Source.Location, q.Source.Paths = "library:"+src, p
		q.Destination.Location = "library:" + dst
		if opt != nil {
			opt(&q)
		}
		_, err := xs.Plan(ctx, v, q)
		return err
	}
	main := libraries.PrimaryID
	for path, why := range words {
		if err := plan(transfers.ActionMove, main, []string{path}, elsewhere, nil); err == nil || !strings.Contains(err.Error(), why) {
			t.Fatalf("a transfer moving %s out: %v", path, err)
		}
		if err := plan(transfers.ActionCopy, main, []string{path}, elsewhere, func(q *transfers.Request) { q.Destination.Path = "copies" }); err != nil {
			t.Fatalf("a transfer copying %s out: %v", path, err)
		}
	}
	if err := plan(transfers.ActionSync, elsewhere, []string{""}, main, func(q *transfers.Request) { q.Options.DeleteExtra = true }); err == nil || !strings.Contains(err.Error(), "a library of this Studio") {
		t.Fatalf("a sync deleting in the main library: %v", err)
	}
	var q transfers.Request
	q.Action = transfers.ActionCopy
	q.Source.Location, q.Source.Paths = "library:"+elsewhere, []string{"inner"}
	q.Destination.Location = "library:" + main
	q.Options.Replace = true
	if _, err := xs.Plan(ctx, v, q); err == nil || !strings.Contains(err.Error(), "cannot be replaced") {
		t.Fatalf("a transfer replacing the folder with a file: %v", err)
	}
	same("a transfer replacing with a file of the folder's name")

	// A library the viewer is not listed for is not named.
	t.Setenv("STUDIO_HOME_CLUSTER", "pw://someone/home")
	evesRoot := filepath.Join(f.kb, "shared", "eve")
	os.MkdirAll(evesRoot, 0o755)
	if err := f.s.Reg.Users().Save("eve", []libraries.UserDef{{ID: "u-eve-notes", Label: "Eve's notes", Site: "pw://someone/home", SourceRoot: &evesRoot}}); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(f.kb, "shared")
	if why := f.s.localHolds(kb.Library{ID: main}, shared, "bob"); why != "This folder holds the folder of a person's own library on this Studio, so it is not renamed, moved or deleted here." {
		t.Fatalf("to another person: %q", why)
	}
	if why := f.s.localHolds(kb.Library{ID: main}, shared, "eve"); !strings.Contains(why, "Eve's notes") {
		t.Fatalf("to its owner: %q", why)
	}
	os.RemoveAll(shared)
	before = treeOf(t, f.kb)

	// An app's own store in the main library (the home folder, on a Mac).
	goos, home := appstore.GOOS, appstore.Home
	t.Cleanup(func() { appstore.GOOS, appstore.Home = goos, home })
	kbDir := f.kb
	appstore.GOOS, appstore.Home = "darwin", func() string { return kbDir }
	put(t, filepath.Join(f.kb, "Library", "Mail", "m.emlx"), "m\n")
	before = treeOf(t, f.kb)
	if code, b := f.call("DELETE", "/api/kb/dir?path=Library", nil); code != 403 {
		t.Fatalf("delete of ~/Library: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/kb/rename", map[string]any{"path": "Library", "name": "Old"}); code != 403 {
		t.Fatalf("rename of ~/Library: %d %v", code, b)
	}
	same("an app's store")
	appstore.GOOS, appstore.Home = goos, home

	// What is in such a folder moves and is renamed as any file.
	if code, b := f.call("POST", "/api/kb/rename", map[string]any{"path": "inner/a.md", "name": "a2.md"}); code != 200 {
		t.Fatalf("rename in a library's folder: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/kb/move", map[string]any{"paths": []string{"notes/deep/b.md"}, "dest": "notes"}); code != 200 || len(b["moved"].([]any)) != 1 {
		t.Fatalf("a move out of a library's folder: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/kb/move", map[string]any{"paths": []string{"notes/plain.md"}, "dest": "notes/deep"}); code != 200 || len(b["moved"].([]any)) != 1 {
		t.Fatalf("a move into a library's folder: %d %v", code, b)
	}
	for _, p := range []string{"inner/a2.md", "notes/b.md", "notes/deep/plain.md"} {
		if _, err := os.Stat(filepath.Join(f.kb, filepath.FromSlash(p))); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	f.s.builds.followed(innerID)
	f.s.builds.followed(deepID)
	eventually(t, "the main library's index", func() bool { return !f.s.ix().Indexing() })
}
