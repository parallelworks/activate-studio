package libapi

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/appstore"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// addLocal adds the folder src as a library built here, Read and write when
// write says so, and gives its id once built.
func (f *buildFixture) addLocal(src string, write bool) string {
	f.t.Helper()
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "write": write, "depth": "text"})
	if code != 200 {
		f.t.Fatalf("add %s: %d %v", src, code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	return id
}

func (f *buildFixture) upload(id, dir, name, text string) (int, map[string]any) {
	f.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("files", name)
	fw.Write([]byte(text))
	mw.Close()
	return f.raw("POST", "/api/kb/upload?library="+id+"&dir="+url.QueryEscape(dir), mw.FormDataContentType(), &buf)
}

// eventually waits for cond, as an index that follows a write in the
// background takes it.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	end := time.Now().Add(30 * time.Second)
	for time.Now().Before(end) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: not in 30 s", what)
}

func onDisk(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

// Every write the Library makes in a library of a folder on this computer
// that the person chose Read and write for, on a Studio nobody signs in to:
// on disk at once, and in the index without the 5 minute sync, with no row
// left of what a rename or a delete took away.
func TestALocalLibraryTakesEveryWrite(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "notes")
	put(t, filepath.Join(src, "plans", "pump.md"), "the pump curve is flat\n")
	put(t, filepath.Join(src, "top.md"), "# top\n")

	code, b := f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": src})
	if w, _ := b["write"].(map[string]any); code != 200 || w["offered"] != true {
		t.Fatalf("check: %d %v", code, b)
	}
	id := f.addLocal(src, true)
	l := f.library(id)
	if l["writable"] != true || l["access"].(map[string]any)["write"] != true {
		t.Fatalf("not writable: %v", l)
	}
	if wc, _ := l["writeChoice"].(map[string]any); wc["on"] != true || wc["why"] != nil {
		t.Fatalf("choice: %v", l["writeChoice"])
	}
	follow := func() { f.s.builds.followed(id) }

	// Upload, new folder, new file and its save.
	if code, b := f.upload(id, "plans", "valve.md", "the valve sticks when cold"); code != 200 {
		t.Fatalf("upload: %d %v", code, b)
	}
	if got := onDisk(t, filepath.Join(src, "plans", "valve.md")); got != "the valve sticks when cold" {
		t.Fatalf("uploaded %q", got)
	}
	follow()
	want(t, "valve", f.hits("sticks", id), []string{"plans/valve.md"})

	if code, b := f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "plans/old", "library": id}); code != 200 {
		t.Fatalf("mkdir: %d %v", code, b)
	}
	if code, b := f.raw("PUT", "/api/kb/text?library="+id+"&path=plans/fresh.md&base=none", "text/plain", strings.NewReader("first draft")); code != 200 {
		t.Fatalf("new file: %d %v", code, b)
	}
	code, b = f.call("GET", "/api/kb/text?library="+id+"&path=plans/fresh.md", nil)
	if code != 200 || b["content"] != "first draft" {
		t.Fatalf("open: %d %v", code, b)
	}
	v := b["version"].(string)
	if code, b := f.raw("PUT", "/api/kb/text?library="+id+"&path=plans/fresh.md&base="+v, "text/plain", strings.NewReader("second draft with gaskets")); code != 200 {
		t.Fatalf("save: %d %v", code, b)
	}
	// A change on disk since it was opened is not written over.
	put(t, filepath.Join(src, "plans", "fresh.md"), "theirs")
	if code, b := f.raw("PUT", "/api/kb/text?library="+id+"&path=plans/fresh.md&base="+v, "text/plain", strings.NewReader("mine")); code != 409 || b["conflict"] != "changed" {
		t.Fatalf("a changed file: %d %v", code, b)
	}
	if got := onDisk(t, filepath.Join(src, "plans", "fresh.md")); got != "theirs" {
		t.Fatalf("written over: %q", got)
	}

	// Rename: the index has the new name and nothing of the old.
	if code, b := f.call("POST", "/api/kb/rename", map[string]any{"library": id, "path": "plans/pump.md", "name": "pump curve.md"}); code != 200 {
		t.Fatalf("rename: %d %v", code, b)
	}
	follow()
	want(t, "renamed", f.hits("flat", id), []string{"plans/pump curve.md"})
	// Case only, which a disk that ignores case finds is the same file.
	if code, b := f.call("POST", "/api/kb/rename", map[string]any{"library": id, "path": "plans/pump curve.md", "name": "Pump curve.md"}); code != 200 {
		t.Fatalf("case-only rename: %d %v", code, b)
	}
	follow()
	want(t, "case", f.hits("flat", id), []string{"plans/Pump curve.md"})

	// Move, never over something there; a copy beside it.
	if code, b := f.call("POST", "/api/kb/move", map[string]any{"library": id, "paths": []string{"plans/valve.md"}, "dest": "plans/old"}); code != 200 {
		t.Fatalf("move: %d %v", code, b)
	}
	put(t, filepath.Join(src, "plans", "valve.md"), "a new valve")
	code, b = f.call("POST", "/api/kb/move", map[string]any{"library": id, "paths": []string{"plans/valve.md"}, "dest": "plans/old"})
	if code != 200 || len(b["moved"].([]any)) != 0 || len(b["skipped"].([]any)) != 1 {
		t.Fatalf("a move over a file there: %d %v", code, b)
	}
	if got := onDisk(t, filepath.Join(src, "plans", "old", "valve.md")); got != "the valve sticks when cold" {
		t.Fatalf("moved over: %q", got)
	}
	if code, b := f.call("POST", "/api/kb/copy", map[string]any{"library": id, "paths": []string{"plans/old"}, "dest": ""}); code != 200 {
		t.Fatalf("copy: %d %v", code, b)
	}
	if got := onDisk(t, filepath.Join(src, "old", "valve.md")); got != "the valve sticks when cold" {
		t.Fatalf("copied %q", got)
	}
	follow()
	want(t, "moved and copied", f.hits("sticks", id), []string{"old/valve.md", "plans/old/valve.md"})
	if ents, _ := os.ReadDir(filepath.Join(f.base, "copies")); len(ents) != 0 {
		t.Errorf("a copy's record was left: %v", ents)
	}

	// Delete a file and a folder; never the library's own folder.
	if code, b := f.call("DELETE", "/api/kb/file?library="+id+"&path=old/valve.md", nil); code != 200 {
		t.Fatalf("delete file: %d %v", code, b)
	}
	if code, b := f.call("DELETE", "/api/kb/dir?library="+id+"&path=plans/old", nil); code != 200 {
		t.Fatalf("delete folder: %d %v", code, b)
	}
	if _, err := os.Stat(filepath.Join(src, "plans", "old")); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
	if code, _ := f.call("DELETE", "/api/kb/dir?library="+id+"&path=", nil); code < 400 {
		t.Errorf("the library's own folder: %d", code)
	}
	if code, _ := f.call("POST", "/api/kb/rename", map[string]any{"library": id, "path": "", "name": "x"}); code < 400 {
		t.Errorf("a rename of the library's own folder: %d", code)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal(err)
	}
	follow()
	if got := f.hits("sticks", id); len(got) != 0 {
		t.Fatalf("deleted files still found: %v", got)
	}

	// The Studio's restart: still right, on disk and in search.
	l = f.library(id)
	if l["writable"] != true {
		t.Fatalf("after the writes: %v", l)
	}
	want(t, "after all", f.hits("gaskets theirs flat", id), f.hits("gaskets theirs flat", id))
}

