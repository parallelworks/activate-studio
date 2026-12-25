package sessions

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// ErrOwnSignIn is List's answer where the platform refused the key with
// requires_own_sign_in: it acts for the person (a workspace's, an existing
// cluster agent's) and may not do this. A caller that cannot ask again
// with another credential says it as it is.
var ErrOwnSignIn = platform.KbError(http.StatusForbidden, "Do this in ACTIVATE in your browser, signed in yourself: the credential the Studio used acts for you, and ACTIVATE does not let it do this.")

// actsForFor is how long a key a desktop was refused for is passed over
// for the pw CLI's own sign-in.
const actsForFor = time.Hour

// listOwn is List with key, and where the platform answers that key
// needs the person's own sign-in, or a desktop was refused for it so, with
// the pw CLI's own sign-in on a Studio one person uses
// (platform.OwnSignInKey). It gives the key the list was read with.
func (s *Routes) listOwn(r *http.Request, key string) ([]*SessionRow, string, error) {
	if s.refusedBefore(key) {
		if v, err := s.viewer(r); err == nil {
			if alt := s.p.OwnSignInKey(v, key); alt != "" {
				key = alt
			}
		}
	}
	rows, err := List(r.Context(), s.p, key)
	if !errors.Is(err, ErrOwnSignIn) {
		return rows, key, err
	}
	v, verr := s.viewer(r)
	if verr != nil {
		return nil, key, verr
	}
	if alt := s.p.OwnSignInKey(v, key); alt != "" {
		if rows, err = List(r.Context(), s.p, alt); !errors.Is(err, ErrOwnSignIn) {
			return rows, alt, err
		}
	}
	return nil, key, platform.KbError(http.StatusForbidden, s.p.OwnSignInMessage(v, true))
}

// refusedForOwnSignIn is the relay's error for a desktop the platform
// refused key for with requires_own_sign_in, which it notes so the next
// open asks with the person's own sign-in; nil for any other answer.
func (s *Routes) refusedForOwnSignIn(r *http.Request, key string, res *http.Response) error {
	if res.StatusCode != http.StatusForbidden {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	if !platform.NeedsOwnSignIn(res.StatusCode, b) {
		return nil
	}
	s.noteRefused(key)
	v, _ := s.viewer(r)
	return &upstreamError{http.StatusForbidden, s.p.OwnSignInMessage(v, true)}
}

func keyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *Routes) noteRefused(key string) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, at := range s.actsFor {
		if now.Sub(at) > actsForFor {
			delete(s.actsFor, k)
		}
	}
	if s.actsFor == nil {
		s.actsFor = map[string]time.Time{}
	}
	s.actsFor[keyHash(key)] = now
}

func (s *Routes) refusedBefore(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.actsFor[keyHash(key)]
	return ok && time.Since(at) <= actsForFor
}
