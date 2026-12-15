package platform

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// standPlatform answers whoami, its organization and /api/groups for keys
// of the form key-<account>; down answers 500 to everything. The test
// changes groups and reads asked under mu.
type standPlatform struct {
	mu     sync.Mutex
	groups map[string]string // by account, the JSON body
	whoami map[string]string // by key, where it is not user:<account>
	down   bool
	asked  map[string]int
}

func (s *standPlatform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked[r.URL.Path]++
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	account, ok := strings.CutPrefix(key, "key-")
	switch {
	case s.down:
		w.WriteHeader(500)
	case !ok:
		w.WriteHeader(401)
	case r.URL.Path == "/api/auth/whoami":
		if v, ok := s.whoami[key]; ok {
			fmt.Fprint(w, v)
			return
		}
		fmt.Fprint(w, "user:"+account)
	case r.URL.Path == "/api/auth/whoami/organization":
		fmt.Fprint(w, `"lab"`)
	case r.URL.Path == "/api/groups":
		if b, ok := s.groups[account]; ok {
			fmt.Fprint(w, b)
			return
		}
		fmt.Fprint(w, `[]`)
	default:
		w.WriteHeader(404)
	}
}

func standIn(t *testing.T) (*Platform, *standPlatform) {
	t.Helper()
	s := &standPlatform{groups: map[string]string{}, whoami: map[string]string{}, asked: map[string]int{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	env := map[string]string{"PW_GATEWAY_URL": srv.URL + "/api/openai/v1", "PW_API_KEY": "key-owner", "PW_CREDENTIALS_DIR": t.TempDir()}
	p := New(Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	return p, s
}

const admins = `[{"name":"studio-admins","gid":10007,"description":"Runs\n the  Studio","members":3,"organization":"lab"}]`

func names(g []Group) string {
	out := []string{}
	for _, x := range g {
		out = append(out, x.Organization+"/"+x.Name)
	}
	return strings.Join(out, " ")
}

// The groups are the platform's answer for a credential it says is that
// very account's. Anything else is an error, never a list: another
// person's key, a key no person has, a name that only looks the same.
func TestPersonGroupsAreOnlyTheCredentialsOwner(t *testing.T) {
	p, s := standIn(t)
	s.groups["ada"] = admins
	s.whoami["key-cluster"] = "cluster-session:ada/box/7"
	s.whoami["key-service"] = `{"error":"no"}`
	s.groups["cluster"], s.groups["service"] = admins, admins
	g, err := p.PersonGroups(t.Context(), "ada", "key-ada")
	if err != nil || names(g) != "lab/studio-admins" || g[0].GID != 10007 || g[0].Members != 3 || g[0].Description != "Runs the Studio" {
		t.Fatalf("ada: %+v %v", g, err)
	}
	for what, c := range map[string][2]string{
		"another person with ada's key, after ada was answered": {"eve", "key-ada"},
		"a name that differs in case":                           {"Ada", "key-ada"},
		"a key of a cluster of ada's":                           {"ada", "key-cluster"},
		"a key that is no person's":                             {"ada", "key-service"},
		"a key the platform does not take":                      {"ada", "stolen"},
		"no key":                                                {"ada", ""},
		"no account":                                            {"", "key-ada"},
	} {
		if g, err := p.PersonGroups(t.Context(), c[0], c[1]); err == nil || len(g) != 0 {
			t.Errorf("%s: %v %v", what, g, err)
		}
	}
}

// Someone taken out of a group is out of it when the kept answer ends, and
// a platform that stops answering does not leave the last one standing.
func TestPersonGroupsAreNotKeptPastTheirTime(t *testing.T) {
	p, s := standIn(t)
	at := time.Now()
	now = func() time.Time { return at }
	t.Cleanup(func() { now = time.Now })
	ask := func() string {
		g, err := p.PersonGroups(t.Context(), "ada", "key-ada")
		if err != nil {
			return "error"
		}
		return names(g)
	}
	set := func(fn func()) { s.mu.Lock(); fn(); s.mu.Unlock() }
	set(func() { s.groups["ada"] = admins })
	if got := ask(); got != "lab/studio-admins" {
		t.Fatal(got)
	}
	set(func() { s.groups["ada"] = `[]` })
	at = at.Add(groupsTTL - time.Second)
	if got := ask(); got != "lab/studio-admins" || s.asked["/api/groups"] != 1 {
		t.Fatalf("within its time: %q, asked %d", got, s.asked["/api/groups"])
	}
	at = at.Add(2 * time.Second)
	if got := ask(); got != "" {
		t.Fatalf("after being taken out: %q", got)
	}
	set(func() { s.groups["ada"] = admins })
	at = at.Add(groupsTTL + time.Second)
	ask()
	set(func() { s.down = true })
	at = at.Add(groupsTTL + time.Second)
	if got := ask(); got != "error" {
		t.Fatalf("with the platform down: %q", got)
	}
	set(func() { s.down = false })
	if got := ask(); got != "error" {
		t.Fatalf("asked again at once: %q", got)
	}
	at = at.Add(groupsRetry + time.Second)
	if got := ask(); got != "lab/studio-admins" {
		t.Fatalf("once it answers: %q", got)
	}
}

// An answer that is not a list of groups is no answer; null is none.
func TestPersonGroupsRefuseWhatTheyCannotRead(t *testing.T) {
	for body, want := range map[string]bool{`null`: true, `[]`: true, `{"groups":[]}`: false, `<html>`: false, `[{"name":7}]`: false} {
		p, s := standIn(t)
		s.groups["ada"] = body
		g, err := p.PersonGroups(t.Context(), "ada", "key-ada")
		if (err == nil) != want || len(g) != 0 {
			t.Errorf("%s: %v %v", body, g, err)
		}
	}
}

// The Studio's organization is its own credential's, and nobody's where
// there is no platform.
func TestOrganizationIsTheStudiosOwn(t *testing.T) {
	p, s := standIn(t)
	if got := p.Organization(t.Context()); got != "lab" {
		t.Errorf("organization: %q", got)
	}
	p.Organization(t.Context())
	if n := s.asked["/api/auth/whoami/organization"]; n != 1 {
		t.Errorf("asked %d times", n)
	}
	q := New(Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) {
		v, ok := map[string]string{"PW_GATEWAY_URL": "http://127.0.0.1:9/v1", "OPENAI_API_KEY": "key-owner"}[k]
		return v, ok
	}})
	if got := q.Organization(t.Context()); got != "" {
		t.Errorf("with no platform: %q", got)
	}
	if _, err := q.PersonGroups(t.Context(), "ada", "key-ada"); err == nil {
		t.Error("groups with no platform")
	}
}
