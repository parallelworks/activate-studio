package chat

import (
	"context"
	"encoding/base64"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// attachments.ts: files attached to a chat message, kept under uploads/chat
// and indexed like any other file there. On a Studio with sign-in a
// person's go into their My library, written as them (attachSpace); the
// main library, which everyone who signs in reads, keeps those of a Studio
// without sign-in and of an administrator with no My library.

const (
	attachDir      = "uploads/chat"
	maxAttachBytes = 100 * 1024 * 1024
)

func encodeAttachID(rel string) string { return base64.RawURLEncoding.EncodeToString([]byte(rel)) }

// encodeSpaceAttachID is the id of an attachment in a space: "@", the
// space's library id, then its path there.
func encodeSpaceAttachID(lib, rel string) string { return encodeAttachID("@" + lib + "/" + rel) }

var attachLibRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// decodeAttachID is the path an id names under uploads/chat, and the
// space's library id for one kept in a space ("" for the main library).
func decodeAttachID(id string) (lib, rel string, err error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(id, "="))
	if err != nil {
		// Buffer.from(id, 'base64url') skips what it cannot read
		b = lenientB64(id)
	}
	rel = string(b)
	if strings.HasPrefix(rel, "@") {
		i := strings.IndexByte(rel, '/')
		if i < 0 || !attachLibRe.MatchString(rel[1:i]) {
			return "", "", apierr.New(400, "invalid attachment id")
		}
		lib, rel = rel[1:i], rel[i+1:]
	}
	if !strings.HasPrefix(rel, attachDir+"/") || strings.Contains(rel, "..") {
		return "", "", apierr.New(400, "invalid attachment id")
	}
	return lib, rel, nil
}

func lenientB64(s string) []byte {
	var keep strings.Builder
	for _, c := range s {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			keep.WriteRune(c)
		}
	}
	t := keep.String()
	if len(t)%4 == 1 {
		t = t[:len(t)-1]
	}
	b, _ := base64.RawURLEncoding.DecodeString(t)
	return b
}

var (
	unsafeNameRe = regexp.MustCompile(`[^\w.\- ()]`)
	spacesRe     = regexp.MustCompile(`\s+`)
)

func sanitizeAttachName(name string) (string, error) {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || strings.HasSuffix(name, "/") {
		base = ""
	}
	base = jsTrim(spacesRe.ReplaceAllString(unsafeNameRe.ReplaceAllString(base, "_"), " "))
	if base == "" || strings.HasPrefix(base, ".") {
		return "", apierr.New(400, "unusable filename: %s", name)
	}
	return base, nil
}

type attachRef struct {
	rel string
	at  time.Time
	obj any
}

func (m *Module) kbRoot() string { return m.A.Cfg.KBRoot }

func (m *Module) refFor(rel string) *attachRef {
	abs, err := kb.Resolve(rel, m.kbRoot())
	if err != nil {
		return nil
	}
	st, err := reach.Stat(m.kbRoot(), abs)
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	at := st.ModTime()
	return &attachRef{rel, at, reqbody.O("id", encodeAttachID(rel), "filename", path.Base(rel), "contentType", kb.MimeFor(abs),
		"size", st.Size(), "uploadedAt", at.UTC().Format("2006-01-02T15:04:05.000Z"))}
}

// reindexAttachments re-indexes uploads/chat in the main library after the
// answer: in a large library the re-index can outlast a proxy in front of
// the Studio.
// The library's indexer is read here, in the request: the re-index runs
// on after it, and must not read the module Register keeps then.
func (m *Module) reindexAttachments(r *http.Request) {
	if main := kb.Default; main != nil {
		ctx, ix := context.WithoutCancel(r.Context()), main.Files.Indexer
		go func() { _, _ = kb.ReindexForDir(ctx, ix, attachDir) }()
	}
}

// attachSpace is where the person in r attaches files: their My library
// on a Studio with sign-in (ok), else the main library (ok false, err
// nil), which on a Studio with sign-in takes only an administrator's,
// as everyone who signs in reads it.
func (m *Module) attachSpace(r *http.Request) (kb.Library, bool, error) {
	if !m.A.Cfg.AuthEnabled() {
		return kb.Library{}, false, nil
	}
	if own, ok := ownSpaceLib(r); ok {
		return own, true, nil
	}
	if ok, _ := mainlib.AdminRequest(m.A, r); !ok {
		return kb.Library{}, false, apierr.New(403, "%s", mainlib.Attach)
	}
	return kb.Library{}, false, nil
}

// mayAttach refuses an attachment the person in r may not put or take out
// of the main library.
func (m *Module) mayAttach(r *http.Request) error {
	if m.A.Cfg.AuthEnabled() {
		if ok, _ := mainlib.AdminRequest(m.A, r); !ok {
			return apierr.New(403, "%s", mainlib.Attach)
		}
	}
	return foldergate.Require(r.Context(), m.foldersOn())
}

