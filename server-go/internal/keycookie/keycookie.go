// Package keycookie reads and writes the browser-held personal model keys
// of server/src/credentials.ts: the key, its provider URL and endpoint
// options, sealed with the server secret (INDEX_BASE/.credentials-secret,
// AES-256-GCM, "v1:<iv>:<tag>:<data>" in base64) together with the
// subject it belongs to, and split across numbered cookies (ade_mk0,
// ade_mk1, ...; ade_mkp0... is the CHIPS-partitioned twin). The format is
// Node's byte for byte, so a cookie either server sealed opens on the
// other; keys are never logged.
//
// A person may keep two: their ACTIVATE key and their own model endpoint.
// ade_mk holds the ACTIVATE key, or the endpoint when they have no key
// (as every earlier build wrote it, and still reads it). When it holds the
// key, ade_me (and its twin ade_mep) holds the endpoint, sealed the same
// way for the same subject. What a value is comes from inside the seal (a
// base URL makes it an endpoint), never from the cookie's name.
package keycookie

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

const (
	// Cookie and CookieP are the cookie names; either one is enough.
	Cookie  = "ade_mk"
	CookieP = "ade_mkp"
	// EndpointCookie and EndpointCookieP hold a person's endpoint beside
	// the ACTIVATE key in Cookie.
	EndpointCookie  = "ade_me"
	EndpointCookieP = "ade_mep"
	chunk           = 3800
)

// Key is what a cookie carries.
type Key struct {
	Sub     string          `json:"s"`
	Key     string          `json:"k"`
	BaseURL *string         `json:"u"`
	Options json.RawMessage `json:"o,omitempty"`
}

// Sealer holds the server secret.
type Sealer struct {
	file string
	mu   sync.Mutex
	key  []byte
	told string
}

// Log is where a secret that could not be read is said (the app sets it).
var Log func(string)

// refuse is the error of a secret not read, said once. Call with mu.
func (s *Sealer) refuse(why string) error {
	if why != s.told && Log != nil {
		Log(s.file + " could not be read: " + why + ". It is not replaced, since the keys sealed with it would be lost; nothing is sealed or opened until it can be read")
	}
	s.told = why
	// On the Notices page for administrators, looked at again with the
	// next try (secret).
	unread.Show(s.file, []unread.Held{{File: s.file, Why: why, Title: ".credentials-secret could not be read",
		Admin: s.file + " could not be read (" + why + "). It is not replaced, since every key sealed with it would be lost: until it can be read, no saved key is opened and none is saved. Make it readable by the Studio's account, or put the secret back; it is read again at the next try. Removing the file makes a new secret, and the keys saved before then have to be entered again.",
		Again: func() { s.secret() }}})
	return apierr.New(http.StatusConflict, "%s", unread.Refusal(".credentials-secret", why))
}

// New is the sealer for indexBase's secret, made on first use as Node
// makes it.
func New(indexBase string) *Sealer {
	return &Sealer{file: filepath.Join(indexBase, ".credentials-secret")}
}

func (s *Sealer) secret() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return s.key, nil
	}
	// Made only where there is none: a secret that cannot be read, or is
	// not one (empty too), is never replaced, since every key sealed with it would be
	// lost; it is read again at the next try.
	b, err := os.ReadFile(s.file)
	switch {
	case err == nil && len(b) == 32:
		s.key = b
		s.readAgain()
		return b, nil
	case err == nil && len(b) == 0:
		// Empty is as damaged: kept, since keys may have been sealed with
		// what it held.
		return nil, s.refuse("it is empty")
	case err == nil:
		return nil, s.refuse(fmt.Sprintf("it holds %d bytes, not a secret of 32", len(b)))
	case !errors.Is(err, fs.ErrNotExist):
		return nil, s.refuse(unread.Why(err))
	}
	fresh := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, fresh); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return nil, err
	}
	made, err := s.place(fresh)
	if err != nil {
		return nil, err
	}
	if !made {
		// Another process made one meanwhile: that one is the secret.
		b, err := os.ReadFile(s.file)
		if err != nil || len(b) != 32 {
			why := "it is empty"
			switch {
			case err != nil:
				why = unread.Why(err)
			case len(b) != 0:
				why = fmt.Sprintf("it holds %d bytes, not a secret of 32", len(b))
			}
			return nil, s.refuse(why)
		}
		s.key = b
		s.readAgain()
		return b, nil
	}
	s.key = fresh
	s.readAgain()
	return fresh, nil
}

// Link puts a file in place, never over one there (os.Link, which tests
// replace).
var Link = os.Link

// place puts a new secret in place whole: written to a file beside it,
// synced, and linked into place, so no one, a second process included,
// ever finds it there empty, even after a kill or a power cut. Never over
// one that is there: made false where one is (another process made it).
// Where the folder takes no links, the file is made in place as before.
func (s *Sealer) place(fresh []byte) (made bool, err error) {
	tmp, err := os.CreateTemp(filepath.Dir(s.file), filepath.Base(s.file)+".*.tmp")
	if err != nil {
		return s.makeInPlace(fresh)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return false, err
	}
	if _, err := tmp.Write(fresh); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	err = Link(tmp.Name(), s.file)
	switch {
	case err == nil:
		syncDir(filepath.Dir(s.file))
		return true, nil
	case errors.Is(err, fs.ErrExist):
		return false, nil
	}
	// No links here (a file system without them): made in place.
	return s.makeInPlace(fresh)
}

