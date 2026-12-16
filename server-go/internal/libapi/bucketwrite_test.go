package libapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// tree is a bucket library's folder as the Library lists it, from its
// index: folders with a slash after.
func (f *buildFixture) tree(id, rel string) []string {
	f.t.Helper()
	code, b := f.call("GET", "/api/kb/tree?library="+id+"&path="+url.QueryEscape(rel), nil)
	if code != 200 {
		f.t.Fatalf("tree %s: %d %v", rel, code, b)
	}
	var out []string
	for _, e := range b["entries"].([]any) {
		m := e.(map[string]any)
		n := m["name"].(string)
		if m["type"] == "dir" {
			n += "/"
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (f *buildFixture) raw(method, u, ctype string, body io.Reader) (int, map[string]any) {
	f.t.Helper()
	r := httptest.NewRequest(method, u, body)
	r.Header.Set("Content-Type", ctype)
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m
}

func want(t *testing.T, what string, got, exp []string) {
	t.Helper()
	if !slices.Equal(got, exp) {
		t.Fatalf("%s: %q, want %q", what, got, exp)
	}
}

// The Library's writes in a library of an ACTIVATE bucket, on a Studio of
// one: each made in the bucket with the person's own sign-in, and taken by
// the library's index at once, with no listing; a save checks the object
// is as it was opened; a refusal is said in one line and leaves the
// library read only until it is listed again.
func TestPWBucketWrites(t *testing.T) {
	needTrace(t)
	p := newFakePlatform(t)
	t.Setenv("PW_API_KEY", "key-me")
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	f.s.builds.pwb.base = p.base
	p.object("me", "notes/a.txt", "alpha")
	p.object("me", "notes/deep/b.txt", "beta")
	p.object("me", "top.md", "# top")

	code, b := f.call("POST", "/api/libraries/bucket", map[string]any{"bucket": "pw://me/papers"})
	if code != 200 {
		t.Fatalf("add: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	l := f.waitReady(id)
	if l["writable"] != true || l["access"].(map[string]any)["write"] != true {
		t.Fatalf("not writable: %v", l)
	}
	listings := strings.Count(p.file("runs"), "get-token")
	want(t, "top", f.tree(id, ""), []string{"notes/", "top.md"})

	// Add folder: an empty object named with a slash, as ACTIVATE makes one.
	if code, b := f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "notes/new", "library": id}); code != 200 {
		t.Fatalf("mkdir: %d %v", code, b)
	}
	want(t, "keys", p.keys("me"), []string{"notes/a.txt", "notes/deep/b.txt", "notes/new/", "top.md"})
	want(t, "notes", f.tree(id, "notes"), []string{"a.txt", "deep/", "new/"})
	if code, _ := f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "notes/new", "library": id}); code != 409 {
		t.Errorf("a folder made twice: %d", code)
	}

	// Upload, into the new folder.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("files", "up.txt")
	fw.Write([]byte("uploaded words"))
	mw.Close()
	if code, b := f.raw("POST", "/api/kb/upload?library="+id+"&dir=notes/new", mw.FormDataContentType(), &buf); code != 200 {
		t.Fatalf("upload: %d %v", code, b)
	}
	if got := p.file("stores/me/notes/new/up.txt"); got != "uploaded words" {
		t.Fatalf("uploaded %q", got)
	}
	want(t, "new", f.tree(id, "notes/new"), []string{"up.txt"})

	// New file, then edit and save it.
	if code, b := f.raw("PUT", "/api/kb/text?library="+id+"&path=notes/fresh.md&base=none", "text/plain", strings.NewReader("first")); code != 200 {
		t.Fatalf("new file: %d %v", code, b)
	}
	if code, _ := f.raw("PUT", "/api/kb/text?library="+id+"&path=notes/fresh.md&base=none", "text/plain", strings.NewReader("again")); code != 409 {
		t.Errorf("a new file over one: %d", code)
	}
	code, b = f.call("GET", "/api/kb/text?library="+id+"&path=notes/fresh.md", nil)
	if code != 200 || b["content"] != "first" {
		t.Fatalf("open: %d %v", code, b)
	}
	v := b["version"].(string)
	if code, b := f.raw("PUT", "/api/kb/text?library="+id+"&path=notes/fresh.md&base="+v, "text/plain", strings.NewReader("second")); code != 200 {
		t.Fatalf("save: %d %v", code, b)
	}
	if got := p.file("stores/me/notes/fresh.md"); got != "second" {
		t.Fatalf("saved %q", got)
	}
	// Someone else's change since it was opened is not written over.
	code, b = f.call("GET", "/api/kb/text?library="+id+"&path=notes/fresh.md", nil)
	v = b["version"].(string)
	p.object("me", "notes/fresh.md", "theirs")
	if code, b := f.raw("PUT", "/api/kb/text?library="+id+"&path=notes/fresh.md&base="+v, "text/plain", strings.NewReader("mine")); code != 409 || b["conflict"] != "changed" {
		t.Fatalf("a changed file: %d %v", code, b)
	}
	if got := p.file("stores/me/notes/fresh.md"); got != "theirs" {
		t.Fatalf("written over: %q", got)
	}

	// Rename and move: copied, then deleted.
	if code, b := f.call("POST", "/api/kb/rename?library="+id, map[string]any{"path": "notes/a.txt", "name": "a2.txt", "library": id}); code != 200 {
		t.Fatalf("rename: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/kb/move?library="+id, map[string]any{"paths": []string{"notes/deep", "top.md"}, "dest": "notes/new", "library": id}); code != 200 || len(b["moved"].([]any)) != 2 {
		t.Fatalf("move: %d %v", code, b)
	}
	want(t, "keys", p.keys("me"), []string{"notes/a2.txt", "notes/fresh.md", "notes/new/", "notes/new/deep/b.txt", "notes/new/top.md", "notes/new/up.txt"})
	want(t, "notes", f.tree(id, "notes"), []string{"a2.txt", "fresh.md", "new/"})
	want(t, "new", f.tree(id, "notes/new"), []string{"deep/", "top.md", "up.txt"})
	want(t, "deep", f.tree(id, "notes/new/deep"), []string{"b.txt"})
	if h := f.hits("a2", id); !slices.Equal(h, []string{"notes/a2.txt"}) {
		t.Errorf("search finds the renamed file: %v", h)
	}

	// Copy, named as the main library names copies.
	if code, b := f.call("POST", "/api/kb/copy?library="+id, map[string]any{"paths": []string{"notes/a2.txt", "notes/new/deep"}, "dest": "notes", "library": id}); code != 200 || len(b["copied"].([]any)) != 2 {
		t.Fatalf("copy: %d %v", code, b)
	}
	want(t, "notes", f.tree(id, "notes"), []string{"a2 copy.txt", "a2.txt", "deep/", "fresh.md", "new/"})

	// How many objects a delete removes, said first; then the delete.
	if code, b := f.call("GET", "/api/libraries/"+id+"/bucket/count?path=notes/new&path=notes/a2.txt", nil); code != 200 || b["objects"] != float64(4) {
		t.Fatalf("count: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/kb/delete?library="+id, map[string]any{"paths": []string{"notes/new", "notes/a2.txt"}, "library": id}); code != 200 || len(b["deleted"].([]any)) != 2 {
		t.Fatalf("delete: %d %v", code, b)
	}
	want(t, "keys", p.keys("me"), []string{"notes/a2 copy.txt", "notes/deep/b.txt", "notes/fresh.md"})
	want(t, "notes", f.tree(id, "notes"), []string{"a2 copy.txt", "deep/", "fresh.md"})

	// A large file, in parts.
	srv := httptest.NewServer(f.mux)
	defer srv.Close()
	big := bytes.Repeat([]byte("0123456789"), kb.UploadPart/10+20)
	post := func(method, u string, body io.Reader) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+u, body)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		raw, _ := io.ReadAll(res.Body)
		json.Unmarshal(raw, &m)
		if res.StatusCode != 200 {
			t.Fatalf("%s %s: %d %s", method, u, res.StatusCode, raw)
		}
		return m
	}
	up := post("POST", "/api/kb/upload-parts?library="+id+"&dir=notes", strings.NewReader(fmt.Sprintf(`{"path":"big.bin","size":%d}`, len(big))))
	uid := up["id"].(string)
	for n := int(up["parts"].(float64)) - 1; n >= 0; n-- {
		post("PUT", fmt.Sprintf("/api/kb/upload-parts/%s/%d", uid, n), bytes.NewReader(big[n*kb.UploadPart:min((n+1)*kb.UploadPart, len(big))]))
	}
	post("POST", "/api/kb/upload-parts/"+uid+"/finish", nil)
	if got := p.file("stores/me/notes/big.bin"); got != string(big) {
		t.Fatalf("parts: %d bytes of %d", len(got), len(big))
	}
	want(t, "notes", f.tree(id, "notes"), []string{"a2 copy.txt", "big.bin", "deep/", "fresh.md"})

	// None of it was a listing.
	if n := strings.Count(p.file("runs"), "get-token"); n != listings {
		t.Logf("tokens asked for since the listing: %d", n-listings)
	}
	if d := f.s.builds.jobOf(id); d != nil {
		t.Errorf("a listing ran: %v", d)
	}

	// A grant to read only: the write says so, and the library is read only
	// here until it is listed again.
	put(t, filepath.Join(p.dir, "read-only"), "")
	code, b = f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "nope", "library": id})
	if code != 403 || !strings.Contains(fmt.Sprint(b["error"]), "refused") || strings.Contains(fmt.Sprint(b["error"]), "\n") {
		t.Fatalf("refused: %d %v", code, b)
	}
	l = f.library(id)
	if l["writable"] != false || !strings.Contains(fmt.Sprint(l["readOnlyWhy"]), "List again") {
		t.Fatalf("after a refusal: %v %v", l["writable"], l["readOnlyWhy"])
	}
	writes := len(p.writes)
	if code, _ := f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "nope", "library": id}); code != 403 || len(p.writes) != writes {
		t.Errorf("asked the store again: %d", code)
	}
	if code, _ := f.raw("PUT", "/api/kb/text?library="+id+"&path=x.md&base=none", "text/plain", strings.NewReader("x")); code != 403 {
		t.Errorf("a new file in a read only library: %d", code)
	}
	os.Remove(filepath.Join(p.dir, "read-only"))
	if code, b := f.call("POST", "/api/libraries/"+id+"/rebuild", nil); code != 200 {
		t.Fatalf("list again: %d %v", code, b)
	}
	if l = f.waitReady(id); l["writable"] != true {
		t.Fatalf("listed again, still read only: %v", l["readOnlyWhy"])
	}
	want(t, "notes", f.tree(id, "notes"), []string{"a2 copy.txt", "big.bin", "deep/", "fresh.md"})
	p.clean(f.dir)
}

