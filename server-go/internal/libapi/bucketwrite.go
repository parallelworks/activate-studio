package libapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/pwbucket"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// The Library's writes in a person's own library of an ACTIVATE bucket:
// each one is made in the bucket with that person's own sign-in, as its
// reads are (pwStoreOf), never with the Studio's account, and the library's
// index takes it at once (bucketindex.go). A write the platform or the
// store refuses makes the library read only here until it is listed again.

// bucketFiles is kb.BucketFiles and kb.BucketText.
type bucketFiles struct{ s *Service }

// bucketWriting is what the writes keep between requests: the uploads in
// parts under way, the refusals known, and the index edits.
type bucketWriting struct {
	edits bucketEdits

	mu       sync.Mutex
	uploads  map[string]*pwbucket.Upload
	refusals map[string]string
}

// folderMax is the most objects a folder renamed, moved or copied may
// hold; a larger one is for Transfers.
const folderMax = 10000

// bucketWritable is whether the Library may write in a bucket library, and
// why not: an ACTIVATE bucket of a person (or of the one person of a Studio
// with sign-in off) is written as them, until the store refuses.
func (s *Service) bucketWritable(d libraries.Def) (bool, string) {
	if !d.Bucket.PW() || d.Owner == "" && s.a.Cfg.AuthEnabled() {
		return false, ""
	}
	if why := s.builds.bw.refusedOf(s, d.ID); why != "" {
		return false, why
	}
	return true, ""
}

func (s *Service) refusalFile(id string) string {
	return filepath.Join(s.Reg.BuiltLibraryDir(id), "writes.json")
}

// refusalUnread is why the Library does not write in a bucket whose
// record of refusals cannot be read: it may hold one (Notices tells
// administrators which file).
const refusalUnread = "The Studio's record of whether this bucket refused its writes could not be read, so the Library does not write in it until an administrator puts it right."

// refusalKind is what writes.json holds.
func refusalKind(b []byte) bool {
	var v map[string]string
	return json.Unmarshal(b, &v) == nil
}

// refusedOf is why the bucket refused the Library's last write, "" for
// none known. A record that cannot be read is a refusal of its own
// (refusalUnread); one not JSON says none; either is read again at the
// next look.
func (w *bucketWriting) refusedOf(s *Service, id string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.refusals == nil {
		w.refusals = map[string]string{}
	}
	why, ok := w.refusals[id]
	if !ok {
		raw, err := unread.Read(s.a.Cfg.IndexBase, s.refusalFile(id), false, refusalKind)
		if unread.Refuses(err) {
			return refusalUnread
		}
		var rec struct {
			Refused string `json:"refused"`
		}
		_ = json.Unmarshal(raw, &rec)
		why = rec.Refused
		// One not JSON is looked at again, in case it is repaired.
		if err == nil {
			w.refusals[id] = why
		}
	}
	return why
}

// refuse records why the bucket refused a write; "" forgets it, as a
// listing asked for does, so writing is tried again.
func (w *bucketWriting) refuse(s *Service, id, why string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.refusals == nil {
		w.refusals = map[string]string{}
	}
	if w.refusals[id] == why {
		return
	}
	w.refusals[id] = why
	f := s.refusalFile(id)
	// Not removed or written over while it cannot be read: kept in memory,
	// and read again at the next look. One not JSON is kept aside first.
	_, err := unread.Read(s.a.Cfg.IndexBase, f, false, refusalKind)
	if unread.Refuses(err) || unread.MakeWay(s.a.Cfg.IndexBase, f, refusalKind, err) != nil {
		delete(w.refusals, id)
		return
	}
	if why == "" {
		os.Remove(f)
		return
	}
	raw, _ := json.Marshal(map[string]string{"refused": why, "at": isoNow()})
	if os.MkdirAll(filepath.Dir(f), 0o755) == nil {
		os.WriteFile(f, raw, 0o644)
	}
}

// bucketTarget is the library a kb library stands for and its bucket, read
// and written as its owner.
type bucketTarget struct {
	l  libraries.Library
	st *pwbucket.Store
}

