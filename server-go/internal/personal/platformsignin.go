package personal

import (
	"net/url"
	"strings"
	"sync"
	"time"
)

// platformSignIns are the access tokens of people's sign-ins to the Studio
// handed out as their platform credential, each known as its owner's while
// it lasts: the pw CLI then runs with that person's home folder, and so
// their own ssh key.
type platformSignIns struct {
	mu     sync.Mutex
	owners map[string]platformSignIn
	now    func() time.Time
}

type platformSignIn struct {
	owner string
	until time.Time
}

func (p *platformSignIns) note(token, owner string, until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock()
	if p.owners == nil {
		p.owners = map[string]platformSignIn{}
	}
	for t, s := range p.owners {
		if !s.until.After(now) {
			delete(p.owners, t)
		}
	}
	p.owners[token] = platformSignIn{owner: owner, until: until}
}

// ownerOf is who token was handed out for, "" for a token not handed out
// here or that has expired.
func (p *platformSignIns) ownerOf(token string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.owners[token]
	if !ok || !s.until.After(p.clock()) {
		return ""
	}
	return s.owner
}

func (p *platformSignIns) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// sameOrigin reports an OIDC issuer on the platform at origin, whose tokens
// that platform accepts.
func sameOrigin(issuer, origin string) bool {
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme == "" || u.Host == "" || origin == "" {
		return false
	}
	return strings.EqualFold(u.Scheme+"://"+u.Host, strings.TrimSuffix(origin, "/"))
}