// The choice: off for a library added before it, or added Read only;
// turned on and off on its card; never where the account cannot write,
// and never on a Studio people sign in to, whatever is stored.
func TestTheWriteChoice(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "docs")
	put(t, filepath.Join(src, "a.md"), "alpha\n")
	id := f.addLocal(src, false)
	if l := f.library(id); l["writable"] != false || l["writeChoice"].(map[string]any)["on"] != false {
		t.Fatalf("added read only: %v", l)
	}
	if code, _ := f.upload(id, "", "b.md", "beta"); code != 403 {
		t.Fatalf("an upload to a read only library: %d", code)
	}
	if _, err := os.Stat(filepath.Join(src, "b.md")); !os.IsNotExist(err) {
		t.Fatal("written in a read only library")
	}
	if code, b := f.call("PUT", "/api/libraries/"+id+"/write", map[string]any{"write": true}); code != 200 || b["library"].(map[string]any)["writable"] != true {
		t.Fatalf("turned on: %d %v", code, b)
	}
	if code, b := f.upload(id, "", "b.md", "beta"); code != 200 {
		t.Fatalf("an upload once on: %d %v", code, b)
	}
	if code, b := f.call("PUT", "/api/libraries/"+id+"/write", map[string]any{"write": false}); code != 200 || b["library"].(map[string]any)["writable"] != false {
		t.Fatalf("turned off: %d %v", code, b)
	}
	if code, _ := f.upload(id, "", "c.md", "gamma"); code != 403 {
		t.Fatalf("an upload once off: %d", code)
	}

	// The stored field alone: an older Studio's list loads, and reads it.
	raw, _ := os.ReadFile(filepath.Join(f.base, "libraries.json"))
	if strings.Contains(string(raw), `"write"`) {
		t.Fatalf("off is not stored: %s", raw)
	}
	f.call("PUT", "/api/libraries/"+id+"/write", map[string]any{"write": true})
	raw, _ = os.ReadFile(filepath.Join(f.base, "libraries.json"))
	if !strings.Contains(string(raw), `"write": true`) {
		t.Fatalf("on is stored: %s", raw)
	}

	// A folder the account cannot write: why, and no choice.
	if os.Geteuid() != 0 {
		ro := filepath.Join(f.dir, "ro")
		put(t, filepath.Join(ro, "x.md"), "x\n")
		os.Chmod(ro, 0o555)
		t.Cleanup(func() { os.Chmod(ro, 0o755) })
		_, b := f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": ro})
		if w := b["write"].(map[string]any); w["offered"] != false || w["why"] != libraries.NotWritable {
			t.Fatalf("check of a folder that cannot be written: %v", w)
		}
		if code, _ := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": ro, "write": true}); code != 409 {
			t.Fatalf("added Read and write: %d", code)
		}
		rid := f.addLocal(ro, false)
		if code, _ := f.call("PUT", "/api/libraries/"+rid+"/write", map[string]any{"write": true}); code != 409 {
			t.Fatalf("turned on: %d", code)
		}
	}

	// Sign-in on: what is stored counts for nothing, at the server.
	reg := libraries.New(libraries.Options{KBRoot: f.kb, IndexBase: f.base, GufiIndex: filepath.Join(f.base, "gufi", "kb"), AuthEnabled: true, Getenv: func(string) string { return "" }})
	defer reg.Close(time.Second)
	if d := reg.AddedDef(id); d == nil || !d.Write {
		t.Fatalf("the stored choice: %v", d)
	}
	for _, l := range reg.List("", libraries.Deployment) {
		if l.ID == id && (l.Writable || l.Local || l.WriteChoice != nil) {
			t.Fatalf("with sign-in on: writable %v local %v choice %v", l.Writable, l.Local, l.WriteChoice)
		}
	}
	lib := ToKB(libraries.Library{ID: id, Label: "docs", SourceRoot: src, Writable: true, Local: true})
	// Sign-in on, as the hooks see it.
	kb.SetLocalHooks(&kb.LocalHooks{Allowed: func() bool { return false }})
	defer f.s.wireLocalWrite()
	if err := kb.FilesOf(lib).Mkdir(nil, lib, "never"); err == nil {
		t.Fatal("written with sign-in on")
	}
	if err := kb.RequireWritable(lib); err == nil {
		t.Fatal("the main library's own writes would take it")
	}
}

