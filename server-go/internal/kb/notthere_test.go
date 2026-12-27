package kb

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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
	// What is skipped, and a delete of what is not there, says the name
	// and why; no answer holds the server's path to the library.
	os.MkdirAll(filepath.Join(b.root, "box"), 0o755)
	for _, c := range []struct {
		method, url, body string
		code              int
		says              string
	}{
		{"POST", "/api/kb/copy", `{"paths":["notes/gone.md"],"dest":"notes"}`, 200, `"reason":"gone.md is not there; it may have been moved or deleted"`},
		{"POST", "/api/kb/move", `{"paths":["notes/gone.md"],"dest":"box"}`, 200, `"reason":"gone.md is not there; it may have been moved or deleted"`},
		{"POST", "/api/kb/move", `{"paths":["box"],"dest":"box"}`, 200, `"reason":"cannot move a directory into itself"`},
		{"POST", "/api/kb/copy", `{"paths":["notes"],"dest":"notes"}`, 200, `"skipped"`},
		{"DELETE", "/api/kb/file?path=notes/gone.md", "", 404, "gone.md is not there; it may have been moved or deleted"},
		{"DELETE", "/api/kb/dir?path=gone", "", 404, "gone is not there; it may have been moved or deleted"},
	} {
		code, o := b.json("cy", true, c.method, c.url, c.body)
		if code != c.code || !strings.Contains(o, c.says) || strings.Contains(o, b.root) {
			t.Errorf("%s %s %s: %d %s", c.method, c.url, c.body, code, o)
		}
	}
	for _, c := range []struct{ method, url, body string }{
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

// A delete's skip for a path that is not there says exactly "not found",
// in its answer and in its job's: the page reads the word and takes such
// a path as done (web/src/transfers.ts), since an earlier delete answered
// too late took it. The page's own test has a stand-in server, so this is
// where the word is held.
func TestADeleteOfWhatIsGoneSaysNotFound(t *testing.T) {
	b := mainAddBed(t, false)
	const want = `"skipped":[{"path":"notes/gone.md","reason":"not found"}]`
	if code, o := b.json("cy", true, "POST", "/api/kb/delete", `{"paths":["notes/gone.md"]}`); code != 200 || !strings.Contains(o, want) {
		t.Fatalf("delete: %d %s", code, o)
	}
	code, o := b.json("cy", true, "POST", "/api/kb/delete", `{"paths":["notes/gone.md"],"async":true}`)
	var job struct {
		ID any `json:"id"`
	}
	if code != 200 || json.Unmarshal([]byte(o), &job) != nil || job.ID == nil {
		t.Fatalf("delete as a job: %d %s", code, o)
	}
	for range 400 {
		code, o = b.json("cy", true, "GET", fmt.Sprintf("/api/jobs/%v", job.ID), "")
		if code != 200 || !strings.Contains(o, `"state":"running"`) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if code != 200 || !strings.Contains(o, want) {
		t.Fatalf("the delete's job: %d %s", code, o)
	}
}

// A file error a person reads names the file by its name alone.
func TestAFileErrorNamesTheFileNotItsPath(t *testing.T) {
	for err, want := range map[error]string{
		&fs.PathError{Op: "stat", Path: "/srv/library/notes/gone.md", Err: syscall.ENOENT}:                    "gone.md is not there; it may have been moved or deleted",
		&fs.PathError{Op: "open", Path: "/srv/library/notes/shut.md", Err: syscall.EACCES}:                    "shut.md: permission denied",
		&os.LinkError{Op: "rename", Old: "/srv/library/a.md", New: "/srv/library/b/a.md", Err: syscall.EXDEV}: "a.md: cross-device link not permitted",
		&fs.PathError{Op: "open", Path: "/srv/library/odd.md", Err: syscall.EOVERFLOW}:                        "odd.md: " + syscall.EOVERFLOW.Error(),
		Error(409, "name already exists there"):                                                               "name already exists there",
	} {
		if got := errMessage(err); got != want || strings.Contains(got, "/srv") {
			t.Errorf("%v: %q", err, got)
		}
	}
}
