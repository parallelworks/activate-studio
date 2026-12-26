package pikoinstall

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// MaxBinary is the largest pw file a manifest may list.
const MaxBinary = 512 << 20

// DefaultPlatform is where pw comes from for a Studio that uses no
// platform.
const DefaultPlatform = "activate.parallel.works"

// Source is where a release comes from: the platform's CLI folder, as
// install.sh's BASE_URL. Behind it so that another source (piko's own
// releases) can come later.
type Source struct {
	// Base is https://<platform>/cli.
	Base   string
	Client *http.Client
}

// PlatformSource is the CLI folder of the platform at host, over https only.
// A redirect is followed only to the same host over https.
func PlatformSource(host string) (*Source, error) {
	u, err := url.Parse("https://" + strings.TrimSuffix(host, "/") + "/cli")
	if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(host, "/?#@") {
		return nil, fmt.Errorf("%q is not a platform address", host)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	// The file is asked for compressed and unpacked here, so that what goes
	// over the wire is what the progress counts.
	t.DisableCompression = true
	c := &http.Client{Transport: t, Timeout: 0, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" || req.URL.Host != u.Host {
			return fmt.Errorf("the platform sent the download to %s, which is not %s", req.URL.Host, u.Host)
		}
		return nil
	}}
	return &Source{Base: u.String(), Client: c}, nil
}

// Manifest fetches and verifies the release manifest.
func (s *Source) Manifest(ctx context.Context) (*Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Base+"/manifest.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, plainNetError(s.host(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the platform answered %s for its CLI manifest", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxManifest+1))
	if err != nil {
		return nil, fmt.Errorf("the platform's CLI manifest did not arrive whole: %w", err)
	}
	return Verify(raw, TrustedKeys())
}

// WireSize is how many bytes the file name takes over the wire, compressed
// where the platform compresses it, or 0 where it does not say.
func (s *Source) WireSize(ctx context.Context, name string) int64 {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.Base+"/"+name, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := s.Client.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength <= 0 {
		return 0
	}
	return resp.ContentLength
}

// Unreachable is the platform not reached at all: its name not found, no
// answer at it, or none in time. It says so with the host it tried, and
// the way out; Err is what the network said, for Details.
type Unreachable struct {
	Host string
	Err  error
}

func (u *Unreachable) Error() string {
	return u.Host + " could not be reached. Check the connection."
}

func (u *Unreachable) Unwrap() error { return u.Err }

// withoutCredentials is text (an error as Go gives it) with any name and
// password in an address taken out: a proxy address with them, such as a
// malformed HTTPS_PROXY that Go quotes whole, says "user:pass@" no more.
func withoutCredentials(text string) string {
	text = schemeUser.ReplaceAllString(text, "$1")
	return quotedUser.ReplaceAllString(text, "$1")
}

var (
	// scheme://name:password@ (or scheme://name@)
	schemeUser = regexp.MustCompile(`(://)[^\s"'/@]*@`)
	// "name:password@host…, an address written without its scheme
	quotedUser = regexp.MustCompile(`(["'\s])[^\s"'/@:]+:[^\s"'/@]*@`)
)

// host is the platform's name, as the Studio dials it.
func (s *Source) host() string {
	if u, err := url.Parse(s.Base); err == nil && u.Host != "" {
		return u.Host
	}
	return s.Base
}

// plainNetError says in a sentence why the platform at host could not be
// read.
func plainNetError(host string, err error) error {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostErr x509.HostnameError
	var redirect *url.Error
	switch {
	case errors.As(err, &unknown) || errors.As(err, &invalid) || errors.As(err, &hostErr):
		return errors.New("its certificate is not one this computer trusts. A network that inspects HTTPS needs its certificate given to the Studio (Help, Networks that inspect HTTPS, and proxies)")
	case errors.As(err, &redirect) && strings.Contains(redirect.Err.Error(), "which is not"):
		return redirect.Err
	}
	return &Unreachable{Host: host, Err: err}
}

