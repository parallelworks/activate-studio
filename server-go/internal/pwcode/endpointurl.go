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
	Session string
	// Name is the endpoint the session is on now; WasName the one the chat
	// was sent to, where the session was moved to another in a terminal.
	Name, WasName string
	// Was is the address the chat was sent to, "" where the Studio knows
	// none; Now the list's, "" where the list has no such endpoint now.
	Was, Now string
}

func (e *EndpointMovedError) Error() string {
	was, now := shownURLs(e.Was, e.Now)
	switch {
	case e.Now == "":
		return fmt.Sprintf("piko's list has no endpoint %s now, so this chat is sent nothing.", e.Name)
	case e.WasName != "" && e.WasName != e.Name:
		return fmt.Sprintf("This chat was on your endpoint %s (%s), and its session is on %s (%s) now: it is sent nothing there until you continue.", e.WasName, was, e.Name, now)
	case e.Was == "":
		return fmt.Sprintf("The Studio does not know where this chat on your endpoint %s was sent, and %s is at %s now: it is sent nothing there until you continue.", e.Name, e.Name, now)
	}
	return fmt.Sprintf("Your endpoint %s is at %s now, and this chat was sent to %s: it is sent nothing there until you continue.", e.Name, now, was)
}

// JSON is e for a page: the endpoints and both addresses as they are said
// (hosts, or whole addresses where the hosts are the same), and the address
// now, which a Continue sends back as what the person saw.
func (e *EndpointMovedError) JSON() *jsonv.Object {
	was, now := shownURLs(e.Was, e.Now)
	return jsonv.NewObject("session", e.Session, "name", e.Name, "wasName", e.WasName, "was", was, "now", now, "to", withoutUserinfo(e.Now))
}

// shownURLs is two addresses as a sentence names them: their hosts, or the
// addresses themselves where the hosts are the same (another path or
// scheme), never a name or password in them.
func shownURLs(a, b string) (string, string) {
	if a != "" && b != "" && hostOfURL(a) == hostOfURL(b) {
		return withoutUserinfo(a), withoutUserinfo(b)
	}
	return hostOfURL(a), hostOfURL(b)
}

func withoutUserinfo(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.User == nil {
		return u
	}
	p.User = nil
	return p.String()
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

// readKept is the kept addresses: none where there is no file yet, and an
// error, never none, for a file that cannot be read.
func (s *Service) readKept() (map[string]keptURL, error) {
	out := map[string]keptURL{}
	f := s.keptFile()
	if f == "" {
		return out, nil
	}
	b, err := os.ReadFile(f)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the Studio could not read the addresses it keeps for your endpoints' chats (%s): %w", f, err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("the Studio could not read the addresses it keeps for your endpoints' chats (%s): %w", f, err)
	}
	return out, nil
}

func (s *Service) keepURL(session, name, u string) error {
	f := s.keptFile()
	if f == "" {
		return errors.New("the Studio has no folder to keep the endpoint's address in")
	}
	s.endpointMu.Lock()
	defer s.endpointMu.Unlock()
	all, err := s.readKept()
	if err != nil {
		// Not overwritten: what it holds may be all that is known.
		return err
	}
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
// its endpoint's name: kept beside the daemon's state, else in the chat's
// link (LinkedEndpointURL); "" for a session neither has.
func (s *Service) EndpointURL(session string) (name, u string, err error) {
	s.endpointMu.Lock()
	all, err := s.readKept()
	s.endpointMu.Unlock()
	if err != nil {
		return "", "", err
	}
	if k := all[session]; k.URL != "" {
		return k.Name, k.URL, nil
	}
	if f := s.linked.Load(); f != nil {
		name, u = (*f)(session)
	}
	return name, u, nil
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

// checkURL is nil where session, on endpoint name, is sent where it was
// sent before: the same endpoint at the same address. Another address,
// another endpoint (the session moved in a terminal), none in the list, or
// none known for a session sent to before, stops the send until the person
// says to go on (AcceptEndpointURL).
func (s *Service) checkURL(session, name string) error {
	now := s.EndpointURLNow(name)
	kname, was, err := s.EndpointURL(session)
	if err != nil {
		return err
	}
	if now == "" {
		return &EndpointMovedError{Session: session, Name: name, WasName: kname, Was: was}
	}
	if was == "" || kname != name || now != was {
		return &EndpointMovedError{Session: session, Name: name, WasName: kname, Was: was, Now: now}
	}
	return nil
}

// AcceptEndpointURL is the person's go-ahead for session at the address
// they were shown (to): the address it is sent to from here on, with the
// endpoint the session is on. Where the list has another address now than
// they saw, it is refused with the new one, to be said again.
func (s *Service) AcceptEndpointURL(ctx context.Context, session, to string) (name, now string, err error) {
	name, err = s.endpointOf(ctx, url.PathEscape(session))
	if err != nil {
		return "", "", err
	}
	now = s.EndpointURLNow(name)
	if now == "" || withoutUserinfo(now) != to {
		kname, was, _ := s.EndpointURL(session)
		return "", "", &EndpointMovedError{Session: session, Name: name, WasName: kname, Was: was, Now: now}
	}
	return name, now, s.keepURL(session, name, now)
}

// EndpointSessionsIdle is whether no session of the endpoint daemon is in a
// turn (its list's status other than idle): piko reads an endpoint's
// address at each call to the model, so its list changes address only
// then. A daemon that is not running has none.
func (s *Service) EndpointSessionsIdle(ctx context.Context) bool {
	if s.endpoint == nil {
		return true
	}
	v, err := s.endpoint.call(ctx, http.MethodGet, "/v1/sessions", nil, 0)
	if err != nil {
		// No socket: no daemon, and no session running. Another failure
		// says nothing of its sessions, so it is not idle.
		sock := s.endpointSock
		if sock == "" && s.endpointState() != "" {
			sock = filepath.Join(s.endpointState(), "pw", "code-"+HostKey()+".sock")
		}
		_, serr := os.Stat(sock)
		return sock == "" || errors.Is(serr, os.ErrNotExist)
	}
	list, _ := v.([]any)
	for _, x := range list {
		if st := jsonv.Str(jsonv.Path(x, "status")); st != "" && st != "idle" {
			return false
		}
	}
	return true
}