func (f bucketFiles) target(r *http.Request, lib kb.Library) (bucketTarget, error) {
	l, _, err := kbResolver{f.s}.full(r, lib)
	if err != nil {
		return bucketTarget{}, err
	}
	if !l.Bucket.PW() {
		return bucketTarget{}, apierr.New(403, "%s is read only", l.Label)
	}
	if !l.Writable {
		if l.ReadOnlyWhy != "" {
			return bucketTarget{}, apierr.New(403, "%s", l.ReadOnlyWhy)
		}
		return bucketTarget{}, apierr.New(403, "%s is read only", l.Label)
	}
	if err := f.s.openVisit(r, l); err != nil {
		return bucketTarget{}, err
	}
	bk, err := f.s.pwStoreOf(l.Owner, l.Bucket, false)
	if err != nil {
		return bucketTarget{}, err
	}
	return bucketTarget{l, bk.s}, nil
}

// key is a library path's object key; a folder's key has no slash after.
func (t bucketTarget) key(rel string) (string, error) { return objectPath(t.l.Bucket, rel) }

// failed is a write's error as the Library shows it. A refusal is said in
// one line, and the library is read only here from then on.
func (f bucketFiles) failed(t bucketTarget, err error) error {
	var re *pwbucket.Refusal
	if errors.As(err, &re) {
		why := firstLine(re.Message)
		f.s.builds.bw.refuse(f.s, t.l.ID, truncRunes("Read only: the bucket refused a change ("+why+"). List again, in Settings, tries again.", 400))
		return apierr.New(403, "The bucket refused this change: %s", truncRunes(why, 300))
	}
	if errors.Is(err, pwbucket.ErrChanged) {
		return apierr.New(409, "Someone else changed it meanwhile. Open it again and retry.")
	}
	return pwBucketErr(err)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// edit makes edits in t's index at once, and again in the index a listing
// running now swaps in.
func (f bucketFiles) edit(t bucketTarget, edits ...indexEdit) {
	w := &f.s.builds.bw
	l := w.edits.lock(t.l.ID)
	l.Lock()
	defer l.Unlock()
	if f.s.builds.buckets.isListing(t.l.ID) {
		w.edits.keep(t.l.ID, edits)
	}
	if err := editIndex(t.l.IndexRoot, edits); err != nil {
		f.s.builds.libLog(t.l.ID, "a change could not be put in its index; the next listing has it", err)
	}
}

// replayEdits makes the edits kept while a listing ran in the index it
// swapped in, which may not have seen them.
func (b *builds) replayEdits(id, tree string) {
	l := b.bw.edits.lock(id)
	l.Lock()
	defer l.Unlock()
	if edits := b.bw.edits.take(id); len(edits) > 0 {
		if err := editIndex(tree, edits); err != nil {
			b.libLog(id, "changes made while it was listed could not be put in its new index", err)
		}
	}
}

// libRel is a key's path in the library.
func (t bucketTarget) libRel(key string) string {
	if t.l.Bucket.Path == "" {
		return key
	}
	return strings.TrimPrefix(key, strings.Trim(t.l.Bucket.Path, "/")+"/")
}

// what is what is at key: a file, a folder (objects under key/), or nothing.
func (t bucketTarget) what(ctx context.Context, key string) (file bool, e pwbucket.Entry, dir bool, err error) {
	e, err = t.st.Stat(ctx, key)
	var nf *pwbucket.NotFound
	switch {
	case err == nil && !e.IsDir:
		return true, e, false, nil
	case err != nil && !errors.As(err, &nf):
		return false, e, false, err
	}
	keys, _, err := t.st.Keys(ctx, key, 1)
	if err != nil && !errors.As(err, &nf) {
		return false, e, false, err
	}
	return false, e, len(keys) > 0 || t.st.Marker(ctx, key), nil
}

func (f bucketFiles) List(r *http.Request, lib kb.Library, rel string) ([]kb.Entry, error) {
	t, err := f.target(r, lib)
	if err != nil {
		return nil, err
	}
	dir := strings.Trim(t.l.Bucket.Path, "/")
	if c := strings.Trim(rel, "/"); c != "" {
		if dir, err = t.key(c); err != nil {
			return nil, err
		}
	}
	list, _, err := t.st.Browse(r.Context(), dir, folderMax)
	if err != nil {
		return nil, f.failed(t, err)
	}
	out := make([]kb.Entry, 0, len(list))
	for _, e := range list {
		name := path.Base(e.Path)
		p := name
		if c := strings.Trim(rel, "/"); c != "" {
			p = c + "/" + name
		}
		typ := "file"
		if e.IsDir {
			typ = "dir"
		}
		out = append(out, kb.Entry{Name: name, Path: p, Type: typ, Size: e.Size, Mtime: e.ModTime.Unix(), Kind: kb.Classify(name, e.IsDir)})
	}
	return out, nil
}

func (f bucketFiles) Mkdir(r *http.Request, lib kb.Library, rel string) error {
	t, err := f.target(r, lib)
	if err != nil {
		return err
	}
	key, err := t.key(rel)
	if err != nil {
		return err
	}
	file, _, dir, err := t.what(r.Context(), key)
	switch {
	case err != nil:
		return f.failed(t, err)
	case file:
		return apierr.New(409, "There is already a file named %s here.", path.Base(rel))
	case dir:
		return apierr.New(409, "There is already a folder named %s here.", path.Base(rel))
	}
	if err := t.st.Mkdir(r.Context(), key); err != nil {
		return f.failed(t, err)
	}
	f.edit(t, indexEdit{Path: strings.Trim(rel, "/"), Dir: true})
	return nil
}

// spooled is src held here, in memory or a file of its own, and what reads
// it again for each try of the write.
func spooled(src io.Reader, max int64) (body func() io.Reader, size int64, done func(), err error) {
	br := bufio.NewReaderSize(src, 1<<20)
	head, err := br.Peek(1 << 20)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, 0, nil, err
	}
	if len(head) < 1<<20 {
		b := append([]byte{}, head...)
		if int64(len(b)) > max {
			return nil, 0, nil, apierr.New(413, "This file is over the size allowed here.")
		}
		return pwbucket.Bytes(b), int64(len(b)), func() {}, nil
	}
	tmp, err := os.CreateTemp("", "studio-bucket-put-")
	if err != nil {
		return nil, 0, nil, err
	}
	done = func() { tmp.Close(); os.Remove(tmp.Name()) }
	n, err := io.Copy(tmp, io.LimitReader(br, max+1))
	if err != nil {
		done()
		return nil, 0, nil, err
	}
	if n > max {
		done()
		return nil, 0, nil, apierr.New(413, "This file is over the size allowed here.")
	}
	return func() io.Reader { return io.NewSectionReader(tmp, 0, n) }, n, done, nil
}

