package platform

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// SameOrigin is whether the address addr is at origin: both parse as http
// or https addresses with a host, neither has a user part, and their
// schemes, host names (lower case, without a trailing dot) and ports (the
// scheme's own where none is given) are the same. An empty or unparsable
// origin matches nothing. It is the one test for whether a key of the
// platform goes to an address: no prefix of a string is.
func SameOrigin(addr, origin string) bool {
	a, ok := originOf(addr)
	if !ok {
		return false
	}
	o, ok := originOf(origin)
	return ok && a == o
}

type originParts struct{ scheme, host, port string }

func originOf(raw string) (originParts, bool) {
	if strings.TrimSpace(raw) == "" {
		return originParts{}, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return originParts{}, false
	}
	o := originParts{scheme: strings.ToLower(u.Scheme), host: strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), port: u.Port()}
	if o.host == "" {
		return originParts{}, false
	}
	switch o.scheme {
	case "https":
		if o.port == "" {
			o.port = "443"
		}
	case "http":
		if o.port == "" {
			o.port = "80"
		}
	default:
		return originParts{}, false
	}
	return o, true
}

// KeyOnlyTo is an http.Client's CheckRedirect that takes the Authorization
// header off each redirect to an address not at origin (SameOrigin), and
// stops after 10 redirects as the default does. Go's client keeps that
// header for the same host name on another port and for a subdomain.
func KeyOnlyTo(origin string) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if !SameOrigin(req.URL.String(), origin) {
			req.Header.Del("Authorization")
		}
		return nil
	}
}

// GetKeyed is Get with key sent as a bearer only where the address is at
// origin, on the first request and on every redirect (KeyOnlyTo): an
// address elsewhere is asked without it.
func GetKeyed(ctx context.Context, addr, origin, key string, timeout time.Duration) (*Response, error) {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	if key != "" && SameOrigin(addr, origin) {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	cl := &http.Client{Transport: HTTPClient.Transport, CheckRedirect: KeyOnlyTo(origin)}
	res, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	refused(res.Request, res)
	b, err := io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	r := &Response{OK: res.StatusCode >= 200 && res.StatusCode < 300, Status: res.StatusCode, Raw: b, Header: res.Header}
	if v, err := jsonv.Decode(b); err == nil {
		r.Body = v
	}
	return r, nil
}
