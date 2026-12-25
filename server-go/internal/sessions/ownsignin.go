package sessions

import (
	"bytes"
	"io"
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// ownSignInTransport is how a desktop's socket and logs reach the platform
// for r, with key. ACTIVATE refuses a desktop on the person's workspace to
// a credential a cluster's agent holds for them (requires_own_sign_in);
// the request is then sent once more, at once, with the pw CLI's sign-in
// where that is the same user and organization (platform.OwnSignIn). A
// request that is still refused carries what to say to refusedForOwnSignIn.
// Neither request has a body, so the second is the first's copy.
func (s *Routes) ownSignInTransport(r *http.Request, key string) http.RoundTripper {
	return &ownSignInTrip{s: s, r: r, key: key, base: s.desktopTransport()}
}

type ownSignInTrip struct {
	s    *Routes
	r    *http.Request
	key  string
	base http.RoundTripper
}

// ownSignInSaid is the header a still-refused answer carries its message
// in, from the transport to refusedForOwnSignIn; it never leaves the
// Studio, since neither passes a refused answer's headers on, and one an
// answer comes with is deleted before anything reads it.
const ownSignInSaid = "X-Studio-Own-Sign-In"

func (t *ownSignInTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.trip(req)
	if err != nil || !refused(res) {
		return res, err
	}
	v, verr := t.s.viewer(t.r)
	if verr != nil {
		v = nil
	}
	alt, message := t.s.p.OwnSignIn(req.Context(), v, t.key, platform.Account(t.s.p.Origin()))
	if alt != "" && req.Body == nil {
		again := req.Clone(req.Context())
		again.Header.Set("Authorization", "Bearer "+alt)
		if res2, err := t.trip(again); err == nil {
			if !refused(res2) {
				res.Body.Close()
				return res2, nil
			}
			res2.Body.Close()
		}
	}
	res.Header.Set(ownSignInSaid, message)
	return res, nil
}

// trip is the base transport's answer without ownSignInSaid: the
// platform, or a desktop's own server behind it, could send that header,
// and only this transport says what it carries.
func (t *ownSignInTrip) trip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if res != nil {
		res.Header.Del(ownSignInSaid)
	}
	return res, err
}

// refused is whether res is ACTIVATE's requires_own_sign_in. It reads at
// most 16 KB of a 403's body and puts it back.
func refused(res *http.Response) bool {
	if res.StatusCode != http.StatusForbidden {
		return false
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 16<<10))
	res.Body.Close()
	res.Body = io.NopCloser(bytes.NewReader(b))
	return platform.NeedsOwnSignIn(res.StatusCode, b)
}

// refusedForOwnSignIn is the relay's error for a desktop the platform
// refused with requires_own_sign_in to every credential it was sent with;
// nil for any other answer.
func refusedForOwnSignIn(res *http.Response) error {
	if said := res.Header.Get(ownSignInSaid); res.StatusCode == http.StatusForbidden && said != "" {
		return &upstreamError{http.StatusForbidden, said}
	}
	return nil
}
