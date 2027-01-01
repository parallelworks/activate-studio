package kb

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// previewModule is a Module for the preview tests, on a Studio people sign
// in to when signIn.
func previewModule(t *testing.T, signIn bool) (*Module, Roots) {
	t.Helper()
	base := t.TempDir()
	roots := Roots{KBRoot: filepath.Join(base, "kb"), IndexBase: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "state")}
	env := map[string]string{"KB_ROOT": roots.KBRoot, "INDEX_BASE": roots.IndexBase, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(base, "no-gufi")}
	if signIn {
		env["AUTH_JWKS_URL"] = "http://127.0.0.1:9/keys"
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	m := &Module{A: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil), Roots: roots, Libs: &Libraries{Roots: roots, Label: func() string { return "Notes" }}, Previews: &Previews{Roots: roots}, Office: &Office{}}
	return m, roots
}

// later moves the preview clock on by d for the rest of the test.
func later(t *testing.T, d time.Duration) {
	was := clock
	clock = func() time.Time { return was().Add(d) }
	t.Cleanup(func() { clock = was })
}

// viewerStub is statStub where each viewer's reach differs: those in deny
// are refused the file there, as its permissions refuse them.
type viewerStub struct {
	statStub
	deny map[string]bool
}

func (s *viewerStub) Stat(r *http.Request, lib Library, rel string) (int64, int64, error) {
	if s.deny[stubOwner(r)] {
		s.stats++
		return 0, 0, Error(403, "box: permission denied")
	}
	return s.statStub.Stat(r, lib, rel)
}

func (s *viewerStub) Download(r *http.Request, lib Library, rel string) (string, []byte, error) {
	if s.deny[stubOwner(r)] {
		return "", nil, Error(403, "box: permission denied")
	}
	return s.statStub.Download(r, lib, rel)
}

// failStub is statStub whose system cannot be reached, or whose Stat cannot
// say (-1), counting what it was asked.
type failStub struct {
	statStub
	down, cannotSay bool
}

func (s *failStub) Stat(r *http.Request, lib Library, rel string) (int64, int64, error) {
	s.stats++
	switch {
	case s.down:
		return 0, 0, errors.New("box: unreachable")
	case s.cannotSay:
		return -1, 0, nil
	}
	b := s.files[rel]
	return int64(len(b)), s.mtime, nil
}

func (s *failStub) Download(r *http.Request, lib Library, rel string) (string, []byte, error) {
	if s.down {
		return "", nil, errors.New("box: unreachable")
	}
	return s.statStub.Download(r, lib, rel)
}

// Where nobody signs in, a page of a file already open comes from the copy
// as on main: past 90 seconds and with the system unreachable, nothing is
// asked of it.
func TestAKeptCopyWithoutSignIn(t *testing.T) {
	m, _ := previewModule(t, false)
	stub := &failStub{statStub: statStub{remoteStub: remoteStub{files: map[string][]byte{"a.pdf": onePage(110)}}, mtime: 100}}
	old := LibraryResolver
	LibraryResolver = stub
	defer func() { LibraryResolver = old }()
	req := func() *http.Request {
		return httptest.NewRequest("GET", "/api/kb/pdf-page?library=far&path=a.pdf", nil)
	}
	if _, _, _, err := previewed(m, req(), true); err != nil {
		t.Fatal(err)
	}
	stub.down = true
	later(t, 2*viewerCheckFor)
	stats, downloads := stub.stats, stub.downloads
	if _, _, _, err := previewed(m, req(), false); err != nil {
		t.Fatalf("a page of an open file: %v", err)
	}
	if stub.stats != stats || stub.downloads != downloads {
		t.Errorf("asked the system %d times and fetched %d times for a page", stub.stats-stats, stub.downloads-downloads)
	}
}

// Where people sign in and the system cannot say a file's size and time
// (-1), a page of a file already open comes from the copy past 90 seconds,
// with no download of the whole file.
func TestAKeptCopyWhereStatCannotSay(t *testing.T) {
	m, _ := previewModule(t, true)
	stub := &failStub{statStub: statStub{remoteStub: remoteStub{files: map[string][]byte{"a.pdf": onePage(110)}}}, cannotSay: true}
	old := LibraryResolver
	LibraryResolver = stub
	defer func() { LibraryResolver = old }()
	req := func() *http.Request {
		return httptest.NewRequest("GET", "/api/kb/pdf-page?library=far&path=a.pdf", nil)
	}
	if _, _, _, err := previewed(m, req(), true); err != nil {
		t.Fatal(err)
	}
	later(t, 2*viewerCheckFor)
	downloads := stub.downloads
	if _, _, _, err := previewed(m, req(), false); err != nil {
		t.Fatalf("a page of an open file: %v", err)
	}
	if stub.downloads != downloads {
		t.Errorf("fetched the whole file %d times for a page", stub.downloads-downloads)
	}
}

