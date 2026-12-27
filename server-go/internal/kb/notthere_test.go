package kb

import (
	"strings"
	"testing"
)

// A change to a path that is not there, or below a file, is answered with
// what is the matter and the name, never a 500; nor is any other route's
// answer to a path that is not there.
func TestAPathThatIsNotThereIsNamed(t *testing.T) {
	b := mainAddBed(t, false)
	for _, c := range []struct {
		method, url, body string
		code              int
		says              string
	}{
		{"POST", "/api/kb/rename", `{"path":"notes/gone.md","name":"b.md"}`, 404, "gone.md is not there; it may have been moved or deleted"},
		{"POST", "/api/kb/rename", `{"path":"gone","name":"b"}`, 404, "gone is not there; it may have been moved or deleted"},
		{"POST", "/api/kb/mkdir", `{"path":"notes/a.md/sub"}`, 409, "a.md is a file, so it cannot hold a folder"},
		{"POST", "/api/kb/mkdir", `{"path":"notes/a.md"}`, 409, "a.md is a file, so it cannot hold a folder"},
	} {
		code, o := b.json("cy", true, c.method, c.url, c.body)
		if code != c.code || !strings.Contains(o, c.says) {
			t.Errorf("%s %s %s: %d %s", c.method, c.url, c.body, code, o)
		}
	}
	if code, o := b.upload("cy", true, "notes/a.md", map[string]string{"x.txt": "x"}); code != 409 || !strings.Contains(o, "a.md is a file") {
		t.Errorf("an upload into a file: %d %s", code, o)
	}
	for _, c := range []struct{ method, url, body string }{
		{"POST", "/api/kb/move", `{"paths":["notes/gone.md"],"dest":"notes"}`},
		{"POST", "/api/kb/copy", `{"paths":["notes/gone.md"],"dest":"notes"}`},
		{"POST", "/api/kb/delete", `{"paths":["notes/gone.md"]}`},
		{"DELETE", "/api/kb/file?path=notes/gone.md", ""},
		{"DELETE", "/api/kb/dir?path=gone", ""},
		{"GET", "/api/kb/stat?path=notes/gone.md", ""},
		{"GET", "/api/kb/text?path=notes/gone.md", ""},
		{"GET", "/api/kb/tags?path=notes/gone.md", ""},
		{"POST", "/api/kb/tags", `{"paths":["notes/gone.md"],"add":["x"]}`},
	} {
		if code, o := b.json("cy", true, c.method, c.url, c.body); code >= 500 {
			t.Errorf("%s %s %s: %d %s", c.method, c.url, c.body, code, o)
		}
	}
	if got := b.read("notes/a.md"); got != "# A\n" {
		t.Fatalf("a.md changed: %q", got)
	}
}