// Progress is what an install has done.
type Progress struct {
	Phase string `json:"phase"`
	Done  int64  `json:"done,omitempty"`
	Total int64  `json:"total,omitempty"`
	Error string `json:"error,omitempty"`
	// Step is the phase a failed install failed in.
	Step string `json:"step,omitempty"`
	// Clean: a failed install left nothing behind.
	Clean bool `json:"clean,omitempty"`
	// Same: the failed step meets the same again however often it is tried
	// (no folder with room for piko's socket), so the dialog offers no Try
	// again.
	Same bool `json:"same,omitempty"`
	// Version is the release being installed, which may be newer than the
	// one the dialog showed.
	Version string `json:"version,omitempty"`
	// Notes say what did not happen as asked, each by its phase: a PATH
	// line not added, or a piko link not made beside pw.
	Notes []Note `json:"notes,omitempty"`
	// LoginFile is the start file a login bash reads (~/.profile and the
	// like) where, with the line in ~/.bashrc, a login shell still does not
	// find the folder: the line belongs there too.
	LoginFile string `json:"loginFile,omitempty"`
	// Model is the model the open chat answers on once piko has the
	// Studio's endpoint (HandedModel): the dialog's Done puts it there.
	Model string `json:"model,omitempty"`
	// Accounts: the install gave piko the Studio's endpoint and piko's
	// list gives none of its models (its key refused, say); the way out is
	// the endpoint's settings, in Settings, Accounts, and not Try again.
	Accounts bool `json:"accounts,omitempty"`
}

// Note is one thing an install did not do, and why.
type Note struct {
	Phase string `json:"phase"`
	Text  string `json:"text"`
}

// StallAfter ends a download that receives nothing for this long.
var StallAfter = 60 * time.Second

// Install phases, as the dialog lists them.
const (
	PhaseDownload = "download"
	PhaseVerify   = "verify"
	PhaseInstall  = "install"
	PhasePath     = "path"
	// PhaseEndpoint gives piko the Studio's endpoint, and PhaseStart starts
	// the daemon that answers chats on it (where Install and use was asked).
	PhaseEndpoint = "endpoint"
	PhaseStart    = "start"
	PhaseDone     = "done"
	PhaseFailed   = "failed"
)

// Installed is where an install put pw and piko.
type Installed struct {
	PW      string `json:"pw"`
	Piko    string `json:"piko,omitempty"`
	Version string `json:"version"`
	// PikoNote says why there is no piko link beside pw, where there is none.
	PikoNote string `json:"pikoNote,omitempty"`
}

// ErrPresent is a pw already where the Studio would put one: it is used as
// it is and never replaced.
var ErrPresent = errors.New("a pw is already there")

// Install downloads this computer's pw from s into dir, checks it against
// the verified manifest m, and moves it into place as dir/pw with a piko
// link beside it by install.sh's rule. Nothing is left in dir when it
// fails. report is told each step.
func Install(ctx context.Context, s *Source, m *Manifest, dir string, report func(Progress)) (*Installed, error) {
	name := BinaryName(runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		return nil, errors.New("installing piko on Windows comes after the Preview")
	}
	b, err := m.For(name)
	if err != nil {
		return nil, err
	}
	dest := filepath.Join(dir, "pw")
	if _, err := os.Lstat(dest); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrPresent, dest)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("could not make %s: %w", dir, err)
	}
	sweepDownloads(dir)
	tmp, err := os.CreateTemp(dir, ".pw.download-*")
	if err != nil {
		return nil, fmt.Errorf("could not write in %s: %w", dir, err)
	}
	kept := false
	defer func() {
		if !kept {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err := download(ctx, s, name, b, tmp, report); err != nil {
		return nil, err
	}
	report(Progress{Phase: PhaseInstall})
	if ctx.Err() != nil {
		return nil, errors.New("the install was stopped")
	}
	if err := tmp.Chmod(0o755); err != nil {
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("could not finish writing pw: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("could not finish writing pw: %w", err)
	}
	// Link, not rename: a pw that appeared meanwhile is never replaced.
	if err := os.Link(tmp.Name(), dest); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("%w: %s", ErrPresent, dest)
		}
		if err := renameNoReplace(tmp.Name(), dest); err != nil {
			return nil, err
		}
	}
	os.Remove(tmp.Name())
	kept = true
	in := &Installed{PW: dest, Version: m.ReleaseVersion}
	in.Piko, in.PikoNote = linkPiko(dir)
	return in, nil
}

// renameNoReplace moves from to to where nothing is at to, for a folder
// that takes no hard links.
func renameNoReplace(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%w: %s", ErrPresent, to)
	}
	return os.Rename(from, to)
}