// A library inside the main library's folder: Add says so, and a write
// through either reaches the other's index, both ways, with no row left of
// what a rename took away.
func TestALibraryInsideTheMainOne(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	sub := filepath.Join(f.kb, "projects")
	put(t, filepath.Join(sub, "gear.md"), "the gear ratio is odd\n")
	// The main library's index first.
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		t.Fatalf("index main: %d %v", code, b)
	}
	eventually(t, "the main library's build", func() bool { return !f.s.ix().Indexing() && len(f.hits("gear", "kb")) > 0 })
	_, b := f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": sub})
	ov, _ := b["overlap"].([]any)
	if len(ov) != 1 || !strings.Contains(ov[0].(map[string]any)["text"].(string), "is in "+f.s.kbLabel()+" already, where you can change its files.") || ov[0].(map[string]any)["path"] != "projects" || ov[0].(map[string]any)["in"] != true {
		t.Fatalf("overlap: %v", b["overlap"])
	}
	// The main folder itself: the step fails as before, and Add says why.
	_, b = f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": f.kb})
	ov, _ = b["overlap"].([]any)
	if len(ov) != 1 || ov[0].(map[string]any)["library"] != "kb" || ov[0].(map[string]any)["path"] != "" || ov[0].(map[string]any)["in"] != true {
		t.Fatalf("the main folder itself: %v", b["overlap"])
	}
	// A folder holding the main one.
	_, b = f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": filepath.Dir(f.kb)})
	ov, _ = b["overlap"].([]any)
	if len(ov) == 0 || ov[0].(map[string]any)["library"] != "kb" || ov[0].(map[string]any)["in"] != false || !strings.Contains(ov[0].(map[string]any)["text"].(string), "holds") {
		t.Fatalf("holding the main folder: %v", b["overlap"])
	}
	id := f.addLocal(sub, true)
	// Exactly another library's folder.
	_, b = f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": sub})
	ov, _ = b["overlap"].([]any)
	if len(ov) != 2 || ov[1].(map[string]any)["library"] != id || ov[1].(map[string]any)["path"] != "" || ov[1].(map[string]any)["in"] != true {
		t.Fatalf("another library's folder: %v", b["overlap"])
	}
	want(t, "main before", f.hits("ratio", "kb"), []string{"projects/gear.md"})

	// Through the library: the main library follows.
	if code, b := f.call("POST", "/api/kb/rename", map[string]any{"library": id, "path": "gear.md", "name": "gears.md"}); code != 200 {
		t.Fatalf("rename: %d %v", code, b)
	}
	eventually(t, "main follows a rename in the library", func() bool {
		return slices.Equal(f.hits("ratio", "kb"), []string{"projects/gears.md"})
	})
	f.s.builds.followed(id)
	want(t, "library", f.hits("ratio", id), []string{"gears.md"})

	// Through the main library: the library follows.
	if code, b := f.call("POST", "/api/kb/rename", map[string]any{"library": "kb", "path": "projects/gears.md", "name": "cogs.md"}); code != 200 {
		t.Fatalf("rename in main: %d %v", code, b)
	}
	eventually(t, "the library follows a rename in main", func() bool {
		return slices.Equal(f.hits("ratio", id), []string{"cogs.md"})
	})
	want(t, "main", f.hits("ratio", "kb"), []string{"projects/cogs.md"})
}

