package pwcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// An endpoint by its address: piko reaches an endpoint of its list by the
// name, and the name's address may change in the list (by a terminal, or
// the Studio's own endpoint changed). A session on an endpoint is sent
// nothing at an address other than the one it was made at, until the
// person says to go on there (AcceptEndpointURL).

// EndpointMovedError is a send stopped because the session's endpoint has
// another address in piko's list now, or is gone from it.
type EndpointMovedError struct {
	Session, Name string
	// Was is the address the chat was sent to; Now the list's, "" where the
	// list has no such endpoint now.
	Was, Now string
}

func (e *EndpointMovedError) Error() string {
	if e.Now == "" {
		return fmt.Sprintf("piko's list has no endpoint %s now, so this chat is sent nothing.", e.Name)
	}
	return fmt.Sprintf("Your endpoint %s is at %s now, and this chat was sent to %s: it is sent nothing there until you continue.", e.Name, hostOfURL(e.Now), hostOfURL(e.Was))
}

// JSON is e for a page: the endpoint's name and both hosts.
func (e *EndpointMovedError) JSON() *jsonv.Object {
	return jsonv.NewObject("session", e.Session, "name", e.Name, "was", hostOfURL(e.Was), "now", hostOfURL(e.Now))
}

// EndpointMoved is err's EndpointMovedError, nil for another error.
func EndpointMoved(err error) *EndpointMovedError {
	var e *EndpointMovedError
	if errors.As(err, &e) {
		return e
	}
	return nil
}

func hostOfURL(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return u
	}
	return p.Host
}

// endpointList is piko's list of endpoints as pw's piko reads it, in the
// environment the endpoint daemon is given.
func (s *Service) endpointList() string {
	cfg := s.p.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(cfg) {
		home := s.p.Getenv("HOME")
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		cfg = filepath.Join(home, ".config")
	}
	return filepath.Join(cfg, "pw", "inference-servers.json")
}

// EndpointURLNow is the address of endpoint name in piko's list, "" where
// there is none.
func (s *Service) EndpointURLNow(name string) string {
	b, err := os.ReadFile(s.endpointList())
	if err != nil {
		return ""
	}
	var list map[string]struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(b, &list) != nil {
		return ""
	}
	return list[name].URL
}

// keptURLs is each endpoint session's address, as it was made or last
// continued at, kept beside the daemon's state.
type keptURL struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (s *Service) keptFile() string {
	if s.p.IndexBase() == "" {
		return ""
	}
	return filepath.Join(s.endpointBase(), "addresses.json")
}

func (s *Service) readKept() map[string]keptURL {
	out := map[string]keptURL{}
	if f := s.keptFile(); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			_ = json.Unmarshal(b, &out)
		}
	}
	return out
}

func (s *Service) keepURL(session, name, u string) error {
	f := s.keptFile()
	if f == "" {
		return errors.New("the Studio has no folder to keep the endpoint's address in")
	}
	s.endpointMu.Lock()
	defer s.endpointMu.Unlock()
	all := s.readKept()
	all[session] = keptURL{Name: name, URL: u}
	b, _ := json.MarshalIndent(all, "", "  ")
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	tmp := f + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f)
}

// EndpointURL is the address session was made or last continued at, and
// its endpoint's name; "" for a session the Studio keeps none of.
func (s *Service) EndpointURL(session string) (name, u string) {
	s.endpointMu.Lock()
	defer s.endpointMu.Unlock()
	k := s.readKept()[session]
	return k.Name, k.URL
}

// keepMadeURL keeps the address a new endpoint session v was made at.
func (s *Service) keepMadeURL(method, route string, body, v any) {
	if method != http.MethodPost || route != "/v1/sessions" {
		return
	}
	id := jsonv.Str(jsonv.Path(v, "id"))
	name, ok := EndpointModel(jsonv.String(jsonv.Path(body, "model")))
	if id == "" || !ok {
		return
	}
	_ = s.keepURL(id, name, s.EndpointURLNow(name))
}

// checkURL is nil where session's endpoint name is at the address it was
// made at; a session the Studio kept none of is kept at the address now.
func (s *Service) checkURL(session, name string) error {
	now := s.EndpointURLNow(name)
	kname, was := s.EndpointURL(session)
	if was == "" || kname != name {
		if now == "" {
			return &EndpointMovedError{Session: session, Name: name}
		}
		return s.keepURL(session, name, now)
	}
	if now != was {
		return &EndpointMovedError{Session: session, Name: name, Was: was, Now: now}
	}
	return nil
}

// AcceptEndpointURL is the person's go-ahead for session at its endpoint's
// address now: the address it is sent to from here on.
func (s *Service) AcceptEndpointURL(ctx context.Context, session string) (string, error) {
	name, _ := s.EndpointURL(session)
	if name == "" {
		server, err := s.endpointOf(ctx, url.PathEscape(session))
		if err != nil {
			return "", err
		}
		name = server
	}
	now := s.EndpointURLNow(name)
	if now == "" {
		return "", &EndpointMovedError{Session: session, Name: name}
	}
	return now, s.keepURL(session, name, now)
}
