package pwbucket

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Writes to a bucket, as the person whose sign-in the Store reads with:
// with the bucket's short-term credential where the store is asked
// directly, else through `pw buckets cp` and `pw buckets rm`. A folder is
// an empty object whose key ends in a slash, as ACTIVATE's own file
// explorer makes one. A rename or a move is a copy in the store, then a
// delete.

// writer is a store a credential writes to.
type writer interface {
	put(ctx context.Context, cr Cred, key string, body func() io.Reader, size int64, cond Cond) (tag string, err error)
	copy(ctx context.Context, cr Cred, from, to string, size int64) error
	// remove deletes keys, at most removeMax of them; one not there is no
	// error.
	remove(ctx context.Context, cr Cred, keys []string) error
	startParts(ctx context.Context, cr Cred, key string) (id string, err error)
	putPart(ctx context.Context, cr Cred, key, id string, n int, body func() io.Reader, size int64) (tag string, err error)
	finishParts(ctx context.Context, cr Cred, key, id string, tags []string) error
	dropParts(ctx context.Context, cr Cred, key, id string) error
}

// Cond is what must hold of an object for a write to be made: Match its
// tag as a read gave it (an S3 ETag, a Google generation), or Absent no
// object of that key at all.
type Cond struct {
	Match  string
	Absent bool
}

// ErrChanged is a write whose Cond did not hold: someone else changed the
// object, or made one of that name.
var ErrChanged = errors.New("the object changed after it was read")

// Refusal is a write the platform or the store refused for the person: a
// grant to read only, a bucket's policy.
type Refusal struct{ Message string }

func (e *Refusal) Error() string { return e.Message }

// deniedRe is a refusal in what pw says.
var deniedRe = regexp.MustCompile(`(?i)access ?denied|forbidden|\b403\b|permission|not (authorized|allowed)|unauthorized|read[- ]only|insufficient`)

// refusal is err as a Refusal, where it is one.
func refusal(err error) error {
	var se *StoreError
	var re *RunError
	switch {
	case errors.As(err, &se) && (se.Status == http.StatusForbidden || se.Code == "AccessDenied" || se.Code == "AllAccessDisabled"):
		return &Refusal{err.Error()}
	case errors.As(err, &re) && deniedRe.MatchString(re.Message):
		return &Refusal{re.Message}
	}
	return err
}

// precondition is whether the store said a Cond did not hold.
func precondition(err error) bool {
	var se *StoreError
	return errors.As(err, &se) && (se.Status == http.StatusPreconditionFailed || se.Code == "PreconditionFailed" || se.Status == http.StatusConflict && se.Code == "ConditionalRequestConflict")
}

// putMax is the largest object written in one request; a larger one goes
// in parts of putPart.
var (
	putMax  int64 = 64 << 20
	putPart int64 = 16 << 20
)

// writerOf is the store's writer and credential, or nil when the bucket is
// written through the CLI.
func (s *Store) writerOf(ctx context.Context) (writer, client, Cred, error) {
	c, cr, err := s.direct(ctx)
	if err != nil || c == nil {
		return nil, nil, Cred{}, err
	}
	w, ok := c.(writer)
	if !ok {
		return nil, nil, Cred{}, nil
	}
	return w, c, cr, nil
}

// viaCLI is whether a direct write's failure is one the CLI may still do:
// the store could not be reached or refused this credential. Its answer
// then decides.
func viaCLI(ctx context.Context, err error) bool {
	return ctx.Err() == nil && refused(err) && !precondition(err)
}

// Put writes an object whole: size bytes, which body gives, again for each
// try. cond is checked by the store where it is asked directly; through the
// CLI it is not, and the caller's own check before is what holds.
func (s *Store) Put(ctx context.Context, key string, body func() io.Reader, size int64, cond Cond) error {
	if err := writeKey(key, true); err != nil {
		return err
	}
	w, c, cr, err := s.writerOf(ctx)
	if err != nil {
		return err
	}
	if w != nil {
		if size > putMax && !strings.HasSuffix(key, "/") {
			err = s.putParts(ctx, w, c, cr, key, body, size)
		} else {
			err = s.ask(ctx, c, &cr, func(cr Cred) error { _, err := w.put(ctx, cr, key, body, size, cond); return err }, nil)
		}
		if err == nil || !viaCLI(ctx, err) {
			return s.wrote(err)
		}
		if strings.HasSuffix(key, "/") {
			return s.wrote(err)
		}
		if cerr := s.cpIn(ctx, key, body, size); cerr != nil {
			return s.wrote(eitherWay(err, cerr))
		}
		return nil
	}
	if strings.HasSuffix(key, "/") {
		return errors.New("an empty folder cannot be made in this bucket through the pw CLI; add a file to a new folder instead")
	}
	return s.wrote(s.cpIn(ctx, key, body, size))
}