// download writes name into f, counting what crosses the wire, and checks
// it against b. A file that does not match is never kept.
func download(ctx context.Context, s *Source, name string, b Binary, f *os.File, report func(Progress)) error {
	// No byte for StallAfter ends it, as Cancel does.
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	stalled := errors.New("the download stalled: nothing arrived for a minute")
	watch := time.AfterFunc(StallAfter, func() { stop(stalled) })
	defer watch.Stop()
	// ended is why the download was ended here, nil where it was not. It is
	// asked of an answer too: one that came as the connection closed is
	// empty or cut, and says nothing of the platform or the file.
	ended := func() error {
		if errors.Is(context.Cause(ctx), stalled) {
			return stalled
		}
		if ctx.Err() != nil {
			return errors.New("the install was stopped")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Base+"/"+name, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := s.Client.Do(req)
	if err != nil {
		if e := ended(); e != nil {
			return e
		}
		return fmt.Errorf("the download did not start: %w", plainNetError(s.host(), err))
	}
	defer resp.Body.Close()
	if e := ended(); e != nil {
		return e
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the platform answered %s for %s", resp.Status, name)
	}
	total := resp.ContentLength
	gz := strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip")
	if total <= 0 && !gz {
		total = b.Size
	}
	wire := &counter{r: resp.Body, every: 1 << 20, seen: func() { watch.Reset(StallAfter) }, report: func(n int64) { report(Progress{Phase: PhaseDownload, Done: n, Total: total}) }}
	report(Progress{Phase: PhaseDownload, Total: total})
	var body io.Reader = wire
	if gz {
		z, err := gzip.NewReader(wire)
		if e := ended(); e != nil {
			return e
		}
		if err != nil {
			return fmt.Errorf("the download is not what the platform said it was: %w", err)
		}
		defer z.Close()
		body = z
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, b.Size+1))
	if e := ended(); e != nil {
		return e
	}
	if err != nil {
		return fmt.Errorf("the download stopped half way: %w", err)
	}
	report(Progress{Phase: PhaseVerify})
	if n != b.Size {
		return fmt.Errorf("%s is %d bytes, and the signed manifest lists %d: it was not kept", name, n, b.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != b.SHA256 {
		return fmt.Errorf("%s does not match the digest in the signed manifest: it was not kept", name)
	}
	return nil
}

type counter struct {
	r      io.Reader
	n      int64
	last   int64
	every  int64
	seen   func()
	report func(int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 && c.seen != nil {
		c.seen()
	}
	c.n += int64(n)
	if c.n-c.last >= c.every || (err == io.EOF && c.n != c.last) {
		c.last = c.n
		c.report(c.n)
	}
	return n, err
}

// sameFile: a and b, links followed, are one file.
func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}

// otherPikoFirst is another program called piko that comes before dir's in
// pathEnv, as install.sh notes it ("<it> runs first as piko"): "" where
// dir comes first or there is none.
func otherPikoFirst(pathEnv, dir string) string {
	for _, d := range filepath.SplitList(pathEnv) {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		if filepath.Clean(d) == filepath.Clean(dir) {
			return ""
		}
		p := filepath.Join(d, "piko")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 && !sameFile(p, filepath.Join(dir, "pw")) {
			return p
		}
	}
	return ""
}

// sweepDownloads takes away downloads of ours a Studio stopped in, more
// than a day old.
func sweepDownloads(dir string) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range es {
		if !strings.HasPrefix(e.Name(), ".pw.download-") || !e.Type().IsRegular() {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// linkPiko adds dir/piko -> pw where nothing is there or a link that leads
// to pw is, as install.sh does (its -ef); another program called piko is
// left as it is.
func linkPiko(dir string) (string, string) {
	piko := filepath.Join(dir, "piko")
	if fi, err := os.Lstat(piko); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 && sameFile(piko, filepath.Join(dir, "pw")) {
			return piko, ""
		}
		return "", fmt.Sprintf("%s is another program, so it was left as it is; piko runs as `pw piko`.", piko)
	}
	if err := os.Symlink("pw", piko); err != nil {
		return "", fmt.Sprintf("Could not add %s; piko runs as `pw piko`.", piko)
	}
	return piko, ""
}
