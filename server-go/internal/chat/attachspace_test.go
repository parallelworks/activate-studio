package chat

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// attachSpaces stands in for the libraries track: each person's own space,
// held in memory, and nothing for a person with none.
type attachSpaces struct {
	kbpkg.Resolver
	kbpkg.SpaceFS
	own   map[string]string // username -> library id
	files map[string][]byte // library id:path
}

func (s *attachSpaces) lib(r *http.Request) (kbpkg.Library, bool) {
	u := auth.UserOf(r)
	if u == nil || s.own[u.Username] == "" {
		return kbpkg.Library{}, false
	}
	return kbpkg.Library{ID: s.own[u.Username], Label: "My space", Space: true, Writable: true}, true
}
func (s *attachSpaces) All(r *http.Request) ([]kbpkg.Library, error) {
	out := []kbpkg.Library{{ID: kbpkg.PrimaryID, Label: "kb", Primary: true}}
	if l, ok := s.lib(r); ok {
		out = append(out, l)
	}
	return out, nil
}
func (s *attachSpaces) Mkdir(*http.Request, kbpkg.Library, string) error { return nil }
func (s *attachSpaces) Put(_ *http.Request, lib kbpkg.Library, rel string, src io.Reader, max int64) error {
	b, _ := io.ReadAll(io.LimitReader(src, max+1))
	s.files[lib.ID+":"+rel] = b
	return nil
}
func (s *attachSpaces) Changed(*http.Request, kbpkg.Library, []string) {}
func (s *attachSpaces) List(_ *http.Request, lib kbpkg.Library, rel string) ([]kbpkg.Entry, error) {
	var out []kbpkg.Entry
	for k, b := range s.files {
		if p, ok := strings.CutPrefix(k, lib.ID+":"+rel+"/"); ok && !strings.Contains(p, "/") {
			out = append(out, kbpkg.Entry{Name: p, Path: rel + "/" + p, Type: "file", Size: int64(len(b)), Mtime: time.Now().Unix()})
		}
	}
	return out, nil
}
func (s *attachSpaces) Get(_ *http.Request, lib kbpkg.Library, rel string, max int64) ([]byte, error) {
	b, ok := s.files[lib.ID+":"+rel]
	if !ok {
		return nil, os.ErrNotExist
	}
	return b, nil
}
func (s *attachSpaces) Delete(_ *http.Request, lib kbpkg.Library, rels []string) ([]string, []kbpkg.Skipped, error) {
	for _, r := range rels {
		delete(s.files, lib.ID+":"+r)
	}
	return rels, nil, nil
}

// On a Studio with sign-in a person's attachment goes into their My
// library, written as them, and is read, listed, downloaded and removed
// there, by them alone; with no My library it is refused, saying how to
// make one; an administrator with none keeps today's, in the main library.
func TestAttachmentsGoIntoMyLibrary(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	env := map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_NODE": "off", "HOME": dir, "AUTH_JWKS_URL": "http://127.0.0.1:1/jwks"}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	prevEnv := mainlib.Getenv
	mainlib.Getenv = func(k string) string { return map[string]string{"PW_USER": "owner"}[k] }
	spaces := &attachSpaces{own: map[string]string{"ada": "u-space-ada"}, files: map[string][]byte{}}
	prevR, prevS := kbpkg.LibraryResolver, kbpkg.SpaceFiles
	kbpkg.LibraryResolver, kbpkg.SpaceFiles = spaces, spaces
	t.Cleanup(func() { mainlib.Getenv = prevEnv; kbpkg.LibraryResolver, kbpkg.SpaceFiles = prevR, prevS })

	as := func(who string, req *http.Request) *http.Request {
		return auth.WithUser(req, &auth.User{ID: who, Username: who})
	}
	do := func(who, method, url string, body io.Reader, ctype string) (int, map[string]any, []byte) {
		req := httptest.NewRequest(method, url, body)
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, as(who, req))
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.Bytes()
	}
	attach := func(who, name, text string) (int, map[string]any) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write([]byte(text))
		mw.Close()
		st, out, _ := do(who, "POST", "/api/chat/attachments", &buf, mw.FormDataContentType())
		return st, out
	}

	st, ref := attach("ada", "plan.txt", "pump P-200")
	id, _ := ref["id"].(string)
	if st != 200 || ref["filename"] != "plan.txt" || ref["size"] != float64(10) || string(spaces.files["u-space-ada:uploads/chat/plan.txt"]) != "pump P-200" {
		t.Fatalf("ada's attachment: %d %v %v", st, ref, spaces.files)
	}
	if _, err := os.Stat(filepath.Join(kb, "uploads", "chat", "plan.txt")); !os.IsNotExist(err) {
		t.Fatalf("ada's attachment is in the main library: %v", err)
	}
	if l, rel, err := decodeAttachID(id); l != "u-space-ada" || rel != "uploads/chat/plan.txt" || err != nil {
		t.Fatalf("id: %q %q %v", l, rel, err)
	}
	if st, _ := attach("ada", "plan.txt", "again"); st != 200 || len(spaces.files) != 2 {
		t.Fatalf("a second plan.txt: %d %v", st, spaces.files)
	}
	if st, out, _ := do("ada", "GET", "/api/chat/attachments", nil, ""); st != 200 || out["total"] != float64(2) {
		t.Fatalf("ada's list: %d %v", st, out)
	}
	if st, _, b := do("ada", "GET", "/api/chat/attachments/"+id+"/download", nil, ""); st != 200 || string(b) != "pump P-200" {
		t.Fatalf("ada's download: %d %q", st, b)
	}
	// What the assistant is given names where it is, with its text.
	ctx := m.attachmentContext(as("ada", httptest.NewRequest("POST", "/api/chat/stream", nil)), []string{id})
	if !strings.Contains(ctx, "stored in My space at uploads/chat/plan.txt") || !strings.Contains(ctx, "pump P-200") {
		t.Fatalf("context: %q", ctx)
	}
	// Another person reads none of it.
	if st, _, _ := do("eve", "GET", "/api/chat/attachments/"+id+"/download", nil, ""); st != 404 {
		t.Fatalf("eve downloads ada's: %d", st)
	}
	if st, _, _ := do("eve", "DELETE", "/api/chat/attachments/"+id, nil, ""); st != 404 || spaces.files["u-space-ada:uploads/chat/plan.txt"] == nil {
		t.Fatalf("eve removes ada's: %d", st)
	}
	// eve has no My library: refused, with how to make one.
	if st, out := attach("eve", "x.txt", "x"); st != 403 || out["error"] != mainlib.Attach || !strings.Contains(mainlib.Attach, "Add a library") {
		t.Fatalf("eve, no My library: %d %v", st, out)
	}
	if st, out, _ := do("eve", "GET", "/api/chat/attachments", nil, ""); st != 403 && (st != 200 || out["total"] != float64(0)) {
		t.Fatalf("eve's list: %d %v", st, out)
	}
	// The owner, an administrator with no My library, attaches in the
	// main library, as before.
	st, ref = attach("owner", "spec.md", "# Spec")
	if st != 200 {
		t.Fatalf("owner: %d %v", st, ref)
	}
	if b, err := os.ReadFile(filepath.Join(kb, "uploads", "chat", "spec.md")); err != nil || string(b) != "# Spec" {
		t.Fatalf("owner's attachment: %q %v", b, err)
	}
	if st, _, _ := do("ada", "DELETE", "/api/chat/attachments/"+id, nil, ""); st != 200 || spaces.files["u-space-ada:uploads/chat/plan.txt"] != nil {
		t.Fatalf("ada removes hers: %d %v", st, spaces.files)
	}
}
