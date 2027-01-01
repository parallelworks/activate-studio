package pwbucket

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeStore keeps a bucket in memory and answers S3's interface, and
// Google's JSON and XML ones, for reads and writes: tags change with each
// write, a condition is checked, and readOnly refuses every write as a
// grant to read only does.
type writeStore struct {
	mu       sync.Mutex
	obj      map[string][]byte
	tag      map[string]int
	n        int
	uploads  map[string]map[int][]byte
	readOnly bool
	log      []string
}

func newWriteStore() *writeStore {
	return &writeStore{obj: map[string][]byte{}, tag: map[string]int{}, uploads: map[string]map[int][]byte{}}
}

func (f *writeStore) set(key string, b []byte) {
	f.n++
	f.obj[key], f.tag[key] = b, f.n
}

func (f *writeStore) etag(key string) string { return fmt.Sprintf(`"e%d"`, f.tag[key]) }

func (f *writeStore) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.obj {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (f *writeStore) get(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.obj[key])
}

func (f *writeStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	f.log = append(f.log, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	fail := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `<?xml version="1.0"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
	}
	gfail := func(status int, msg string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"error":{"message":%q}}`, msg)
	}
	body, _ := io.ReadAll(r.Body)
	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	if write && f.readOnly {
		if strings.HasPrefix(r.URL.Path, "/storage/") || strings.HasPrefix(r.URL.Path, "/upload/") {
			gfail(403, "the token cannot write to this bucket")
		} else {
			fail(403, "AccessDenied")
		}
		return
	}
	// Google's JSON interface.
	if p, ok := strings.CutPrefix(r.URL.Path, "/upload/storage/v1/b/examplebucket/o"); ok && p == "" {
		key := q.Get("name")
		if g := q.Get("ifGenerationMatch"); g == "0" && f.obj[key] != nil || g != "" && g != "0" && (f.obj[key] == nil || g != strconv.Itoa(f.tag[key])) {
			gfail(412, "conditionNotMet")
			return
		}
		f.set(key, body)
		fmt.Fprintf(w, `{"generation":"%d"}`, f.tag[key])
		return
	}
	if p, ok := strings.CutPrefix(r.URL.EscapedPath(), "/storage/v1/b/examplebucket/o"); ok {
		if p == "" {
			var items []map[string]string
			for _, k := range sortedKeys(f.obj) {
				if strings.HasPrefix(k, q.Get("prefix")) {
					items = append(items, map[string]string{"name": k, "size": strconv.Itoa(len(f.obj[k])), "updated": time.Now().UTC().Format(time.RFC3339)})
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		name, rest, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/rewriteTo/b/examplebucket/o/")
		name, _ = url.PathUnescape(name)
		switch {
		case rest != "":
			to, _ := url.PathUnescape(rest)
			if f.obj[name] == nil {
				gfail(404, "No such object")
				return
			}
			f.set(to, append([]byte{}, f.obj[name]...))
			fmt.Fprint(w, `{"done":true}`)
		case r.Method == http.MethodDelete:
			if f.obj[name] == nil {
				gfail(404, "No such object")
				return
			}
			delete(f.obj, name)
			w.WriteHeader(204)
		default:
			if f.obj[name] == nil {
				gfail(404, "No such object")
				return
			}
			w.Header().Set("X-Goog-Generation", strconv.Itoa(f.tag[name]))
			w.Write(ranged(r, f.obj[name], w))
		}
		return
	}
	// S3, or Google's XML interface: /<bucket>/<key>.
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if bucket != "examplebucket" {
		fail(404, "NoSuchBucket")
		return
	}
	switch {
	case r.Method == http.MethodGet && key == "":
		type content struct {
			Key  string
			Size int64
		}
		type prefix struct{ Prefix string }
		var x struct {
			XMLName        xml.Name `xml:"ListBucketResult"`
			Contents       []content
			CommonPrefixes []prefix
		}
		seen := map[string]bool{}
		for _, k := range sortedKeys(f.obj) {
			rest, ok := strings.CutPrefix(k, q.Get("prefix"))
			if !ok {
				continue
			}
			if d, _, sub := strings.Cut(rest, "/"); q.Get("delimiter") != "" && sub {
				if !seen[d] {
					seen[d] = true
					x.CommonPrefixes = append(x.CommonPrefixes, prefix{q.Get("prefix") + d + "/"})
				}
				continue
			}
			x.Contents = append(x.Contents, content{k, int64(len(f.obj[k]))})
		}
		xml.NewEncoder(w).Encode(x)
	case r.Method == http.MethodGet:
		if f.obj[key] == nil {
			fail(404, "NoSuchKey")
			return
		}
		w.Header().Set("ETag", f.etag(key))
		w.Write(ranged(r, f.obj[key], w))
	case r.Method == http.MethodPost && q.Has("delete"):
		sum := md5.Sum(body)
		if r.Header.Get("Content-MD5") == "" || hex.EncodeToString(sum[:]) == "" {
			fail(400, "InvalidRequest")
			return
		}
		var x struct {
			Objects []struct{ Key string } `xml:"Object"`
		}
		xml.Unmarshal(body, &x)
		for _, o := range x.Objects {
			delete(f.obj, o.Key)
		}
		fmt.Fprint(w, `<DeleteResult></DeleteResult>`)
	case r.Method == http.MethodPost && q.Has("uploads"):
		id := fmt.Sprintf("up%d", len(f.uploads)+1)
		f.uploads[id] = map[int][]byte{}
		fmt.Fprintf(w, `<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, id)
	case r.Method == http.MethodPost && q.Has("uploadId"):
		parts := f.uploads[q.Get("uploadId")]
		var x struct {
			Parts []struct{ PartNumber int } `xml:"Part"`
		}
		xml.Unmarshal(body, &x)
		var all []byte
		for i, p := range x.Parts {
			if p.PartNumber != i+1 || parts[p.PartNumber] == nil {
				fail(400, "InvalidPart")
				return
			}
			all = append(all, parts[p.PartNumber]...)
		}
		delete(f.uploads, q.Get("uploadId"))
		f.set(key, all)
		fmt.Fprint(w, `<CompleteMultipartUploadResult></CompleteMultipartUploadResult>`)
	case r.Method == http.MethodPut && q.Has("partNumber"):
		parts, ok := f.uploads[q.Get("uploadId")]
		if !ok {
			fail(404, "NoSuchUpload")
			return
		}
		n, _ := strconv.Atoi(q.Get("partNumber"))
		if src := r.Header.Get("X-Amz-Copy-Source"); src != "" {
			from, _ := url.PathUnescape(strings.TrimPrefix(src, "/examplebucket/"))
			var a, b int
			fmt.Sscanf(r.Header.Get("X-Amz-Copy-Source-Range"), "bytes=%d-%d", &a, &b)
			parts[n] = append([]byte{}, f.obj[from][a:b+1]...)
			fmt.Fprintf(w, `<CopyPartResult><ETag>"p%d"</ETag></CopyPartResult>`, n)
			return
		}
		parts[n] = body
		w.Header().Set("ETag", fmt.Sprintf(`"p%d"`, n))
	case r.Method == http.MethodPut:
		if m := r.Header.Get("If-Match"); m != "" && (f.obj[key] == nil || m != f.etag(key)) {
			fail(412, "PreconditionFailed")
			return
		}
		if r.Header.Get("If-None-Match") == "*" && f.obj[key] != nil {
			fail(412, "PreconditionFailed")
			return
		}
		if src := r.Header.Get("X-Amz-Copy-Source"); src != "" {
			from, _ := url.PathUnescape(strings.TrimPrefix(src, "/examplebucket/"))
			if f.obj[from] == nil {
				fail(404, "NoSuchKey")
				return
			}
			f.set(key, append([]byte{}, f.obj[from]...))
			fmt.Fprint(w, `<CopyObjectResult></CopyObjectResult>`)
			return
		}
		if int64(len(body)) != r.ContentLength {
			fail(400, "IncompleteBody")
			return
		}
		f.set(key, body)
		w.Header().Set("ETag", f.etag(key))
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		delete(f.uploads, q.Get("uploadId"))
		w.WriteHeader(204)
	case r.Method == http.MethodDelete:
		delete(f.obj, key)
		w.WriteHeader(204)
	default:
		fail(400, "NotImplemented")
	}
}

func sortedKeys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func ranged(r *http.Request, b []byte, w http.ResponseWriter) []byte {
	var a, z int
	if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &a, &z); err == nil {
		if a >= len(b) {
			return nil
		}
		z = min(z, len(b)-1)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, z, len(b)))
		w.WriteHeader(206)
		return b[a : z+1]
	}
	return b
}

func writeSetup(t *testing.T, csp string) (*Store, *writeStore, string) {
	t.Helper()
	pause = time.Millisecond
	f := newWriteStore()
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	bin, dir := fakePW(t, csp)
	return &Store{CLI: testCLI(bin), Base: ts.URL, B: Bucket{URI: "pw://demo/b", CSP: csp, Region: "us-east-1", Store: "examplebucket"}}, f, dir
}

// writes runs every write a bucket library makes against s, and checks
// what the store then holds through s's own reads.
func writes(t *testing.T, s *Store, keys func() []string) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(key string) string {
		t.Helper()
		b, err := s.Read(ctx, key, -1)
		must(err)
		return string(b)
	}
	// A folder is an empty object named with a slash, as ACTIVATE's own
	// file explorer makes one.
	must(s.Mkdir(ctx, "docs/new"))
	if k := keys(); !contains(k, "docs/new/") {
		t.Fatalf("no folder marker: %v", k)
	}
	if !s.Marker(ctx, "docs/new") || s.Marker(ctx, "docs/none") {
		t.Fatalf("Marker: %v %v", s.Marker(ctx, "docs/new"), s.Marker(ctx, "docs/none"))
	}
	must(s.Put(ctx, "docs/a.txt", Bytes([]byte("first")), 5, Cond{Absent: true}))
	if got := read("docs/a.txt"); got != "first" {
		t.Fatalf("read %q", got)
	}
	st, err := s.Stat(ctx, "docs/a.txt")
	must(err)
	if st.Size != 5 {
		t.Fatalf("stat %+v", st)
	}
	must(s.Copy(ctx, "docs/a.txt", "docs/b.txt", 5))
	if got := read("docs/b.txt"); got != "first" {
		t.Fatalf("copy %q", got)
	}
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<16) // 1 MB
	old := putMax
	putMax, putPart = 300<<10, 256<<10
	t.Cleanup(func() { putMax, putPart = old, 16<<20 })
	must(s.Put(ctx, "docs/big.bin", Bytes(big), int64(len(big)), Cond{}))
	if got := read("docs/big.bin"); got != string(big) {
		t.Fatalf("big object: %d bytes back of %d", len(got), len(big))
	}
	// An upload whose parts come out of order.
	u, err := s.StartUpload(ctx, "docs/parts.bin", 256<<10)
	must(err)
	for _, off := range []int64{768 << 10, 0, 512 << 10, 256 << 10} {
		must(u.Part(ctx, off, min(256<<10, int64(len(big))-off), bytes.NewReader(big[off:])))
	}
	must(u.Finish(ctx, int64(len(big))))
	if got := read("docs/parts.bin"); got != string(big) {
		t.Fatalf("parts: %d bytes back", len(got))
	}
	n, err := s.DeleteFolder(ctx, "docs")
	must(err)
	if left := keys(); len(left) != 0 || n < 5 {
		t.Fatalf("deleted %d, left %v", n, left)
	}
	must(s.Delete(ctx, []string{"never/there.txt"}))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestWritesS3(t *testing.T) {
	s, f, _ := writeSetup(t, AWS)
	writes(t, s, f.keys)
	if r, _ := s.Route(); r != Direct {
		t.Fatalf("written through %s", r)
	}
}

func TestWritesGoogle(t *testing.T) {
	s, f, _ := writeSetup(t, Google)
	writes(t, s, f.keys)
}

// A save names the object as it was read: a change since is refused, and so
// is a new object over one made since.
func TestWriteConditions(t *testing.T) {
	for _, csp := range []string{AWS, Google} {
		t.Run(csp, func(t *testing.T) {
			s, f, _ := writeSetup(t, csp)
			ctx := context.Background()
			if err := s.Put(ctx, "n.txt", Bytes([]byte("one")), 3, Cond{Absent: true}); err != nil {
				t.Fatal(err)
			}
			st, err := s.Stat(ctx, "n.txt")
			if err != nil || st.Tag == "" {
				t.Fatalf("%+v %v", st, err)
			}
			f.mu.Lock()
			f.set("n.txt", []byte("someone else"))
			f.mu.Unlock()
			if err := s.Put(ctx, "n.txt", Bytes([]byte("two")), 3, Cond{Match: st.Tag}); !errors.Is(err, ErrChanged) {
				t.Fatalf("a changed object was written over: %v", err)
			}
			if err := s.Put(ctx, "n.txt", Bytes([]byte("two")), 3, Cond{Absent: true}); !errors.Is(err, ErrChanged) {
				t.Fatalf("an object was made over another: %v", err)
			}
			if got := f.get("n.txt"); got != "someone else" {
				t.Fatalf("store holds %q", got)
			}
		})
	}
}

// A grant to read only: the store refuses, the CLI does too, and the write
// is a Refusal that says so.
func TestWriteRefused(t *testing.T) {
	s, f, dir := writeSetup(t, AWS)
	f.readOnly = true
	put(t, dir, "fail-cp", "2026-12-04T10:00:00Z [ERROR] AccessDenied: you have read access to this bucket\n")
	put(t, dir, "fail-rm", "2026-12-04T10:00:00Z [ERROR] AccessDenied: you have read access to this bucket\n")
	ctx := context.Background()
	for name, err := range map[string]error{
		"put":    s.Put(ctx, "x.txt", Bytes([]byte("x")), 1, Cond{}),
		"mkdir":  s.Mkdir(ctx, "d"),
		"delete": s.Delete(ctx, []string{"x.txt"}),
	} {
		var re *Refusal
		if !errors.As(err, &re) || !strings.Contains(re.Message, "AccessDenied") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.keys()) != 0 {
		t.Fatal(f.keys())
	}
}

// Where the store cannot be written directly (an Azure container), every
// write goes through pw buckets cp and rm, with --context, and leaves no
// file here.
func TestWritesThroughTheCLI(t *testing.T) {
	s, _, dir := writeSetup(t, Azure)
	got := filepath.Join(dir, "got")
	os.MkdirAll(got, 0o700)
	script, _ := os.ReadFile(filepath.Join(dir, "pw"))
	extra := `cp) for a; do case "$a" in -*) ;; *) src=$dst; dst=$a;; esac; done
  case "$dst" in pw://*) cat "$src" > "` + got + `/$(echo "${dst#pw://demo/b/}" | tr / ,)";; *) cp "` + got + `/$(echo "${src#pw://demo/b/}" | tr / ,)" "$dst";; esac;;
rm) for a; do last=$a; done; echo "$last" >> "$D/removed";;
esac
`
	os.WriteFile(filepath.Join(dir, "pw"), []byte(strings.Replace(string(script), "esac\n", extra, 1)), 0o755)
	ctx := context.Background()
	if err := s.Put(ctx, "d/a.txt", Bytes([]byte("via pw")), 6, Cond{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(got, "d,a.txt")); string(b) != "via pw" {
		t.Fatalf("cp wrote %q", b)
	}
	if err := s.Copy(ctx, "d/a.txt", "d/b.txt", 6); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(got, "d,b.txt")); string(b) != "via pw" {
		t.Fatalf("copy wrote %q", b)
	}
	if err := s.Mkdir(ctx, "e"); err == nil || !strings.Contains(err.Error(), "pw CLI") {
		t.Fatalf("an empty folder through the CLI: %v", err)
	}
	if err := s.Delete(ctx, []string{"d/a.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteFolder(ctx, "d"); err != nil {
		t.Fatal(err)
	}
	runs, _ := os.ReadFile(filepath.Join(dir, "runs"))
	for _, l := range strings.Split(strings.TrimSpace(string(runs)), "\n") {
		if !strings.HasPrefix(l, "--context studio ") {
			t.Errorf("run without --context: %s", l)
		}
	}
	if !strings.Contains(string(runs), "rm -rf -- pw://demo/b/d/") || !strings.Contains(string(runs), "rm -f -- pw://demo/b/d/a.txt") {
		t.Errorf("runs: %s", runs)
	}
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), "studio-bucket-write-*"))
	for _, l := range left {
		if st, err := os.Stat(l); err == nil && time.Since(st.ModTime()) < time.Minute {
			t.Errorf("left behind: %s", l)
		}
	}
}

// The same writes against rclone's S3 server, where STUDIO_TEST_RCLONE
// names an rclone: a store this package does not answer for itself.
func TestWritesRcloneS3(t *testing.T) {
	bin := os.Getenv("STUDIO_TEST_RCLONE")
	if bin == "" {
		t.Skip("STUDIO_TEST_RCLONE names no rclone")
	}
	pause = time.Millisecond
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "examplebucket"), 0o755)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(bin, "serve", "s3", "--addr", addr, "--auth-key", "AKIAEXAMPLE,a secret", "--config", "/dev/null", root)
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	pw, _ := fakePW(t, AWS)
	s := &Store{CLI: testCLI(pw), Base: "http://" + addr, B: Bucket{URI: "pw://demo/b", CSP: AWS, Region: "us-east-1", Store: "examplebucket"}}
	keys := func() []string {
		var out []string
		if err := s.Walk(context.Background(), "", func(e Entry) error {
			k := e.Path
			if e.IsDir {
				k += "/"
			}
			out = append(out, k)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// rclone lists a folder made of a marker as the folder; only
		// objects count as left.
		var objs []string
		for _, k := range out {
			if !strings.HasSuffix(k, "/") {
				objs = append(objs, k)
			}
		}
		if len(objs) == 0 && len(out) > 0 && !contains(out, "docs/new/") {
			return nil
		}
		return out
	}
	writes(t, s, keys)
	if r, why := s.Route(); r != Direct {
		t.Fatalf("written through %s: %v", r, why)
	}
}