func (f bucketFiles) Put(r *http.Request, lib kb.Library, rel string, src io.Reader, max int64) error {
	t, err := f.target(r, lib)
	if err != nil {
		return err
	}
	key, err := t.key(rel)
	if err != nil {
		return err
	}
	body, size, done, err := spooled(src, max)
	if err != nil {
		return err
	}
	defer done()
	if err := t.st.Put(r.Context(), key, body, size, pwbucket.Cond{}); err != nil {
		return f.failed(t, err)
	}
	f.edit(t, indexEdit{Path: strings.Trim(rel, "/"), Size: size, MTime: time.Now().Unix()})
	return nil
}

// partsToken is an upload in parts as kb keeps it: the object's key and the
// store's id of the upload, so that it can be ended after a restart.
type partsToken struct {
	Key string `json:"key"`
	ID  string `json:"id,omitempty"`
	N   string `json:"n"`
}

func (f bucketFiles) StartParts(r *http.Request, lib kb.Library, rel string, size, need int64) (string, error) {
	t, err := f.target(r, lib)
	if err != nil {
		return "", err
	}
	key, err := t.key(rel)
	if err != nil {
		return "", err
	}
	u, err := t.st.StartUpload(r.Context(), key, kb.UploadPart)
	if err != nil {
		return "", f.failed(t, err)
	}
	raw, _ := json.Marshal(partsToken{Key: key, ID: u.UploadID(), N: fmt.Sprint(time.Now().UnixNano())})
	tok := string(raw)
	w := &f.s.builds.bw
	w.mu.Lock()
	if w.uploads == nil {
		w.uploads = map[string]*pwbucket.Upload{}
	}
	w.uploads[tok] = u
	w.mu.Unlock()
	return tok, nil
}