// On a Mac, ~/Library is the apps' own: a library over it is read only, and
// in one that holds it (the home folder) a write there is refused, as is a
// rename, move or delete of a folder that holds it or of a cloud drive's
// root; the cloud drives' folders are written as any other.
func TestAppStores(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	home := filepath.Join(f.dir, "Home")
	put(t, filepath.Join(home, "Library", "Mail", "V10", "box.emlx"), "mail\n")
	put(t, filepath.Join(home, "Library", "CloudStorage", "Drive-me", "plan.md"), "plan\n")
	put(t, filepath.Join(home, "Notes", "n.md"), "note\n")
	appstore.GOOS = "darwin"
	appstore.Home = func() string { return home }
	t.Cleanup(func() { appstore.GOOS, appstore.Home = "linux", func() string { h, _ := os.UserHomeDir(); return h } })

	// Case as a Mac's disk ignores it.
	_, b := f.call("POST", "/api/libraries/build/check", map[string]any{"sourceRoot": filepath.Join(home, "library", "Mail")})
	if w := b["write"].(map[string]any); w["offered"] != false || !strings.Contains(w["why"].(string), "~/Library") {
		t.Fatalf("mail's check: %v", w)
	}
	mail := f.addLocal(filepath.Join(home, "Library", "Mail"), false)
	if code, _ := f.call("PUT", "/api/libraries/"+mail+"/write", map[string]any{"write": true}); code != 409 {
		t.Fatalf("mail made writable: %d", code)
	}

	id := f.addLocal(home, true)
	if code, b := f.upload(id, "Notes", "m.md", "more"); code != 200 {
		t.Fatalf("an upload in the home folder: %d %v", code, b)
	}
	if code, b := f.upload(id, "Library/Mail", "x.emlx", "x"); code != 403 {
		t.Fatalf("an upload into Mail's store: %d %v", code, b)
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "Mail", "x.emlx")); !os.IsNotExist(err) {
		t.Fatal("written in Mail's store")
	}
	for _, p := range []string{"Library", "Library/Mail/V10/box.emlx", "Library/CloudStorage", "Library/CloudStorage/Drive-me"} {
		if code, b := f.call("DELETE", "/api/kb/dir?library="+id+"&path="+url.QueryEscape(p), nil); code == 200 {
			t.Errorf("deleted %s: %v", p, b)
		}
		if code, b := f.call("POST", "/api/kb/rename", map[string]any{"library": id, "path": p, "name": "gone"}); code == 200 {
			t.Errorf("renamed %s: %v", p, b)
		}
	}
	code, b := f.call("POST", "/api/kb/move", map[string]any{"library": id, "paths": []string{"Library/CloudStorage/Drive-me"}, "dest": "Notes"})
	if code == 200 && len(b["moved"].([]any)) > 0 {
		t.Errorf("moved a cloud drive's root: %v", b)
	}
	// In a cloud drive's folder, files are written as anywhere else.
	if code, b := f.upload(id, "Library/CloudStorage/Drive-me", "new.md", "new"); code != 200 {
		t.Fatalf("an upload in a cloud drive's folder: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/kb/rename", map[string]any{"library": id, "path": "Library/CloudStorage/Drive-me/plan.md", "name": "plan 2.md"}); code != 200 {
		t.Fatalf("a rename in a cloud drive's folder: %d %v", code, b)
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "Mail", "V10", "box.emlx")); err != nil {
		t.Fatal(err)
	}
}