// The index takes the changes made while a listing runs, in the index that
// listing swaps in.
func TestBucketEditsDuringListing(t *testing.T) {
	needTrace(t)
	p := newFakePlatform(t)
	t.Setenv("PW_API_KEY", "key-me")
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	f.s.builds.pwb.base = p.base
	p.object("me", "a.txt", "a")
	code, b := f.call("POST", "/api/libraries/bucket", map[string]any{"bucket": "pw://me/papers"})
	if code != 200 {
		t.Fatalf("add: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	// A change made while the listing runs, which the listing did not see.
	f.s.builds.buckets.setListing(id, true)
	if code, b := f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "made", "library": id}); code != 200 {
		t.Fatalf("mkdir: %d %v", code, b)
	}
	f.s.builds.buckets.setListing(id, false)
	edits := f.s.builds.bw.edits.take(id)
	if len(edits) != 1 || edits[0].Path != "made" {
		t.Fatalf("kept %v", edits)
	}
	// As a listing from before the change would leave it, then the replay.
	os.Remove(p.objectFile("me", "made/"))
	tree := f.library(id)
	_ = tree
	d := f.s.Reg.BuiltDef(id)
	removeIndexDir(d.IndexRoot, "made")
	want(t, "top", f.tree(id, ""), []string{"a.txt"})
	f.s.builds.bw.edits.keep(id, edits)
	f.s.builds.replayEdits(id, d.IndexRoot)
	want(t, "top", f.tree(id, ""), []string{"a.txt", "made/"})
}

