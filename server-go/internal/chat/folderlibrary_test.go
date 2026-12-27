package chat

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A copy, move, write (with the documents made from it) or saved chat
// into a new folder of a folder library chosen Read and write makes the
// folder there, two levels deep, once there is a file to put in it.
func TestACopyOrMoveIntoANewFolderOfAFolderLibrary(t *testing.T) {
	dir := t.TempDir()
	kb, src := filepath.Join(dir, "kb"), filepath.Join(dir, "lib")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(filepath.Join(src, "notes"), 0o755)
	for _, f := range []string{"a.md", "b.md", "notes/keep.md"} {
		os.WriteFile(filepath.Join(src, f), []byte(f), 0o644)
	}
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web")}[k]
	})
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	// Another store answers for spaces, as on a Studio with them: the
	// folder library's own folders are made in its folder, not there.
	other := &spaceFake{files: map[string]string{}, dirs: map[string]bool{}, libs: []kbpkg.Library{
		{ID: kbpkg.PrimaryID, Label: "kb", Writable: true, Primary: true},
		{ID: "lib", Label: "lib", Local: true, Writable: true, SourceRoot: src, IndexRoot: filepath.Join(dir, "ix", "lib")},
	}}
	prevR, prevS := kbpkg.LibraryResolver, kbpkg.SpaceFiles
	kbpkg.LibraryResolver, kbpkg.SpaceFiles = other, other
	kbpkg.SetLocalHooks(&kbpkg.LocalHooks{Allowed: func() bool { return true }})
	t.Cleanup(func() {
		kbpkg.LibraryResolver, kbpkg.SpaceFiles = prevR, prevS
		kbpkg.SetLocalHooks(nil)
	})
	m := Default
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(src, p)); return err == nil }

	out, _ := m.executeInGo(r, "copy_kb_files", `{"paths":["a.md"],"dest":"notes/new/deeper","library":"lib"}`, ToolCtx{})
	if out == nil || out.Failed || !exists("notes/new/deeper/a.md") || !exists("a.md") {
		t.Errorf("copy into a new folder: %+v", out)
	}
	out, _ = m.executeInGo(r, "move_kb_files", `{"paths":["b.md"],"dest":"notes/new2/deeper","library":"lib"}`, ToolCtx{})
	if out == nil || out.Failed || !exists("notes/new2/deeper/b.md") || exists("b.md") {
		t.Errorf("move into a new folder: %+v", out)
	}
	// Nothing there to copy or move: no folder, and the reason.
	for _, tool := range []string{"copy_kb_files", "move_kb_files"} {
		out, _ = m.executeInGo(r, tool, `{"paths":["gone.md"],"dest":"notes/none/deeper","library":"lib"}`, ToolCtx{})
		if out == nil || !out.Failed || !strings.Contains(out.Result, "gone.md is not there") || exists("notes/none") {
			t.Errorf("%s of nothing: %+v", tool, out)
		}
	}
	out, _ = m.executeInGo(r, "write_kb_file", `{"path":"reports/q4/sum.md","content":"# Sum\n\nText.\n","also":["docx"],"library":"lib"}`, ToolCtx{})
	if out == nil || out.Failed || !exists("reports/q4/sum.md") || !exists("reports/q4/sum.docx") {
		t.Errorf("write with a made-from document into a new folder: %+v", out)
	}
	title := "Pump curves"
	c := m.Conv.Create(&title, "")
	m.Conv.RecordUserTurn(c.ID, "u1", "Which pump fits?", nil, "")
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/chat/conversations/"+c.ID+"/save", strings.NewReader(`{"library":"lib"}`))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(w, req)
	if w.Code != 200 || !exists("chat-sessions/"+conversations.TranscriptName(c)) {
		t.Errorf("save this chat: %d %s", w.Code, w.Body.String())
	}
	if len(other.dirs) != 0 || exists("../kb/notes") || exists("../kb/reports") || exists("../kb/chat-sessions") {
		t.Errorf("a folder was made elsewhere: %v", other.dirs)
	}
}

// The same in a bucket library, whose folders are the start of its
// objects' names: the files land under the new folders, and no folder is
// asked of another store.
func TestACopyMoveOrWriteIntoANewFolderOfABucket(t *testing.T) {
	b := newWhereBed(t)
	bucket := bucketFake{&spaceFake{files: map[string]string{"papers:a.md": "# A\n", "papers:b.md": "# B\n"}, dirs: map[string]bool{}}}
	b.space.libs = append(b.space.libs, kbpkg.Library{ID: "papers", Label: "Papers", Bucket: true, Writable: true})
	prev := kbpkg.BucketFiles
	kbpkg.BucketFiles = bucket
	t.Cleanup(func() { kbpkg.BucketFiles = prev })
	r := b.req(false)
	spaceDirs := len(b.space.dirs)
	out := b.call(r, "c-bk", "copy_kb_files", `{"paths":["Papers/a.md"],"dest":"Papers/notes/new"}`)
	if out.Failed || bucket.files["papers:notes/new/a.md"] != "# A\n" {
		t.Errorf("copy: %+v %v", out, bucket.files)
	}
	out = b.call(r, "c-bk", "move_kb_files", `{"paths":["Papers/b.md"],"dest":"Papers/notes/new2"}`)
	if out.Failed || bucket.files["papers:notes/new2/b.md"] != "# B\n" {
		t.Errorf("move: %+v %v", out, bucket.files)
	}
	out = b.call(r, "c-bk", "write_kb_file", `{"library":"Papers","path":"reports/q4/sum.md","content":"# Sum\n","also":["docx"]}`)
	if out.Failed || bucket.files["papers:reports/q4/sum.md"] != "# Sum\n" || bucket.files["papers:reports/q4/sum.docx"] == "" {
		t.Errorf("write: %+v", out)
	}
	for _, tool := range []string{"copy_kb_files", "move_kb_files"} {
		out = b.call(r, "c-bk", tool, `{"paths":["Papers/gone.md"],"dest":"Papers/none/deeper"}`)
		if !out.Failed || !strings.Contains(out.Result, "gone.md is not there") {
			t.Errorf("%s of nothing: %+v", tool, out)
		}
	}
	if len(bucket.dirs) != 0 || len(b.space.dirs) != spaceDirs {
		t.Errorf("folders made: bucket %v, space %v", bucket.dirs, b.space.dirs)
	}
}