// makeInPlace makes the secret where it goes, never over one another
// process made meanwhile (O_EXCL).
func (s *Sealer) makeInPlace(fresh []byte) (bool, error) {
	f, err := os.OpenFile(s.file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := f.Write(fresh); err != nil {
		f.Close()
		os.Remove(s.file)
		return false, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}

// syncDir makes a link just made in dir last, where it can.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// readAgain takes the secret off the Notices page once it reads, or is
// made where there was none. Call with mu.
func (s *Sealer) readAgain() {
	if s.told != "" {
		s.told = ""
		unread.Show(s.file, nil)
	}
}

// Encrypt is credentials.ts's encrypt.
func (s *Sealer) Encrypt(plain []byte) (string, error) {
	key, err := s.secret()
	if err != nil {
		return "", err
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	iv := make([]byte, 12)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, iv, plain, nil)
	data, tag := sealed[:len(sealed)-16], sealed[len(sealed)-16:]
	e := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("v1:%s:%s:%s", e(iv), e(tag), e(data)), nil
}

// Sum is a keyed sum of data for purpose (HMAC-SHA256 with a key made
// from the server secret for that purpose alone): the same after a
// restart, and made by nothing without the secret.
func (s *Sealer) Sum(purpose string, data []byte) ([]byte, error) {
	key, err := s.secret()
	if err != nil {
		return nil, err
	}
	k := hmac.New(sha256.New, key)
	k.Write([]byte("activate-studio sum: " + purpose))
	h := hmac.New(sha256.New, k.Sum(nil))
	h.Write(data)
	return h.Sum(nil), nil
}

// Decrypt is credentials.ts's decrypt.
func (s *Sealer) Decrypt(blob string) ([]byte, error) {
	parts := strings.Split(blob, ":")
	if len(parts) != 4 || parts[0] != "v1" {
		return nil, errors.New("not a sealed value")
	}
	d := base64.StdEncoding.DecodeString
	iv, err1 := d(parts[1])
	tag, err2 := d(parts[2])
	data, err3 := d(parts[3])
	if err1 != nil || err2 != nil || err3 != nil || len(iv) != 12 || len(tag) != 16 {
		return nil, errors.New("not a sealed value")
	}
	key, err := s.secret()
	if err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	return gcm.Open(nil, iv, append(data, tag...), nil)
}

// Seal is sealKeyCookie: the cookie values, in order, for k.
func (s *Sealer) Seal(k Key) ([]string, error) {
	plain, err := json.Marshal(k)
	if err != nil {
		return nil, err
	}
	blob, err := s.Encrypt(plain)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := 0; i < len(blob); i += chunk {
		out = append(out, blob[i:min(i+chunk, len(blob))])
	}
	return out, nil
}

func parse(header string) map[string]string {
	jar := map[string]string{}
	for _, part := range strings.Split(header, ";") {
		if eq := strings.Index(part, "="); eq > 0 {
			jar[strings.TrimSpace(part[:eq])] = strings.TrimSpace(part[eq+1:])
		}
	}
	return jar
}

// FromCookies is hydrateFromCookie's reading: the key sealed for sub in
// either cookie, or false. A cookie sealed for another subject, or from
// an older build without one, is refused. It is what every earlier build
// reads.
func (s *Sealer) FromCookies(sub, header string) (Key, bool) {
	return s.fromNames(sub, header, Cookie, CookieP)
}

// IsEndpoint says whether k is an endpoint (it has a base URL) rather
// than an ACTIVATE key.
func (k Key) IsEndpoint() bool { return k.BaseURL != nil && strings.TrimSpace(*k.BaseURL) != "" }

// Both is what a person's cookies carry for sub: their ACTIVATE key and
// their endpoint, each nil when absent. ade_mk is read as every earlier
// build reads it; ade_me counts only beside an ACTIVATE key in ade_mk,
// and only when it holds an endpoint.
func (s *Sealer) Both(sub, header string) (key, endpoint *Key) {
	k, ok := s.FromCookies(sub, header)
	if !ok {
		return nil, nil
	}
	if k.IsEndpoint() {
		return nil, &k
	}
	if e, ok := s.fromNames(sub, header, EndpointCookie, EndpointCookieP); ok && e.IsEndpoint() {
		return &k, &e
	}
	return &k, nil
}

func (s *Sealer) fromNames(sub, header string, names ...string) (Key, bool) {
	if sub == "" || header == "" {
		return Key{}, false
	}
	jar := parse(header)
	assemble := func(name string) string {
		var b strings.Builder
		for i := 0; ; i++ {
			c, ok := jar[fmt.Sprintf("%s%d", name, i)]
			if !ok || c == "" {
				break
			}
			b.WriteString(c)
		}
		return b.String()
	}
	for _, name := range names {
		blob := assemble(name)
		if blob == "" {
			continue
		}
		plain, err := s.Decrypt(blob)
		if err != nil {
			continue // sealed under a rotated secret: try the other
		}
		var k Key
		if json.Unmarshal(plain, &k) != nil || k.Sub != sub || strings.TrimSpace(k.Key) == "" {
			continue
		}
		return k, true
	}
	return Key{}, false
}