func (f bucketFiles) upload(dir string) *pwbucket.Upload {
	w := &f.s.builds.bw
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.uploads[dir]
}

func (f bucketFiles) WritePart(r *http.Request, lib kb.Library, dir string, off, n int64, src io.Reader) error {
	u := f.upload(dir)
	if u == nil {
		return apierr.New(410, "This upload ended. Add the file again.")
	}
	if err := u.Part(r.Context(), off, n, src); err != nil {
		t, terr := f.target(r, lib)
		if terr != nil {
			return terr
		}
		return f.failed(t, err)
	}
	return nil
}

func (f bucketFiles) LandParts(r *http.Request, lib kb.Library, dir, rel string, size int64) error {
	t, err := f.target(r, lib)
	if err != nil {
		return err
	}
	u := f.upload(dir)
	if u == nil {
		return apierr.New(410, "This upload ended. Add the file again.")
	}
	err = u.Finish(r.Context(), size)
	w := &f.s.builds.bw
	w.mu.Lock()
	delete(w.uploads, dir)
	w.mu.Unlock()
	if err != nil {
		u.Abort(context.WithoutCancel(r.Context()))
		return f.failed(t, err)
	}
	f.edit(t, indexEdit{Path: strings.Trim(rel, "/"), Size: size, MTime: time.Now().Unix()})
	return nil
}

func (f bucketFiles) DropParts(r *http.Request, lib kb.Library, dir string) error {
	w := &f.s.builds.bw
	w.mu.Lock()
	u := w.uploads[dir]
	delete(w.uploads, dir)
	w.mu.Unlock()
	if u != nil {
		return u.Abort(r.Context())
	}
	// One a stop left: ended in the store by its key and id.
	var tok partsToken
	if json.Unmarshal([]byte(dir), &tok) != nil || tok.ID == "" {
		return nil
	}
	t, err := f.target(r, lib)
	if err != nil {
		return err
	}
	return t.st.DropUpload(r.Context(), tok.Key, tok.ID)
}

// folderObjects is every object under a folder key, with markers as
// folders, up to folderMax.
func (t bucketTarget) folderObjects(ctx context.Context, dir string) ([]pwbucket.Entry, error) {
	var out []pwbucket.Entry
	errMany := errors.New("many")
	err := t.st.Walk(ctx, dir, func(e pwbucket.Entry) error {
		if len(out) == folderMax {
			return errMany
		}
		out = append(out, e)
		return nil
	})
	if errors.Is(err, errMany) {
		return nil, apierr.New(413, "This folder holds over %s objects. Copy it with Transfers.", apierr.Count(folderMax))
	}
	return out, err
}

// copyFolder copies every object under from to the same place under to,
// and makes the empty folders there; the index edits of what it made.
func (f bucketFiles) copyFolder(ctx context.Context, t bucketTarget, from, to string) ([]indexEdit, error) {
	list, err := t.folderObjects(ctx, from)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	edits := []indexEdit{{Path: t.libRel(to), Dir: true}}
	full := map[string]bool{}
	for _, e := range list {
		if !e.IsDir {
			for d := path.Dir(e.Path); d != "."; d = path.Dir(d) {
				full[d] = true
			}
		}
	}
	for _, e := range list {
		dst := to + "/" + e.Path
		if e.IsDir {
			if full[e.Path] {
				continue
			}
			if err := t.st.Mkdir(ctx, dst); err != nil {
				return edits, err
			}
			edits = append(edits, indexEdit{Path: t.libRel(dst), Dir: true})
			continue
		}
		if err := t.st.Copy(ctx, from+"/"+e.Path, dst, e.Size); err != nil {
			return edits, err
		}
		edits = append(edits, indexEdit{Path: t.libRel(dst), Size: e.Size, MTime: now})
	}
	// A folder with nothing in it is copied as an empty folder.
	if len(list) == 0 {
		if err := t.st.Mkdir(ctx, to); err != nil {
			return edits, err
		}
	}
	return edits, nil
}