// blockStub is statStub whose Stat of one file waits until it is let go.
type blockStub struct {
	statStub
	mu      sync.Mutex
	file    string
	waiting chan struct{}
	release chan struct{}
}

func (s *blockStub) Stat(r *http.Request, lib Library, rel string) (int64, int64, error) {
	if rel == s.file {
		close(s.waiting)
		<-s.release
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statStub.Stat(r, lib, rel)
}

func (s *blockStub) Download(r *http.Request, lib Library, rel string) (string, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statStub.Download(r, lib, rel)
}

// One person's preview held up on a slow system does not hold up
// another's preview of another file.
func TestOneSlowPreviewHoldsUpNoOther(t *testing.T) {
	m, _ := previewModule(t, true)
	stub := &blockStub{statStub: statStub{remoteStub: remoteStub{files: map[string][]byte{"slow.pdf": onePage(110), "quick.pdf": onePage(120)}}, mtime: 100},
		file: "slow.pdf", waiting: make(chan struct{}), release: make(chan struct{})}
	old, oldOwner := LibraryResolver, JobOwner
	LibraryResolver, JobOwner = stub, stubOwner
	defer func() { LibraryResolver, JobOwner = old, oldOwner }()
	req := func(owner, file string) *http.Request {
		r := httptest.NewRequest("GET", "/api/kb/pdf-info?library=far&path="+file, nil)
		r.Header.Set("X-Owner", owner)
		return r
	}
	slow := make(chan error, 1)
	go func() { _, _, _, err := previewed(m, req("ada", "slow.pdf"), true); slow <- err }()
	<-stub.waiting
	quick := make(chan error, 1)
	go func() { _, _, _, err := previewed(m, req("eve", "quick.pdf"), true); quick <- err }()
	select {
	case err := <-quick:
		if err != nil {
			t.Errorf("the other preview: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("another person's preview waited on a slow one")
	}
	close(stub.release)
	if err := <-slow; err != nil {
		t.Errorf("the slow preview: %v", err)
	}
}

// sameFileStub holds ada's first Stat until let go, and refuses eve.
type sameFileStub struct {
	blockStub
	once sync.Once
}

func (s *sameFileStub) Stat(r *http.Request, lib Library, rel string) (int64, int64, error) {
	if stubOwner(r) == "eve" {
		return 0, 0, Error(403, "box: permission denied")
	}
	held := false
	s.once.Do(func() { held = true })
	if held {
		close(s.waiting)
		<-s.release
	}
	return s.statStub.Stat(r, lib, rel)
}

func (s *sameFileStub) Download(r *http.Request, lib Library, rel string) (string, []byte, error) {
	if stubOwner(r) == "eve" {
		return "", nil, Error(403, "box: permission denied")
	}
	return s.statStub.Download(r, lib, rel)
}

// The shared library read as the person, where its system cannot say a
// file's size and time (Stat -1): neither its owner's alone nor read the
// same for everyone, so a kept copy is never served on that answer. Each
// person's copies are kept apart.
func TestTheSharedLibraryAsThePersonWhereStatCannotSay(t *testing.T) {
	m, _ := previewModule(t, true)
	m.A.SetFolderState(app.FoldersOn)
	stub := &failStub{statStub: statStub{remoteStub: remoteStub{files: map[string][]byte{"a.pdf": onePage(110)}}, mtime: 100}}
	old, oldOwner, oldShared := LibraryResolver, JobOwner, SharedAsPerson
	LibraryResolver, JobOwner = stub, stubOwner
	SharedAsPerson = func(r *http.Request, lib Library) (Library, error) {
		lib.IndexRoot, lib.Site = "remote:"+stubOwner(r)+"0000:kb", "pw://boss/home"
		return lib, nil
	}
	defer func() { LibraryResolver, JobOwner, SharedAsPerson = old, oldOwner, oldShared }()
	req := func(owner string) *http.Request {
		r := httptest.NewRequest("GET", "/api/kb/pdf-page?path=a.pdf", nil)
		r.Header.Set("X-Owner", owner)
		return r.WithContext(foldergate.AsPerson(foldergate.Open(r.Context())))
	}
	lib, _, abs, err := previewed(m, req("ada"), true)
	if err != nil {
		t.Fatal(err)
	}
	if !lib.AsPerson || !strings.Contains(abs, "kb@ada0000") || renderingsOf(lib) != "kb@ada0000" {
		t.Fatalf("not read as ada, or kept where others' copies or renderings are: %+v %s %q", lib, abs, renderingsOf(lib))
	}
	stub.cannotSay = true
	downloads := stub.downloads
	if _, _, _, err := previewed(m, req("eve"), false); err == nil {
		t.Error("eve was served on a Stat that could not say")
	}
	later(t, 2*viewerCheckFor)
	if _, _, _, err := previewed(m, req("ada"), false); err == nil {
		t.Error("ada was served from the copy on a Stat that could not say")
	}
	if stub.downloads != downloads {
		t.Errorf("fetched %d times on a Stat that could not say", stub.downloads-downloads)
	}
}