// A folder reached through a link is written as the folder it leads to.
func TestALocalLibraryThroughALink(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	real := filepath.Join(f.dir, "real")
	put(t, filepath.Join(real, "a.md"), "alpha\n")
	link := filepath.Join(f.dir, "linked")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	id := f.addLocal(link, true)
	if code, b := f.upload(id, "", "b.md", "the bravo words"); code != 200 {
		t.Fatalf("upload: %d %v", code, b)
	}
	if got := onDisk(t, filepath.Join(real, "b.md")); got != "the bravo words" {
		t.Fatalf("written %q", got)
	}
	f.s.builds.followed(id)
	want(t, "found", f.hits("bravo", id), []string{"b.md"})
}

// The library's own folder is never deleted, moved or renamed, whoever
// asks LocalFiles (the routes refuse it before; the chat's delete reaches
// it another way); nor is a folder that holds another library's folder or
// the main one, from a wider library.
func TestTheFoldersALocalLibraryKeeps(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	wide := filepath.Join(f.dir, "wide")
	put(t, filepath.Join(wide, "inner", "a.md"), "inner text\n")
	put(t, filepath.Join(wide, "other", "b.md"), "other text\n")
	inner := f.addLocal(filepath.Join(wide, "inner"), false)
	id := f.addLocal(wide, true)
	lib := ToKB(libraries.Library{ID: id, Label: "wide", SourceRoot: wide, Writable: true, Local: true})
	r := httptest.NewRequest("POST", "/", nil)
	for _, rel := range []string{"", "/", "//", ".", "other/.."} {
		if d, sk, err := kb.LocalFiles.Delete(r, lib, []string{rel}); err != nil || len(d) != 0 || len(sk) != 1 {
			t.Fatalf("delete %q: %v %v %v", rel, d, sk, err)
		}
		if _, err := kb.LocalFiles.Rename(r, lib, rel, "gone"); err == nil {
			t.Fatalf("rename %q", rel)
		}
		if m, sk, err := kb.LocalFiles.Move(r, lib, []string{rel}, "other"); err != nil || len(m) != 0 || len(sk) != 1 {
			t.Fatalf("move %q: %v %v %v", rel, m, sk, err)
		}
	}
	if onDisk(t, filepath.Join(wide, "other", "b.md")) != "other text\n" {
		t.Fatal("the library's folder changed")
	}

	label := f.s.Reg.BuiltDef(inner).Label
	holds := "This folder is the folder of " + label + ", a library of this Studio. Remove that library first, in Settings, Indexing, Libraries."
	if _, err := kb.LocalFiles.Rename(r, lib, "inner", "moved"); err == nil || !strings.Contains(err.Error(), holds) {
		t.Fatalf("rename of another library's folder: %v", err)
	}
	if _, sk, _ := kb.LocalFiles.Delete(r, lib, []string{"inner"}); len(sk) != 1 || sk[0].Reason != holds {
		t.Fatalf("delete of another library's folder: %v", sk)
	}
	if code, b := f.call("POST", "/api/kb/move", map[string]any{"library": id, "paths": []string{"inner"}, "dest": "other"}); code == 200 && len(b["moved"].([]any)) != 0 {
		t.Fatalf("moved through the route: %v", b)
	}
	if onDisk(t, filepath.Join(wide, "inner", "a.md")) != "inner text\n" {
		t.Fatal("the other library's folder changed")
	}
	// What is in it is written as any other file.
	if _, err := kb.LocalFiles.Rename(r, lib, "inner/a.md", "c.md"); err != nil {
		t.Fatal(err)
	}
	if why := f.s.localHolds(kb.Library{ID: id}, nil)(filepath.Dir(f.kb), false); !strings.Contains(why, ", the main library of this Studio. Change its folder first.") {
		t.Fatalf("holding the main library: %q", why)
	}
	if why := f.s.localHolds(kb.Library{ID: id}, nil)(filepath.Join(wide, "other"), false); why != "" {
		t.Fatalf("a plain folder: %q", why)
	}
}