// wrote is a write's error as the caller takes it: a Refusal, ErrChanged,
// NotFound, or as it was.
func (s *Store) wrote(err error) error {
	if err == nil {
		return nil
	}
	if precondition(err) {
		return ErrChanged
	}
	return refusal(err)
}

// putParts writes a large object in parts, each from its place in body.
func (s *Store) putParts(ctx context.Context, w writer, c client, cr Cred, key string, body func() io.Reader, size int64) error {
	var id string
	if err := s.ask(ctx, c, &cr, func(cr Cred) (err error) { id, err = w.startParts(ctx, cr, key); return err }, nil); err != nil {
		return err
	}
	var tags []string
	for off, n := int64(0), 1; off < size; off, n = off+putPart, n+1 {
		length := min(putPart, size-off)
		at := off
		part := func() io.Reader {
			r := body()
			if ra, ok := r.(io.ReaderAt); ok {
				return io.NewSectionReader(ra, at, length)
			}
			io.CopyN(io.Discard, r, at)
			return io.LimitReader(r, length)
		}
		var tag string
		if err := s.ask(ctx, c, &cr, func(cr Cred) (err error) { tag, err = w.putPart(ctx, cr, key, id, n, part, length); return err }, nil); err != nil {
			w.dropParts(context.WithoutCancel(ctx), cr, key, id)
			return err
		}
		tags = append(tags, tag)
	}
	return s.ask(ctx, c, &cr, func(cr Cred) error { return w.finishParts(ctx, cr, key, id, tags) }, nil)
}

// eitherWay is why a write failed directly and through the CLI.
func eitherWay(direct, cli error) error {
	if strings.TrimSpace(direct.Error()) == strings.TrimSpace(cli.Error()) {
		return direct
	}
	return fmt.Errorf("%w; through the pw CLI: %s", direct, cli.Error())
}

// Mkdir makes a folder as ACTIVATE's file explorer does: an empty object
// whose key is the folder's with a slash after it.
func (s *Store) Mkdir(ctx context.Context, dir string) error {
	dir = strings.Trim(dir, "/")
	if err := writeKey(dir, false); err != nil {
		return err
	}
	return s.Put(ctx, dir+"/", emptyBody, 0, Cond{})
}

// writeKey refuses a key no write names: empty, or with an empty name in
// it.
func writeKey(key string, marker bool) error {
	k := key
	if marker {
		k = strings.TrimSuffix(key, "/")
	}
	if !Plain(k) {
		return &NotFound{"name a file or a folder"}
	}
	return nil
}

// Copy copies an object to another key of the bucket, in the store; size
// is its size, which decides how S3 copies it. Through the CLI it is read
// and written again here.
func (s *Store) Copy(ctx context.Context, from, to string, size int64) error {
	if err := writeKey(from, false); err != nil {
		return err
	}
	if err := writeKey(to, false); err != nil {
		return err
	}
	w, c, cr, err := s.writerOf(ctx)
	if err != nil {
		return err
	}
	if w != nil {
		err = s.ask(ctx, c, &cr, func(cr Cred) error { return w.copy(ctx, cr, from, to, size) }, nil)
		if err == nil || !viaCLI(ctx, err) {
			return s.wrote(notFound(err, from))
		}
		if cerr := s.copyCLI(ctx, from, to); cerr != nil {
			return s.wrote(eitherWay(err, cerr))
		}
		return nil
	}
	return s.wrote(s.copyCLI(ctx, from, to))
}

// Delete removes objects; one already gone is no error.
func (s *Store) Delete(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if err := writeKey(k, true); err != nil {
			return err
		}
	}
	if len(keys) == 0 {
		return nil
	}
	w, c, cr, err := s.writerOf(ctx)
	if err != nil {
		return err
	}
	if w != nil {
		for i := 0; i < len(keys); i += removeMax {
			batch := keys[i:min(i+removeMax, len(keys))]
			err = s.ask(ctx, c, &cr, func(cr Cred) error { return w.remove(ctx, cr, batch) }, nil)
			if err != nil {
				if !viaCLI(ctx, err) {
					return s.wrote(err)
				}
				if cerr := s.rmCLI(ctx, keys[i:], false); cerr != nil {
					return s.wrote(eitherWay(err, cerr))
				}
				return nil
			}
		}
		return nil
	}
	return s.wrote(s.rmCLI(ctx, keys, false))
}

// Marker is whether a folder's marker object ("dir/") is in the bucket,
// as asked of its store; through the CLI it is not known, and false.
func (s *Store) Marker(ctx context.Context, dir string) bool {
	dir = strings.Trim(dir, "/")
	if writeKey(dir, false) != nil {
		return false
	}
	c, cr, err := s.direct(ctx)
	if err != nil || c == nil {
		return false
	}
	// Asked whole: a marker is empty, and a range of a key that is not
	// there is refused as a range (416) by some stores.
	var res *http.Response
	err = s.ask(ctx, c, &cr, func(cr Cred) (err error) { res, err = c.get(ctx, cr, dir+"/", -1); return err }, nil)
	if err != nil {
		return false
	}
	res.Body.Close()
	return true
}