// relocate puts what is at from at to: a file copied then deleted, a
// folder's objects copied then the folder deleted.
func (f bucketFiles) relocate(ctx context.Context, t bucketTarget, from, to string) error {
	file, e, dir, err := t.what(ctx, from)
	if err != nil {
		return err
	}
	tfile, _, tdir, err := t.what(ctx, to)
	switch {
	case err != nil:
		return err
	case tfile || tdir:
		return apierr.New(409, "There is already something named %s there.", path.Base(to))
	}
	switch {
	case file:
		if err := t.st.Copy(ctx, from, to, e.Size); err != nil {
			return err
		}
		f.edit(t, indexEdit{Path: t.libRel(to), Size: e.Size, MTime: e.ModTime.Unix()})
		if err := t.st.Delete(ctx, []string{from}); err != nil {
			return err
		}
		f.edit(t, indexEdit{Path: t.libRel(from), Gone: true})
	case dir:
		if to == from || strings.HasPrefix(to, from+"/") {
			return apierr.New(400, "A folder cannot go into itself.")
		}
		edits, err := f.copyFolder(ctx, t, from, to)
		f.edit(t, edits...)
		if err != nil {
			return err
		}
		if _, err := t.st.DeleteFolder(ctx, from); err != nil {
			return err
		}
		f.edit(t, indexEdit{Path: t.libRel(from), Dir: true, Gone: true})
	default:
		return apierr.New(404, "%s is not in the bucket.", path.Base(from))
	}
	return nil
}

func (f bucketFiles) Rename(r *http.Request, lib kb.Library, rel, name string) (string, error) {
	t, err := f.target(r, lib)
	if err != nil {
		return "", err
	}
	rel = strings.Trim(rel, "/")
	to := name
	if d := path.Dir(rel); d != "." {
		to = d + "/" + name
	}
	from, err := t.key(rel)
	if err != nil {
		return "", err
	}
	dst, err := t.key(to)
	if err != nil {
		return "", err
	}
	if dst == from {
		return to, nil
	}
	if err := f.relocate(r.Context(), t, from, dst); err != nil {
		return "", f.failed(t, err)
	}
	return to, nil
}

func (f bucketFiles) Move(r *http.Request, lib kb.Library, rels []string, dest string) ([]kb.Moved, []kb.Skipped, error) {
	t, err := f.target(r, lib)
	if err != nil {
		return nil, nil, err
	}
	var moved []kb.Moved
	var skipped []kb.Skipped
	for _, rel := range rels {
		rel = strings.Trim(rel, "/")
		to := path.Base(rel)
		if dest != "" {
			to = dest + "/" + to
		}
		if to == rel {
			skipped = append(skipped, kb.Skipped{Path: rel, Reason: "already there"})
			continue
		}
		from, err := t.key(rel)
		if err == nil {
			var dst string
			if dst, err = t.key(to); err == nil {
				err = f.relocate(r.Context(), t, from, dst)
			}
		}
		if err != nil {
			e := f.failed(t, err)
			var re *pwbucket.Refusal
			if errors.As(err, &re) {
				return moved, skipped, e
			}
			skipped = append(skipped, kb.Skipped{Path: rel, Reason: e.Error()})
			continue
		}
		moved = append(moved, kb.Moved{From: rel, To: to})
	}
	return moved, skipped, nil
}

