package kb

import (
	"net/http"
	"testing"
)

// Each request that put a file into a library, by upload or by copy, is
// told to Added once it succeeded, and a refused one is not: the
// getting-started checklist finds a person's first added file from it.
func TestAddedIsToldOfEachFileAddedAndNoRefusal(t *testing.T) {
	b := mainAddBed(t, true)
	var told []string
	old := Added
	t.Cleanup(func() { Added = old })
	Added = func(r *http.Request) { told = append(told, r.Header.Get("X-Test-Person")+" "+r.URL.Path) }

	if c, o := b.upload("ada", false, "in", map[string]string{"new.txt": "mine"}); c != 200 {
		t.Fatalf("upload: %d %s", c, o)
	}
	if c, o := b.upload("ada", false, "notes", map[string]string{"a.md": "over"}); c != 409 {
		t.Fatalf("a taken name: %d %s", c, o)
	}
	if c, o := b.json("bo", false, "POST", "/api/kb/copy", `{"paths":["notes/a.md"],"dest":"notes"}`); c != 200 {
		t.Fatalf("copy: %d %s", c, o)
	}
	if c, _ := b.json("cy", false, "POST", "/api/kb/mkdir", `{"path":"empty"}`); c != 200 {
		t.Fatalf("mkdir: %d", c)
	}
	want := []string{"ada /api/kb/upload", "bo /api/kb/copy"}
	if len(told) != len(want) || told[0] != want[0] || told[1] != want[1] {
		t.Fatalf("told %q, want %q", told, want)
	}
}