// spaceNamed is the person's own space whose library id is id.
func spaceNamed(r *http.Request, id string) (kb.Library, error) {
	if own, ok := ownSpaceLib(r); ok && own.ID == id {
		return own, nil
	}
	return kb.Library{}, apierr.New(404, "not found")
}

// spaceRef is an attachment in a space as the chat lists it.
func spaceRef(lib kb.Library, e kb.Entry, rel string) *attachRef {
	at := time.Unix(e.Mtime, 0)
	return &attachRef{rel, at, reqbody.O("id", encodeSpaceAttachID(lib.ID, rel), "filename", path.Base(rel), "contentType", kb.MimeFor(rel),
		"size", e.Size, "uploadedAt", at.UTC().Format("2006-01-02T15:04:05.000Z"))}
}

// spaceAttachments are the files under uploads/chat in the person's space.
func spaceAttachments(r *http.Request, lib kb.Library) []*attachRef {
	ents, err := kb.SpaceFiles.List(r, lib, attachDir)
	if err != nil {
		return nil
	}
	var out []*attachRef
	for _, e := range ents {
		if e.Type == "file" && !strings.HasPrefix(e.Name, ".") {
			out = append(out, spaceRef(lib, e, attachDir+"/"+e.Name))
		}
	}
	return out
}

// attachToSpace writes an attachment into the person's space, as them,
// under a name not taken there, and answers it as the chat lists it.
func (m *Module) attachToSpace(r *http.Request, lib kb.Library, name string, src io.Reader) (*attachRef, error) {
	_ = kb.SpaceFiles.Mkdir(r, lib, "uploads")
	_ = kb.SpaceFiles.Mkdir(r, lib, attachDir)
	taken := map[string]bool{}
	if ents, err := kb.SpaceFiles.List(r, lib, attachDir); err == nil {
		for _, e := range ents {
			taken[e.Name] = true
		}
	}
	if taken[name] {
		ext := path.Ext(name)
		name = strings.TrimSuffix(name, ext) + "-" + strconv.FormatInt(time.Now().UnixMilli(), 36) + ext
	}
	rel := attachDir + "/" + name
	n := &countingReader{r: src}
	if err := kb.SpaceFiles.Put(r, lib, rel, n, maxAttachBytes); err != nil {
		return nil, err
	}
	kb.SpaceFiles.Changed(r, lib, []string{rel})
	return spaceRef(lib, kb.Entry{Size: n.n, Mtime: time.Now().Unix()}, rel), nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	c.n += int64(k)
	return k, err
}

// attachmentBytes reads an attachment whole, up to max bytes, wherever it
// is kept: nil where it is not there or cannot be read.
func (m *Module) attachmentBytes(r *http.Request, lib, rel string, max int64) []byte {
	if lib != "" {
		l, err := spaceNamed(r, lib)
		if err != nil || kb.SpaceFiles == nil {
			return nil
		}
		b, err := kb.SpaceFiles.Get(r, l, rel, max)
		if err != nil {
			return nil
		}
		return b
	}
	abs, err := kb.ResolveShared(reqCtx(r), m.foldersOn(), rel, m.kbRoot())
	if err != nil {
		return nil
	}
	st, err := reach.Stat(m.kbRoot(), abs)
	if err != nil || !st.Mode().IsRegular() || st.Size() > max {
		return nil
	}
	b, err := reach.ReadFile(m.kbRoot(), abs)
	if err != nil {
		return nil
	}
	return b
}

