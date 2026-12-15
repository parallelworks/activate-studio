package mainlib

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// groupPlatform answers whoami, its organization and /api/groups by key.
func groupPlatform(t *testing.T, org string, groups map[string]string) (*platform.Platform, *int) {
	t.Helper()
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer key-")
		switch r.URL.Path {
		case "/api/auth/whoami":
			fmt.Fprint(w, "user:"+who)
		case "/api/auth/whoami/organization":
			if org == "" {
				w.WriteHeader(500)
				return
			}
			fmt.Fprintf(w, "%q", org)
		case "/api/groups":
			fmt.Fprint(w, groups[who])
		}
	}))
	t.Cleanup(srv.Close)
	env := map[string]string{"PW_GATEWAY_URL": srv.URL + "/api/openai/v1", "PW_API_KEY": "key-boss", "PW_CREDENTIALS_DIR": t.TempDir()}
	return platform.New(platform.Options{IndexBase: t.TempDir(), Home: t.TempDir(), Log: slog.New(slog.DiscardHandler),
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}), &asked
}

// group:NAME through the session proxy, whose token names no groups: the
// platform is asked for the person's, with their own credential, and only
// a group of this Studio's own organization answers to a bare name.
func TestAdministratorsByActivateGroupThroughTheProxy(t *testing.T) {
	group := func(org, name string) string {
		return fmt.Sprintf(`[{"name":%q,"organization":%q,"gid":10007}]`, name, org)
	}
	all := map[string]string{
		"ada": group("lab", "studio-admins"), "eve": group("rival", "studio-admins"),
		"bob": group("lab", "team"), "cy": group("rival", "reviewers"), "boss": "[]",
	}
	proxy := func(name string) *auth.User { return &auth.User{ID: "user:" + name, Username: name, Source: "proxy"} }
	for _, c := range []struct {
		name   string
		org    string
		admins string
		u      *auth.User
		key    string
		want   bool
	}{
		{"in the group", "lab", "group:studio-admins", proxy("ada"), "key-ada", true},
		{"in the group, named in another case", "lab", "group:Studio-Admins", proxy("ada"), "key-ada", true},
		{"a group of that name in another organization", "lab", "group:studio-admins", proxy("eve"), "key-eve", false},
		{"in another group", "lab", "group:studio-admins", proxy("bob"), "key-bob", false},
		{"another organization's group, named with it", "lab", "group:rival/reviewers", proxy("cy"), "key-cy", true},
		{"an organization's name in another case", "lab", "group:Rival/reviewers", proxy("cy"), "key-cy", false},
		{"a member's key pasted by someone else", "lab", "group:studio-admins", proxy("bob"), "key-ada", false},
		{"no ACTIVATE sign-in", "lab", "group:studio-admins", proxy("ada"), "", false},
		{"the Studio's organization not known", "", "group:studio-admins", proxy("ada"), "key-ada", false},
		{"the Studio's organization not known, the group's named", "", "group:lab/studio-admins", proxy("ada"), "key-ada", true},
		{"an empty organization", "", "group:/studio-admins", proxy("ada"), "key-ada", false},
		{"group: alone", "lab", "group: group:/ group:lab/", proxy("ada"), "key-ada", false},
		{"another sign-in with the same user name", "lab", "group:studio-admins", &auth.User{ID: "ada", Username: "ada", Source: "oidc"}, "key-ada", false},
		{"a proxy's subject that is no person's", "lab", "group:studio-admins", &auth.User{ID: "ada", Username: "ada", Source: "proxy"}, "key-ada", false},
		{"a user name that is not the subject's", "lab", "group:studio-admins", &auth.User{ID: "user:bob", Username: "ada", Source: "proxy"}, "key-ada", false},
	} {
		pf, _ := groupPlatform(t, c.org, all)
		Getenv = func(k string) string { return map[string]string{"PW_USER": "boss", "STUDIO_ADMINS": c.admins}[k] }
		p := User(true, c.u)
		p.InGroup = activateGroups(t.Context(), pf, c.u, c.key)
		if got := Admin(p); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	defer func() { Getenv = getenv0 }()

	// Someone named outright, or with no group to look for, is not asked of.
	pf, asked := groupPlatform(t, "lab", all)
	for _, admins := range []string{"ada group:studio-admins", "bob"} {
		Getenv = func(k string) string { return map[string]string{"PW_USER": "boss", "STUDIO_ADMINS": admins}[k] }
		p := User(true, proxy("ada"))
		p.InGroup = activateGroups(t.Context(), pf, proxy("ada"), "key-ada")
		Admin(p)
	}
	if *asked != 0 {
		t.Errorf("the platform was asked %d times", *asked)
	}
}

var getenv0 = Getenv