// Where people sign in: a person's bucket library is written with their
// own sign-in alone, never the deployment's; another person can neither
// see it nor write in it.
func TestPWBucketWritesAsTheOwner(t *testing.T) {
	p := newFakePlatform(t)
	f := newSignInFixture(t, p)
	f.keys["ada"], f.keys["bob"] = "key-ada", "key-bob"
	p.object("ada", "plans/otter.txt", "otter")
	code, b := f.as("ada", "", "POST", "/api/libraries/bucket", map[string]any{"bucket": "pw://ada/papers"})
	if code != 200 {
		t.Fatalf("add: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	if l := f.wait("ada", id); l["writable"] != true {
		t.Fatalf("ada's own: %v", l)
	}
	if code, b := f.as("ada", "", "POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "plans/new", "library": id}); code != 200 {
		t.Fatalf("ada makes a folder: %d %v", code, b)
	}
	if code, b := f.as("ada", "", "POST", "/api/kb/rename?library="+id, map[string]any{"path": "plans/otter.txt", "name": "heron.txt", "library": id}); code != 200 {
		t.Fatalf("ada renames: %d %v", code, b)
	}
	want(t, "ada's keys", p.keys("ada"), []string{"plans/heron.txt", "plans/new/"})
	for _, c := range []struct {
		m, u string
		body any
	}{{"POST", "/api/kb/mkdir?library=" + id, map[string]any{"path": "bob", "library": id}},
		{"POST", "/api/kb/delete?library=" + id, map[string]any{"paths": []string{"plans"}, "library": id}},
		{"GET", "/api/libraries/" + id + "/bucket/count?path=plans", nil}} {
		if code, b := f.as("bob", "", c.m, c.u, c.body); code < 400 {
			t.Errorf("bob %s %s: %d %v", c.m, c.u, code, b)
		}
	}
	want(t, "ada's keys after bob", p.keys("ada"), []string{"plans/heron.txt", "plans/new/"})
	for _, l := range strings.Split(strings.TrimSpace(p.file("runs")), "\n") {
		if !strings.HasPrefix(l, "ada ") {
			t.Errorf("a run not as ada: %s", l)
		}
	}
	p.clean(f.dir)
}