func (m *Module) attachmentRoutes(h func(string, func(http.ResponseWriter, *http.Request) error)) {
	h("POST /api/chat/attachments", func(w http.ResponseWriter, r *http.Request) error {
		space, inSpace, err := m.attachSpace(r)
		if err != nil {
			return err
		}
		mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || !strings.HasPrefix(mt, "multipart/") || params["boundary"] == "" {
			return apierr.New(406, "the request is not multipart")
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		var part *multipart.Part
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return apierr.New(400, "no file in request")
			}
			if p.FileName() != "" {
				part = p
				break
			}
			p.Close()
		}
		if part == nil {
			return apierr.New(400, "no file in request")
		}
		if inSpace {
			name, err := sanitizeAttachName(part.FileName())
			if err != nil {
				return err
			}
			ref, err := m.attachToSpace(r, space, name, part)
			if err != nil {
				return err
			}
			return reqbody.OK(w, ref.obj)
		}
		dirAbs, err := kb.ResolveShared(reqCtx(r), m.foldersOn(), attachDir, m.kbRoot())
		if err != nil {
			return err
		}
		if err := reach.MkdirAll(m.kbRoot(), dirAbs, 0o755); err != nil {
			return err
		}
		name, err := sanitizeAttachName(part.FileName())
		if err != nil {
			return err
		}
		if _, err := reach.Lstat(m.kbRoot(), filepath.Join(dirAbs, name)); err == nil {
			ext := path.Ext(name)
			name = strings.TrimSuffix(name, ext) + "-" + strconv.FormatInt(time.Now().UnixMilli(), 36) + ext
		}
		data, err := io.ReadAll(io.LimitReader(part, maxAttachBytes+1))
		if err != nil {
			return err
		}
		if len(data) > maxAttachBytes {
			return apierr.New(413, "request file too large")
		}
		if err := reach.WriteFile(m.kbRoot(), filepath.Join(dirAbs, name), data, 0o644); err != nil {
			return err
		}
		m.reindexAttachments(r)
		ref := m.refFor(attachDir + "/" + name)
		if ref == nil {
			return apierr.New(500, "attachment write failed")
		}
		return reqbody.OK(w, ref.obj)
	})
	h("GET /api/chat/attachments", func(w http.ResponseWriter, r *http.Request) error {
		dirAbs, err := kb.Resolve(attachDir, m.kbRoot())
		if err != nil {
			return err
		}
		refs := []*attachRef{}
		// A person's own on a Studio with sign-in, and the main library's
		// for those whose go there.
		space, inSpace, err := m.attachSpace(r)
		if inSpace {
			refs = append(refs, spaceAttachments(r, space)...)
		}
		// The shared library's part is left out where the request may not
		// reach it (foldergate).
		if (!m.A.Cfg.AuthEnabled() || m.mayAttach(r) == nil) && foldergate.Closed(r.Context()) == nil {
			ents, _ := reach.ReadDir(m.kbRoot(), dirAbs)
			for _, e := range ents {
				if ref := m.refFor(attachDir + "/" + e.Name()); ref != nil {
					refs = append(refs, ref)
				}
			}
		}
		_ = err
		sort.SliceStable(refs, func(i, j int) bool { return refs[i].at.After(refs[j].at) })
		num := func(k string, def int) int {
			v := r.URL.Query().Get(k)
			if !r.URL.Query().Has(k) {
				return def
			}
			f := reqbody.JSNumber(v)
			if f != f || f == 0 {
				if k == "limit" {
					return 50
				}
				return 0
			}
			return int(f)
		}
		off, lim := num("offset", 0), num("limit", 50)
		out := []any{}
		for i := max(off, 0); i < len(refs) && i < off+lim; i++ {
			out = append(out, refs[i].obj)
		}
		return reqbody.OK(w, reqbody.O("attachments", out, "total", len(refs)))
	})
	h("GET /api/chat/attachments/{id}/download", func(w http.ResponseWriter, r *http.Request) error {
		lib, rel, err := decodeAttachID(r.PathValue("id"))
		if err != nil {
			return err
		}
		if lib != "" {
			b := m.attachmentBytes(r, lib, rel, maxAttachBytes)
			if b == nil {
				return apierr.New(404, "not found")
			}
			w.Header().Set("Content-Type", kb.MimeFor(rel))
			w.Header().Set("Content-Disposition", `attachment; filename="`+path.Base(rel)+`"`)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, err = w.Write(b)
			return err
		}
		abs, err := kb.ResolveShared(reqCtx(r), m.foldersOn(), rel, m.kbRoot())
		if err != nil {
			return err
		}
		f, err := reach.Open(m.kbRoot(), abs)
		if err != nil {
			return apierr.New(404, "not found")
		}
		defer f.Close()
		w.Header().Set("Content-Type", kb.MimeFor(abs))
		w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(abs)+`"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, err = io.Copy(w, f)
		return err
	})
	h("DELETE /api/chat/attachments/{id}", func(w http.ResponseWriter, r *http.Request) error {
		lib, rel, err := decodeAttachID(r.PathValue("id"))
		if err != nil {
			return err
		}
		if lib != "" {
			l, err := spaceNamed(r, lib)
			if err != nil || kb.SpaceFiles == nil {
				return apierr.New(404, "not found")
			}
			if _, _, err := kb.SpaceFiles.Delete(r, l, []string{rel}); err != nil {
				return err
			}
			kb.SpaceFiles.Changed(r, l, []string{rel})
			return reqbody.OK(w, reqbody.O("deleted", rel))
		}
		if err := m.mayAttach(r); err != nil {
			return err
		}
		abs, err := kb.ResolveShared(reqCtx(r), m.foldersOn(), rel, m.kbRoot())
		if err != nil {
			return err
		}
		if err := reach.Change(m.kbRoot(), abs, os.RemoveAll); reach.Refused(err) {
			return err
		}
		roots := kb.RootsFrom(m.A.Cfg)
		roots.DropExtract(rel)
		if kb.Default != nil {
			kb.Default.Previews.RemovePreview(rel)
		}
		os.Remove(roots.ModelCachePath("", rel))
		m.reindexAttachments(r)
		return reqbody.OK(w, reqbody.O("deleted", rel))
	})
}
