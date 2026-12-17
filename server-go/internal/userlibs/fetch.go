package userlibs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/netx"
)

// fetch_embed.py's download step in Go: a pinned file of embed_deps.json
// into the Studio's cache (INDEX_BASE/embed-wheels), under the name the
// script gives it, checked against its SHA-256, so the cache is what the
// script would have left: the same files under the same names and
// nothing else. The Studio fetches what it sends a build on another
// system (embed.go) this way.

// fetchIdle is how long a download may go without a byte, as the script's
// urlopen(timeout=120) allows each connection and read.
var fetchIdle = 120 * time.Second

// fetchConnect is how long reaching a download's host may take, and then its
// TLS and its first answer. The script waits 120 seconds for each, but a
// build on another system waits for this, its library not yet there to use,
// and a network that drops what it does not allow answers nothing.
const fetchConnect = 20 * time.Second

// fetchTotal bounds the whole of one sending's downloads.
const fetchTotal = 15 * time.Minute

var fetchClient = newFetchClient(fetchConnect)

func newFetchClient(connect time.Duration) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 netx.TransportProxy,
			DialContext:           (&net.Dialer{Timeout: connect}).DialContext,
			TLSHandshakeTimeout:   connect,
			ResponseHeaderTimeout: connect,
			// The script asks for the bytes as they are stored.
			DisableCompression: true,
			ForceAttemptHTTP2:  true,
		},
	}
}

// downloadError is a download that did not come. Its text is the script's
// exit message, which the Studio logs; plain is one line for a card.
type downloadError struct{ url, why string }

func (e *downloadError) Error() string {
	return fmt.Sprintf("could not download %s: %s. Without network, search by meaning keeps using the older model.", e.url, e.why)
}

func (e *downloadError) plain() string {
	host := e.url
	if u, err := url.Parse(e.url); err == nil && u.Host != "" {
		host = u.Host
	}
	return "the Studio could not download it from " + host
}

// fetchMu keeps two sendings from writing the same .part file at once.
var fetchMu sync.Mutex

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// idleReader cancels its request when no byte has come for fetchIdle.
type idleReader struct {
	r     io.Reader
	timer *time.Timer
}

func (i *idleReader) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	if n > 0 {
		i.timer.Reset(fetchIdle)
	}
	return n, err
}

// fetchPinned is fetch(): a pinned download, from the cache when it is
// already there and intact. Its errors are the script's exit messages.
func fetchPinned(ctx context.Context, p *jsonv.Object, cache string) error {
	from, want := jsonv.String(get(p, "url")), jsonv.String(get(p, "sha256"))
	if err := os.MkdirAll(cache, 0o777); err != nil {
		return err
	}
	dest := filepath.Join(cache, cacheName(p))
	if st, err := os.Stat(dest); err == nil && !st.IsDir() {
		if got, err := fileSHA256(dest); err == nil && got == want {
			return nil
		}
	}
	part := dest + ".part"
	couldNot := func(why string) error {
		os.Remove(part)
		return &downloadError{from, why}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(fetchIdle, cancel)
	defer idle.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return couldNot(err.Error())
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := fetchClient.Do(req)
	if err != nil {
		return couldNot(err.Error())
	}
	defer res.Body.Close()
	// urlopen answers only a 2xx, after redirects.
	if res.StatusCode < 200 || res.StatusCode > 299 {
		reason := strings.TrimPrefix(res.Status, strconv.Itoa(res.StatusCode)+" ")
		return couldNot(fmt.Sprintf("HTTP Error %d: %s", res.StatusCode, reason))
	}
	f, err := os.Create(part)
	if err != nil {
		return couldNot(err.Error())
	}
	_, err = io.Copy(f, &idleReader{r: res.Body, timer: idle})
	// A body cut short is taken as it came, as the script's read does: its
	// digest then fails the pin below.
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if ctx.Err() != nil {
			return couldNot("timed out")
		}
		return couldNot(err.Error())
	}
	got, err := fileSHA256(part)
	if err != nil {
		return couldNot(err.Error())
	}
	if got != want {
		os.Remove(part)
		return fmt.Errorf("%s has SHA-256 %s, not the pinned %s; nothing was installed.", from, got, want)
	}
	return os.Rename(part, dest)
}

// fetchAll fetches files in order, stopping at the first that fails.
func fetchAll(ctx context.Context, files []*jsonv.Object, cache string) error {
	for _, p := range files {
		if err := fetchPinned(ctx, p, cache); err != nil {
			return err
		}
	}
	return nil
}
