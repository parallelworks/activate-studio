package libapi

import (
	"crypto/rand"
	"encoding/hex"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A full export downloaded is made here first, then fetched by the page's
// download link, so the browser or the app window writes it to disk as it
// arrives instead of the page holding every row in memory. Each made file
// waits under a random name for that fetch, and is removed once a fetch
// has sent all of it, or when it has waited too long.

// exportWait is how long a made export waits for its fetch to begin, and
// how long after a fetch ends it is kept for a retry.
const exportWait = 15 * time.Minute

type madeExport struct {
	file, name, contentType string
	// who ran it: the person's id, or "" for a request with no person
	// (a single-user Studio); only the same may fetch it.
	who      string
	cleanup  func()
	fetching int
	timer    *time.Timer
}

var (
	madeMu sync.Mutex
	made   = map[string]*madeExport{}
)

func viewerKey(v libraries.Viewer) string {
	if v == nil {
		return ""
	}
	return "u:" + *v
}

// keepForFetch holds res for its download link and answers the link's token.
func keepForFetch(res *search.ExportDownloadResult, viewer libraries.Viewer) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		res.Cleanup()
		return "", err
	}
	tok := hex.EncodeToString(b[:])
	ct := "text/tab-separated-values; charset=utf-8"
	if res.Format == "sqlite" {
		ct = "application/vnd.sqlite3"
	}
	m := &madeExport{who: viewerKey(viewer), file: res.File, name: filepath.Base(res.File), contentType: ct, cleanup: res.Cleanup}
	madeMu.Lock()
	made[tok] = m
	m.timer = time.AfterFunc(exportWait, func() { dropMade(tok, false) })
	madeMu.Unlock()
	return tok, nil
}

// dropMade removes a made export, unless a fetch of it is still running
// and force is false.
func dropMade(tok string, force bool) {
	madeMu.Lock()
	m := made[tok]
	if m == nil || (m.fetching > 0 && !force) {
		madeMu.Unlock()
		return
	}
	delete(made, tok)
	madeMu.Unlock()
	m.timer.Stop()
	m.cleanup()
}

// exportDownload is GET /api/query/export-downloads/{token}: a full export
// made for download. Only the person whose POST made it may fetch it, by
// the token that POST answered; it is removed once sent whole.
func (s *Service) exportDownload(w http.ResponseWriter, r *http.Request) error {
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	return serveMade(w, r, r.PathValue("token"), viewerKey(viewer))
}

// serveMade sends the made export tok to who, if it is theirs.
func serveMade(w http.ResponseWriter, r *http.Request, tok, who string) error {
	madeMu.Lock()
	m := made[tok]
	if m != nil {
		m.fetching++
		m.timer.Stop()
	}
	madeMu.Unlock()
	if m == nil {
		return apierr.New(404, "this export is no longer here: run it again")
	}
	if m.who != who {
		madeMu.Lock()
		m.fetching--
		if m.fetching == 0 {
			m.timer.Reset(exportWait)
		}
		madeMu.Unlock()
		return apierr.New(404, "this export is no longer here: run it again")
	}
	whole := false
	defer func() {
		madeMu.Lock()
		m.fetching--
		if !whole && m.fetching == 0 {
			m.timer.Reset(exportWait)
		}
		madeMu.Unlock()
		if whole {
			dropMade(tok, false)
		}
	}()
	f, err := os.Open(m.file)
	if err != nil {
		return apierr.New(404, "this export is no longer here: run it again")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", m.contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": m.name}))
	w.Header().Set("Cache-Control", "no-store")
	sent := &countingWriter{ResponseWriter: w}
	http.ServeContent(sent, r, m.name, st.ModTime(), f)
	whole = r.Header.Get("Range") == "" && sent.n == st.Size()
	return nil
}

type countingWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

func (c *countingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
