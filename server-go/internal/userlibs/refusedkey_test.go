//go:build !windows

package userlibs

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// What the pw CLI prints when the platform turns its key away (an expired
// or revoked key, or a sign-in's token that has run out).
const cliExpired = "2026-11-30T09:00:00Z [ERROR] Authentication has expired. Please authenticate again using 'pw auth'."

// refusedHarness is a Studio with sign-in on olivia's cluster team-cluster,
// shared with bob, where the platform refuses bob's key.
func refusedHarness(t *testing.T) *harness {
	h := newHarness(t, nil)
	t.Setenv("STUDIO_HOME_CLUSTER", "pw://olivia/team-cluster")
	h.failing["pw://olivia/team-cluster"] = "pw://olivia/team-cluster: " + cliExpired
	exe(t, filepath.Join(h.dir, "pw"), "#!/bin/sh\necho \""+cliExpired+"\" >&2\nexit 1\n")
	h.env["PW_CLI"] = filepath.Join(h.dir, "pw")
	h.m.P.FindCLI()
	h.auth = true
	h.user = &auth.User{ID: "bob", Username: "bob"}
	h.m.OwnerKey = func(owner, _ string) (string, bool) { return "key-" + owner, true }
	return h
}

// A person whose key the platform refuses is told to sign in with ACTIVATE
// at each step of Add a library, never to run pw auth, which would sign in
// the Studio's own account.
func TestARefusedKeyIsToldToSignIn(t *testing.T) {
	h := refusedHarness(t)
	want := "The platform refused the credential the Studio used for you on team-cluster (Unauthorized). Sign in with ACTIVATE under Settings, Accounts, then try again."
	for what, r := range map[string]answer{
		"check":   h.post("/api/user-libraries/space/test", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work"}),
		"folders": h.do(http.MethodGet, "/api/user-libraries/folders?cluster=team-cluster&path=~", nil),
		"count":   h.post("/api/user-libraries/space/count", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work"}),
		"build":   h.post("/api/user-libraries/space", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work", "create": true}),
	} {
		eq(t, r.Body["error"], want, what)
	}
	c := h.post("/api/user-libraries/pw/test", map[string]any{"cluster": "team-cluster", "indexRoot": "~/idx"})
	eq(t, stepDetail(c, "ssh"), want, "connect check")
	b := h.post("/api/user-libraries/pw/build/test", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work"})
	eq(t, stepDetail(b, "ssh"), want, "build check")
	s := h.do(http.MethodGet, "/api/user-libraries/pw/systems", nil)
	eq(t, s.Body["error"], "The platform refused the credential the Studio used for you (Unauthorized). Sign in with ACTIVATE under Settings, Accounts, then try again.", "the cluster list")

	// A key from the person's ACTIVATE sign-in: sign in again.
	h.m.FromSignIn = func(string) bool { return true }
	r := h.post("/api/user-libraries/space/test", map[string]any{"cluster": "team-cluster", "sourceRoot": "~/work"})
	eq(t, r.Body["error"], "The platform refused your ACTIVATE sign-in for team-cluster (Unauthorized). Sign out under Settings, Accounts, sign in again, then try again.", "a sign-in's token")
}

// The CLI's own sign-in (no key of the person's, on a Studio of one) is
// still the Studio computer's to renew.
func TestTheCLIsOwnSignInStillSaysPwAuth(t *testing.T) {
	eq(t, pwAdvice(cliExpired, "cluster-a"), "The pw CLI was refused: its sign-in is missing or has expired. Run pw auth on the machine the Studio runs on, then test again.", "no key")
	m := &Module{}
	eq(t, m.pwAdviceFor("cluster-a", "")(cliExpired), pwAdvice(cliExpired, "cluster-a"), "no key, through pwAdviceFor")
}