// Copy copies each item into dest, named "<stem> copy<ext>" (then " copy
// 2" and on) where the name is taken, as the main library names copies.
func (f bucketFiles) Copy(r *http.Request, lib kb.Library, rels []string, dest string) ([]kb.Moved, []kb.Skipped, error) {
	t, err := f.target(r, lib)
	if err != nil {
		return nil, nil, err
	}
	ctx := r.Context()
	var copied []kb.Moved
	var skipped []kb.Skipped
	one := func(rel string) (string, error) {
		from, err := t.key(rel)
		if err != nil {
			return "", err
		}
		file, e, dir, err := t.what(ctx, from)
		if err != nil {
			return "", err
		}
		if !file && !dir {
			return "", apierr.New(404, "%s is not in the bucket.", path.Base(rel))
		}
		if dir && (dest == rel || strings.HasPrefix(dest, rel+"/")) {
			return "", apierr.New(400, "A folder cannot go into itself.")
		}
		name := path.Base(rel)
		ext := ""
		if file {
			ext = kb.ExtName(name)
		}
		stem := strings.TrimSuffix(name, ext)
		join := func(n string) string {
			if dest != "" {
				return dest + "/" + n
			}
			return n
		}
		to := join(name)
		var dst string
		for n := 2; ; n++ {
			if dst, err = t.key(to); err != nil {
				return "", err
			}
			tf, _, td, err := t.what(ctx, dst)
			if err != nil {
				return "", err
			}
			if !tf && !td {
				break
			}
			if n > 50 {
				return "", apierr.New(409, "too many copies of that name")
			}
			cand := fmt.Sprintf("%s copy %d%s", stem, n, ext)
			if n == 2 {
				cand = stem + " copy" + ext
			}
			to = join(cand)
		}
		if file {
			if err := t.st.Copy(ctx, from, dst, e.Size); err != nil {
				return "", err
			}
			f.edit(t, indexEdit{Path: to, Size: e.Size, MTime: time.Now().Unix()})
			return to, nil
		}
		edits, err := f.copyFolder(ctx, t, from, dst)
		f.edit(t, edits...)
		return to, err
	}
	for _, rel := range rels {
		rel = strings.Trim(rel, "/")
		to, err := one(rel)
		if err != nil {
			e := f.failed(t, err)
			var re *pwbucket.Refusal
			if errors.As(err, &re) {
				return copied, skipped, e
			}
			skipped = append(skipped, kb.Skipped{Path: rel, Reason: e.Error()})
			continue
		}
		copied = append(copied, kb.Moved{From: rel, To: to})
	}
	return copied, skipped, nil
}

func (f bucketFiles) Delete(r *http.Request, lib kb.Library, rels []string) ([]string, []kb.Skipped, error) {
	t, err := f.target(r, lib)
	if err != nil {
		return nil, nil, err
	}
	ctx := r.Context()
	var deleted []string
	var skipped []kb.Skipped
	for _, rel := range rels {
		rel = strings.Trim(rel, "/")
		err := func() error {
			key, err := t.key(rel)
			if err != nil {
				return err
			}
			file, _, dir, err := t.what(ctx, key)
			switch {
			case err != nil:
				return err
			case file:
				if err := t.st.Delete(ctx, []string{key}); err != nil {
					return err
				}
				f.edit(t, indexEdit{Path: rel, Gone: true})
			case dir:
				if _, err := t.st.DeleteFolder(ctx, key); err != nil {
					return err
				}
				f.edit(t, indexEdit{Path: rel, Dir: true, Gone: true})
			default:
				// An empty folder of the index alone, or one already gone.
				if err := t.st.Delete(ctx, []string{key + "/"}); err != nil {
					return err
				}
				f.edit(t, indexEdit{Path: rel, Dir: true, Gone: true}, indexEdit{Path: rel, Gone: true})
			}
			return nil
		}()
		if err != nil {
			e := f.failed(t, err)
			var re *pwbucket.Refusal
			if errors.As(err, &re) {
				return deleted, skipped, e
			}
			skipped = append(skipped, kb.Skipped{Path: rel, Reason: e.Error()})
			continue
		}
		deleted = append(deleted, rel)
	}
	return deleted, skipped, nil
}

// Changed: each write above has put its change in the index already.
// Changed tells the person's open pages; a bucket's index is built again
// only when asked.
func (f bucketFiles) Changed(r *http.Request, _ kb.Library, _ []string) {
	mainlib.TouchFor(mainlib.Account(r))
}

func (f bucketFiles) Get(r *http.Request, lib kb.Library, rel string, max int64) ([]byte, error) {
	t, err := f.target(r, lib)
	if err != nil {
		return nil, err
	}
	key, err := t.key(rel)
	if err != nil {
		return nil, err
	}
	file, e, dir, err := t.what(r.Context(), key)
	switch {
	case err != nil:
		return nil, f.failed(t, err)
	case dir:
		return nil, apierr.New(409, "%s is a folder.", path.Base(rel))
	case !file:
		return nil, apierr.New(404, "%s is not in the bucket.", path.Base(rel))
	case e.Size > max:
		return nil, apierr.New(413, "%s is too large.", path.Base(rel))
	}
	b, err := t.st.Read(r.Context(), key, max+1)
	if err != nil {
		return nil, f.failed(t, err)
	}
	if int64(len(b)) > max {
		return nil, apierr.New(413, "%s is too large.", path.Base(rel))
	}
	return b, nil
}

