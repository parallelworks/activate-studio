package platform

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A person's ACTIVATE groups, asked of the platform with their own
// credential (GET /api/groups). The share picker marks the Linux groups
// that are ACTIVATE groups with them, and STUDIO_ADMINS group:NAME reads
// them where the session proxy's token carries none. Nothing is kept past
// groupsTTL, and an answer that could not be had is an error: no caller
// takes one for "in no group that matters" or "still in it".

// Group is an ACTIVATE group the credential's person is in.
type Group struct {
	Name string
	// GID is its POSIX group id, 0 where the platform gives none. The name
	// is unique within Organization only; the GID is across the platform.
	GID          int
	Description  string
	Members      int
	Organization string
}

// now is the clock; tests move it.
var now = time.Now

const (
	// groupsTTL is how long an answer is kept, so how long someone taken
	// out of a group still counts as in it.
	groupsTTL = 2 * time.Minute
	// groupsRetry is how long a platform that did not answer is not asked
	// again for the same person.
	groupsRetry = 20 * time.Second
	groupsWait  = 6 * time.Second
	// orgTTL is how long the Studio's own organization is kept.
	orgTTL = time.Hour
)

// Whoami is the ACTIVATE account key is of, as the platform at origin
// says (GET /api/auth/whoami). ok is false for a key the platform does not
// take or that is no person's; err is a platform that did not answer.
func Whoami(ctx context.Context, origin, key string) (name string, ok bool, err error) {
	res, cancel, err := Request(ctx, http.MethodGet, origin+"/api/auth/whoami", map[string]string{"Authorization": "Bearer " + key}, nil, 15*time.Second)
	if err != nil {
		return "", false, err
	}
	defer cancel()
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return "", false, nil
	}
	if res.StatusCode != http.StatusOK {
		return "", false, errors.New("the platform answered " + http.StatusText(res.StatusCode))
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	who := strings.TrimSpace(string(b))
	var s string
	if json.Unmarshal(b, &s) == nil {
		who = strings.TrimSpace(s)
	}
	// A person's account: "user:<name>" or the bare name. Anything else
	// (a service's credential, an organization's) is no person's.
	name = strings.TrimPrefix(who, "user:")
	if name == "" || strings.ContainsAny(name, ":/ {}\"") {
		return "", false, nil
	}
	return name, true, nil
}

// kept is one question's last answer, asked by one caller at a time.
type kept[T any] struct {
	mu    sync.Mutex
	value T
	err   error
	until time.Time
}

type groupCache struct {
	mu     sync.Mutex
	groups map[string]*kept[[]Group]
	org    map[string]*kept[string]
}

// answer is the entry for id in m, made when there is none; ones long past
// are dropped, so a key no longer used is not kept.
func answer[T any](mu *sync.Mutex, m *map[string]*kept[T], id string) *kept[T] {
	mu.Lock()
	defer mu.Unlock()
	if *m == nil {
		*m = map[string]*kept[T]{}
	}
	for k, e := range *m {
		if k != id && e.mu.TryLock() {
			if now().Sub(e.until) > groupsTTL {
				delete(*m, k)
			}
			e.mu.Unlock()
		}
	}
	e := (*m)[id]
	if e == nil {
		e = &kept[T]{}
		(*m)[id] = e
	}
	return e
}

// get is the answer while it lasts, else what ask gives now. ask runs
// apart from the request that asked, which may go away while others wait.
func (k *kept[T]) get(ctx context.Context, ttl time.Duration, ask func(context.Context) (T, error)) (T, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if now().Before(k.until) {
		return k.value, k.err
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), groupsWait)
	defer cancel()
	k.value, k.err = ask(c)
	if k.err != nil {
		var none T
		k.value, ttl = none, groupsRetry
	}
	k.until = now().Add(ttl)
	return k.value, k.err
}

func keyHash(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return string(h[:])
}

func (p *Platform) platformOrigin() (string, error) {
	if !p.PlatformGateway() || p.Origin() == "" {
		return "", errors.New("this Studio knows no ACTIVATE platform to ask")
	}
	return p.Origin(), nil
}

// askGroups is GET /api/groups with key.
func askGroups(ctx context.Context, origin, key string) ([]Group, error) {
	r, err := Get(ctx, origin+"/api/groups", map[string]string{"Authorization": "Bearer " + key}, groupsWait)
	if err != nil {
		return nil, err
	}
	if r.Status != http.StatusOK {
		return nil, fmt.Errorf("the platform answered %d", r.Status)
	}
	var list []struct {
		Name, Description, Organization string
		GID, Members                    int
	}
	if json.Unmarshal(r.Raw, &list) != nil {
		return nil, errors.New("the platform's list of groups could not be read")
	}
	out := make([]Group, 0, len(list))
	for _, g := range list {
		if g.Name != "" {
			out = append(out, Group{Name: g.Name, GID: g.GID, Description: strings.Join(strings.Fields(g.Description), " "), Members: g.Members, Organization: g.Organization})
		}
	}
	return out, nil
}

// Groups is the ACTIVATE groups of the person key is of, kept groupsTTL
// for that key. It says nothing of who they are: a caller that decides
// anything on it asks PersonGroups.
func (p *Platform) Groups(ctx context.Context, key string) ([]Group, error) {
	origin, err := p.platformOrigin()
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, errors.New("no ACTIVATE sign-in")
	}
	e := answer(&p.groupsOf.mu, &p.groupsOf.groups, keyHash("groups", origin, key))
	return e.get(ctx, groupsTTL, func(c context.Context) ([]Group, error) { return askGroups(c, origin, key) })
}

// PersonGroups is the ACTIVATE groups of the platform account named
// account, asked with key, a credential of theirs. The platform must first
// say that key is account's, letter for letter: a key someone pasted may
// be another person's. Any doubt (no key, no platform, another account, no
// answer, one that cannot be read) is an error.
func (p *Platform) PersonGroups(ctx context.Context, account, key string) ([]Group, error) {
	origin, err := p.platformOrigin()
	if err != nil {
		return nil, err
	}
	if account == "" || key == "" {
		return nil, errors.New("no ACTIVATE sign-in")
	}
	e := answer(&p.groupsOf.mu, &p.groupsOf.groups, keyHash("person", origin, account, key))
	return e.get(ctx, groupsTTL, func(c context.Context) ([]Group, error) {
		who, ok, err := Whoami(c, origin, key)
		if err != nil {
			return nil, err
		}
		if !ok || who != account {
			return nil, errors.New("the ACTIVATE credential is not this person's")
		}
		return askGroups(c, origin, key)
	})
}

// Organization is the organization the Studio's own credential is in on
// the platform (GET /api/auth/whoami/organization), "" where that cannot
// be had.
func (p *Platform) Organization(ctx context.Context) string {
	origin, err := p.platformOrigin()
	key := p.GatewayKey()
	if err != nil || key == "" {
		return ""
	}
	e := answer(&p.groupsOf.mu, &p.groupsOf.org, keyHash("org", origin, key))
	org, _ := e.get(ctx, orgTTL, func(c context.Context) (string, error) {
		r, err := Get(c, origin+"/api/auth/whoami/organization", map[string]string{"Authorization": "Bearer " + key}, groupsWait)
		if err != nil {
			return "", err
		}
		name, _ := r.Body.(string)
		if r.Status != http.StatusOK || name == "" {
			return "", fmt.Errorf("the platform answered %d", r.Status)
		}
		return name, nil
	})
	return org
}
