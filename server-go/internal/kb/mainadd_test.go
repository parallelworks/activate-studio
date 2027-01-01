package kb

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// addsOnly is the reason a person who may only add to the main library is
// given for the rest (mainlib.AddsOnly).
const addsOnly = "you can add files and folders to the main library; only its administrators replace, rename, move, label, edit or delete what is there."

// mainAddBed is a partsBed whose main library is changed only by a request
// with X-Admin: 1 and added to by any other person named in X-Test-Person,
// as on a Studio with sign-in where Settings lets everyone add.
func mainAddBed(t *testing.T, everyoneAdds bool) *partsBed {
	b := newPartsBed(t)
	os.MkdirAll(filepath.Join(b.root, "notes"), 0o755)
	os.WriteFile(filepath.Join(b.root, "notes", "a.md"), []byte("# A\n"), 0o644)
	oldW, oldA := MainWriter, MainAdder
	t.Cleanup(func() { MainWriter, MainAdder = oldW, oldA })
	MainWriter = func(r *http.Request) (bool, string) {
		return r.Header.Get("X-Admin") == "1", "the main library is read only: only its administrators change it."
	}
	MainAdder = nil
	if everyoneAdds {
		MainAdder = func(r *http.Request) (bool, string) { return r.Header.Get("X-Test-Person") != "", addsOnly }
	}
	return b
}