// ---- text ----

func (f bucketFiles) OpenText(r *http.Request, lib kb.Library, rel string, max int) ([]byte, error) {
	return f.Get(r, lib, rel, int64(max))
}

func (f bucketFiles) CreateText(r *http.Request, lib kb.Library, rel string, data []byte) error {
	t, err := f.target(r, lib)
	if err != nil {
		return err
	}
	key, err := t.key(rel)
	if err != nil {
		return err
	}
	file, _, dir, err := t.what(r.Context(), key)
	switch {
	case err != nil:
		return f.failed(t, err)
	case file || dir:
		return &kb.TextConflict{State: kb.TextExists}
	}
	err = t.st.Put(r.Context(), key, pwbucket.Bytes(data), int64(len(data)), pwbucket.Cond{Absent: true})
	if errors.Is(err, pwbucket.ErrChanged) {
		return &kb.TextConflict{State: kb.TextExists}
	}
	if err != nil {
		return f.failed(t, err)
	}
	f.edit(t, indexEdit{Path: strings.Trim(rel, "/"), Size: int64(len(data)), MTime: time.Now().Unix()})
	return nil
}

// SaveText replaces a text object when it is still as it was opened: what
// it holds now is compared with base, and the write names the object's
// ETag or generation as read, so a change in between is refused by the
// store too.
func (f bucketFiles) SaveText(r *http.Request, lib kb.Library, rel string, data []byte, base string) error {
	t, err := f.target(r, lib)
	if err != nil {
		return err
	}
	key, err := t.key(rel)
	if err != nil {
		return err
	}
	ctx := r.Context()
	file, e, _, err := t.what(ctx, key)
	switch {
	case err != nil:
		return f.failed(t, err)
	case !file:
		return &kb.TextConflict{State: kb.TextMissing}
	case e.Size > kb.MaxEditBytes:
		return &kb.TextConflict{State: kb.TextChanged}
	}
	cur, err := t.st.Read(ctx, key, kb.MaxEditBytes+1)
	if err != nil {
		return f.failed(t, err)
	}
	if v := kb.TextVersion(cur); v != base {
		return &kb.TextConflict{State: kb.TextChanged, Version: v}
	}
	err = t.st.Put(ctx, key, pwbucket.Bytes(data), int64(len(data)), pwbucket.Cond{Match: e.Tag})
	if errors.Is(err, pwbucket.ErrChanged) {
		v := ""
		if now, rerr := t.st.Read(ctx, key, kb.MaxEditBytes+1); rerr == nil {
			v = kb.TextVersion(now)
		}
		return &kb.TextConflict{State: kb.TextChanged, Version: v}
	}
	if err != nil {
		return f.failed(t, err)
	}
	f.edit(t, indexEdit{Path: strings.Trim(rel, "/"), Size: int64(len(data)), MTime: time.Now().Unix()})
	return nil
}

// ---- how many objects a delete removes ----

// bucketCount answers how many objects deleting paths of a bucket library
// removes, so the Library can say it first: {objects, more}.
func (s *Service) bucketCount(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	v, err := s.viewer(r)
	if err != nil {
		return err
	}
	l, err := s.Reg.Get(r.Context(), id, s.kbLabel(), v)
	if err != nil {
		return err
	}
	if !l.Bucket.PW() {
		return apierr.New(400, "not a library of an ACTIVATE bucket")
	}
	t, err := bucketFiles{s}.target(r, ToKB(l))
	if err != nil {
		return err
	}
	n, more := 0, false
	for _, rel := range r.URL.Query()["path"] {
		key, err := t.key(rel)
		if err != nil {
			return err
		}
		file, _, _, err := t.what(r.Context(), key)
		if err != nil {
			return pwBucketErr(err)
		}
		if file {
			n++
			continue
		}
		keys, m, err := t.st.Keys(r.Context(), key, folderMax)
		if err != nil {
			return pwBucketErr(err)
		}
		for _, k := range keys {
			if !strings.HasSuffix(k, "/") {
				n++
			}
		}
		more = more || m
	}
	apierr.JSON(w, 200, map[string]any{"objects": n, "more": more})
	return nil
}