// Keys is every key under a folder, the folder's own marker among them
// when it has one, up to max (0: all); more says there were others.
func (s *Store) Keys(ctx context.Context, dir string, max int) (keys []string, more bool, err error) {
	dir = strings.Trim(dir, "/")
	if err := writeKey(dir, false); err != nil {
		return nil, false, err
	}
	errEnough := errors.New("enough")
	err = s.Walk(ctx, dir, func(e Entry) error {
		k := dir + "/" + e.Path
		if e.IsDir {
			k += "/"
		}
		if max > 0 && len(keys) == max {
			more = true
			return errEnough
		}
		keys = append(keys, k)
		return nil
	})
	if errors.Is(err, errEnough) {
		err = nil
	}
	return keys, more, err
}

// DeleteFolder removes a folder and every object under it, and says how
// many were removed. Through the CLI it is one `pw buckets rm -rf`.
func (s *Store) DeleteFolder(ctx context.Context, dir string) (int, error) {
	dir = strings.Trim(dir, "/")
	if err := writeKey(dir, false); err != nil {
		return 0, err
	}
	w, _, _, err := s.writerOf(ctx)
	if err != nil {
		return 0, err
	}
	if w == nil {
		n := -1
		if keys, _, err := s.Keys(ctx, dir, 0); err == nil {
			n = len(keys)
		}
		return n, s.wrote(s.rmCLI(ctx, []string{dir + "/"}, true))
	}
	keys, _, err := s.Keys(ctx, dir, 0)
	if err != nil {
		return 0, err
	}
	// The folder's own marker, which a listing under it may not give.
	keys = append(keys, dir+"/")
	return len(keys) - 1, s.Delete(ctx, dedupe(keys))
}