func (b *partsBed) send(person string, admin bool, method, url, ctype string, body []byte) (int, string) {
	b.t.Helper()
	req := httptest.NewRequest(method, url, bytes.NewReader(body))
	req.Header.Set("X-Test-Person", person)
	if admin {
		req.Header.Set("X-Admin", "1")
	}
	req.Header.Set("Content-Type", ctype)
	rec := httptest.NewRecorder()
	b.mux.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (b *partsBed) json(person string, admin bool, method, url, body string) (int, string) {
	b.t.Helper()
	return b.send(person, admin, method, url, "application/json", []byte(body))
}

func (b *partsBed) upload(person string, admin bool, dir string, files map[string]string) (int, string) {
	b.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for name, body := range files {
		f, _ := w.CreateFormFile("file", name)
		f.Write([]byte(body))
	}
	w.Close()
	return b.send(person, admin, "POST", "/api/kb/upload?index=0&dir="+dir, w.FormDataContentType(), buf.Bytes())
}

func (b *partsBed) read(rel string) string {
	got, err := os.ReadFile(filepath.Join(b.root, filepath.FromSlash(rel)))
	if err != nil {
		return "<missing>"
	}
	return string(got)
}

// Where Settings lets everyone who signs in add to the main library, a
// person who does not administer it adds new files and folders (upload,
// new folder, copy, a large file in parts) and changes nothing that is
// there: a name that is taken is refused, never written over, and rename,
// move, delete, labels and edits stay with its administrators.
func TestEveryoneAddsToTheMainLibraryAndChangesNothingThere(t *testing.T) {
	b := mainAddBed(t, true)

	if c, o := b.upload("ada", false, "in", map[string]string{"new.txt": "mine"}); c != 200 || b.read("in/new.txt") != "mine" {
		t.Fatalf("a new file: %d %s", c, o)
	}
	if c, o := b.upload("ada", false, "notes", map[string]string{"a.md": "over"}); c != 409 || !strings.Contains(o, "only its administrators replace") {
		t.Fatalf("a file whose name is taken: %d %s", c, o)
	}
	if got := b.read("notes/a.md"); got != "# A\n" {
		t.Fatalf("a.md was written over: %q", got)
	}
	if c, o := b.upload("bob", false, "in", map[string]string{"new.txt": "bob's"}); c != 409 || b.read("in/new.txt") != "mine" {
		t.Fatalf("another person's file: %d %s, now %q", c, o, b.read("in/new.txt"))
	}
	if c, o := b.json("ada", false, "POST", "/api/kb/mkdir", `{"path":"fresh/sub"}`); c != 200 {
		t.Fatalf("new folder: %d %s", c, o)
	}
	if c, o := b.json("ada", false, "POST", "/api/kb/copy", `{"paths":["notes/a.md"],"dest":"notes"}`); c != 200 || b.read("notes/a copy.md") != "# A\n" {
		t.Fatalf("copy: %d %s", c, o)
	}

	// A large file in parts: a taken name is refused at the start, and one
	// taken while the parts arrive is refused when it lands.
	if c, o := b.start("ada", "dir=notes", "a.md", 10); c != 409 {
		t.Fatalf("parts over a.md: %d %v", c, o)
	}
	id := b.started("ada", "dir=in", "big.bin", 10)
	if c, o := b.part("ada", id, 0, []byte("0123456789")); c != 200 {
		t.Fatalf("part: %d %v", c, o)
	}
	os.WriteFile(filepath.Join(b.root, "in", "big.bin"), []byte("someone else's"), 0o644)
	if c, o := b.do("ada", "POST", "/api/kb/upload-parts/"+id+"/finish", nil); c != 409 {
		t.Fatalf("landing over a file added meanwhile: %d %v", c, o)
	}
	if got := b.read("in/big.bin"); got != "someone else's" {
		t.Fatalf("the file added meanwhile was written over: %q", got)
	}
	b.do("ada", "DELETE", "/api/kb/upload-parts/"+id, nil)
	id = b.started("ada", "dir=in", "big2.bin", 10)
	b.part("ada", id, 0, []byte("0123456789"))
	if c, o := b.do("ada", "POST", "/api/kb/upload-parts/"+id+"/finish", nil); c != 200 || b.read("in/big2.bin") != "0123456789" {
		t.Fatalf("a new large file: %d %v", c, o)
	}
	b.left("the uploads in parts")

	for _, c := range []struct{ method, url, body string }{
		{"POST", "/api/kb/rename", `{"path":"notes/a.md","name":"b.md"}`},
		{"POST", "/api/kb/move", `{"paths":["notes/a.md"],"dest":"fresh"}`},
		{"POST", "/api/kb/move", `{"paths":["in/new.txt"],"dest":"fresh"}`},
		{"POST", "/api/kb/delete", `{"paths":["in/new.txt"]}`},
		{"DELETE", "/api/kb/file?path=in/new.txt", ""},
		{"DELETE", "/api/kb/dir?path=fresh", ""},
		{"POST", "/api/kb/tags", `{"paths":["notes/a.md"],"add":["x"]}`},
		{"PUT", "/api/kb/text?path=notes/a.md", "# B\n"},
	} {
		if code, o := b.json("ada", false, c.method, c.url, c.body); code != 403 || !strings.Contains(o, "only its administrators") {
			t.Errorf("%s %s: %d %s", c.method, c.url, code, o)
		}
	}
	for rel, want := range map[string]string{"notes/a.md": "# A\n", "in/new.txt": "mine"} {
		if got := b.read(rel); got != want {
			t.Errorf("%s: %q", rel, got)
		}
	}
	if _, err := os.Stat(filepath.Join(b.root, "fresh", "sub")); err != nil {
		t.Error("the new folder went")
	}

	// Nobody signed in adds nothing.
	if c, o := b.upload("", false, "in", map[string]string{"anon.txt": "x"}); c != 403 || b.read("in/anon.txt") != "<missing>" {
		t.Errorf("anonymous: %d %s", c, o)
	}
	// An administrator replaces as before.
	if c, o := b.upload("cy", true, "notes", map[string]string{"a.md": "# C\n"}); c != 200 || b.read("notes/a.md") != "# C\n" {
		t.Errorf("an administrator's replace: %d %s", c, o)
	}
}

// Where Settings keeps adding to its administrators, a person who does not
// administer the main library adds nothing to it.
func TestOnlyAdministratorsAddWhereSettingsSaysSo(t *testing.T) {
	b := mainAddBed(t, false)
	for name, send := range map[string]func() (int, string){
		"upload": func() (int, string) { return b.upload("ada", false, "in", map[string]string{"new.txt": "x"}) },
		"mkdir":  func() (int, string) { return b.json("ada", false, "POST", "/api/kb/mkdir", `{"path":"fresh"}`) },
		"copy": func() (int, string) {
			return b.json("ada", false, "POST", "/api/kb/copy", `{"paths":["notes/a.md"],"dest":"notes"}`)
		},
		"parts": func() (int, string) {
			c, o := b.start("ada", "dir=in", "big.bin", 10)
			return c, fmt.Sprint(o)
		},
	} {
		if c, o := send(); c != 403 || !strings.Contains(o, "only its administrators change it") {
			t.Errorf("%s: %d %s", name, c, o)
		}
	}
	for _, rel := range []string{"in/new.txt", "fresh", "notes/a copy.md", "in/big.bin"} {
		if _, err := os.Stat(filepath.Join(b.root, rel)); err == nil {
			t.Errorf("%s was made", rel)
		}
	}
	if c, o := b.upload("cy", true, "in", map[string]string{"new.txt": "x"}); c != 200 {
		t.Errorf("an administrator: %d %s", c, o)
	}
}