// A write's sync reads only the folders it touched: what the last whole
// sync recorded it could not read elsewhere stays on the card.
func TestAWriteKeepsWhatCouldNotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "notes")
	put(t, filepath.Join(src, "open", "a.md"), "a\n")
	put(t, filepath.Join(src, "shut", "b.md"), "b\n")
	id := f.addLocal(src, true)
	os.Chmod(filepath.Join(src, "shut"), 0)
	defer os.Chmod(filepath.Join(src, "shut"), 0o755)
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	shut := func() bool {
		d := f.s.Reg.ReadDenied(id)
		return d != nil && slices.Contains(d.Folders, filepath.Join(src, "shut"))
	}
	if !shut() {
		t.Fatalf("not recorded: %+v", f.s.Reg.ReadDenied(id))
	}
	if code, b := f.upload(id, "open", "c.md", "c\n"); code != 200 {
		t.Fatalf("upload: %d %v", code, b)
	}
	f.s.builds.followed(id)
	if !shut() {
		t.Fatalf("lost after a write elsewhere: %+v", f.s.Reg.ReadDenied(id))
	}
	if code, b := f.upload(id, "", "d.md", "d\n"); code != 200 {
		t.Fatalf("upload: %d %v", code, b)
	}
	f.s.builds.followed(id)
	if !shut() {
		t.Fatalf("lost after a write at the top: %+v", f.s.Reg.ReadDenied(id))
	}
}