func dedupe(keys []string) []string {
	seen := map[string]bool{}
	out := keys[:0]
	for _, k := range keys {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// ---- through the CLI ----

// spool is a private folder for what the CLI copies from: closed to other
// accounts, removed by done.
func spool() (string, func(), error) {
	dir, err := os.MkdirTemp("", "studio-bucket-write-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { os.RemoveAll(dir) }, nil
}

// cpTimeout bounds one `pw buckets cp`.
var cpTimeout = 6 * time.Hour

// cpIn writes body to key with `pw buckets cp`, from a file of its own.
func (s *Store) cpIn(ctx context.Context, key string, body func() io.Reader, size int64) error {
	dir, done, err := spool()
	if err != nil {
		return err
	}
	defer done()
	f := filepath.Join(dir, path.Base(key))
	out, err := os.OpenFile(f, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(body(), size+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%d bytes came of %d", n, size)
	}
	return s.CLI.cpFile(ctx, f, s.B.URI+"/"+key)
}

func (c *CLI) cpFile(ctx context.Context, from, to string) error {
	_, err := c.run(ctx, cpTimeout, 1<<20, "cp", "-o", "text", "--", from, to)
	return err
}

// copyCLI reads an object here and writes it to another key.
func (s *Store) copyCLI(ctx context.Context, from, to string) error {
	dir, done, err := spool()
	if err != nil {
		return err
	}
	defer done()
	f := filepath.Join(dir, path.Base(from))
	if err := s.CLI.cpFile(ctx, s.B.URI+"/"+from, f); err != nil {
		return err
	}
	return s.CLI.cpFile(ctx, f, s.B.URI+"/"+to)
}

// rmJobs is how many `pw buckets rm` run at once.
const rmJobs = 4

// rmCLI removes keys, a folder's whole with recursive.
func (s *Store) rmCLI(ctx context.Context, keys []string, recursive bool) error {
	flags := "-f"
	if recursive {
		flags = "-rf"
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
		next  = make(chan string)
	)
	for range min(rmJobs, len(keys)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range next {
				if _, err := s.CLI.run(ctx, 30*time.Minute, 1<<20, "rm", flags, "--", s.B.URI+"/"+k); err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, k := range keys {
		mu.Lock()
		stop := first != nil
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}
		next <- k
	}
	close(next)
	wg.Wait()
	if first == nil {
		first = ctx.Err()
	}
	return first
}

// ---- a large object in parts ----

// Upload is a large object written in parts of a size the caller keeps,
// which may come in any order. Directly, each part is held in a file here
// until the store has it; through the CLI the parts make one file here,
// copied when they are all in.
type Upload struct {
	s        *Store
	key      string
	partSize int64
	dir      string
	done     func()

	mu    sync.Mutex
	id    string // the store's, directly
	tags  map[int]string
	whole *os.File // through the CLI
}

// UploadID is the store's id of an upload begun directly, "" through the
// CLI; with the key, DropUpload ends it after a restart.
func (u *Upload) UploadID() string { return u.id }

// StartUpload begins a large object at key.
func (s *Store) StartUpload(ctx context.Context, key string, partSize int64) (*Upload, error) {
	if err := writeKey(key, false); err != nil {
		return nil, err
	}
	dir, done, err := spool()
	if err != nil {
		return nil, err
	}
	u := &Upload{s: s, key: key, partSize: partSize, dir: dir, done: done, tags: map[int]string{}}
	w, c, cr, err := s.writerOf(ctx)
	if err == nil && w != nil {
		err = s.ask(ctx, c, &cr, func(cr Cred) (err error) { u.id, err = w.startParts(ctx, cr, key); return err }, nil)
		if err == nil {
			return u, nil
		}
		if !viaCLI(ctx, err) {
			done()
			return nil, s.wrote(err)
		}
		err = nil
	}
	if err != nil {
		done()
		return nil, err
	}
	if u.whole, err = os.OpenFile(filepath.Join(dir, "whole"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600); err != nil {
		done()
		return nil, err
	}
	return u, nil
}

// Part writes the n bytes src gives at off.
func (u *Upload) Part(ctx context.Context, off, n int64, src io.Reader) error {
	if off%u.partSize != 0 {
		return fmt.Errorf("a part starts at a multiple of %d bytes", u.partSize)
	}
	if u.id == "" {
		w, err := io.Copy(io.NewOffsetWriter(u.whole, off), io.LimitReader(src, n))
		if err == nil && w != n {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	num := int(off/u.partSize) + 1
	f, err := os.CreateTemp(u.dir, "part-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if w, err := io.Copy(f, io.LimitReader(src, n)); err != nil {
		return err
	} else if w != n {
		return io.ErrUnexpectedEOF
	}
	wr, c, cr, err := u.s.writerOf(ctx)
	if err != nil {
		return err
	}
	if wr == nil {
		return errors.New("the bucket's store can no longer be asked directly; add the file again")
	}
	var tag string
	err = u.s.ask(ctx, c, &cr, func(cr Cred) (err error) {
		tag, err = wr.putPart(ctx, cr, u.key, u.id, num, func() io.Reader { return io.NewSectionReader(f, 0, n) }, n)
		return err
	}, nil)
	if err != nil {
		return u.s.wrote(err)
	}
	u.mu.Lock()
	u.tags[num] = tag
	u.mu.Unlock()
	return nil
}

// Finish makes the object of the parts, once all of size are in.
func (u *Upload) Finish(ctx context.Context, size int64) error {
	defer u.done()
	if u.id == "" {
		defer u.whole.Close()
		f := u.whole.Name()
		u.whole.Close()
		if st, err := os.Stat(f); err != nil || st.Size() != size {
			return errors.New("the parts of the file are not all in")
		}
		return u.s.wrote(u.s.CLI.cpFile(ctx, f, u.s.B.URI+"/"+u.key))
	}
	parts := int((size + u.partSize - 1) / u.partSize)
	if size == 0 {
		parts = 1
	}
	u.mu.Lock()
	tags := make([]string, 0, parts)
	for i := 1; i <= parts; i++ {
		t, ok := u.tags[i]
		if !ok {
			u.mu.Unlock()
			return errors.New("the parts of the file are not all in")
		}
		tags = append(tags, t)
	}
	u.mu.Unlock()
	wr, c, cr, err := u.s.writerOf(ctx)
	if err != nil {
		return err
	}
	if wr == nil {
		return errors.New("the bucket's store can no longer be asked directly; add the file again")
	}
	return u.s.wrote(u.s.ask(ctx, c, &cr, func(cr Cred) error { return wr.finishParts(ctx, cr, u.key, u.id, tags) }, nil))
}

// Abort ends the upload and drops what the store holds of it.
func (u *Upload) Abort(ctx context.Context) error {
	defer u.done()
	if u.id == "" {
		u.whole.Close()
		return nil
	}
	return u.s.DropUpload(ctx, u.key, u.id)
}

// DropUpload ends an upload begun directly, by its key and id: one a Studio
// that stopped left in the store.
func (s *Store) DropUpload(ctx context.Context, key, id string) error {
	w, c, cr, err := s.writerOf(ctx)
	if err != nil || w == nil {
		return err
	}
	return s.ask(ctx, c, &cr, func(cr Cred) error { return w.dropParts(ctx, cr, key, id) }, nil)
}

// Bytes is a body of b, for Put.
func Bytes(b []byte) func() io.Reader { return func() io.Reader { return bytes.NewReader(b) } }
