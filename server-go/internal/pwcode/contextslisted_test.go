package pwcode

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// answered is what contextsScript prints on a machine whose login file
// says a line first: pw's list between the markers, with its exit status.
func answered(list string, status int) string {
	return "Welcome to the cluster\n" + contextsBegin + "\n" + list + "\n" + contextsEnd + " " + strconv.Itoa(status) + "\n"
}

// pw's contexts on a machine are read between the Studio's markers, so a
// line a login file prints is not taken for pw's answer: no contexts stay
// no contexts, and a list stays a list; a pw that failed, is missing, or
// printed something else is told apart as not read.
func TestContextsAreReadBetweenTheMarkers(t *testing.T) {
	mine := `[{"name":"mine","server":"studio.example","isCurrent":true}]`
	for _, c := range []struct {
		what    string
		out     string
		names   map[string]string
		current string
		unread  string
	}{
		{"no contexts, a line from the login file first", answered("", 0), map[string]string{}, "", ""},
		{"a list, a line from the login file first", answered(mine, 0), map[string]string{"mine": "studio.example"}, "mine", ""},
		{"a list with no newline at its end", "Welcome [to] the cluster\n" + contextsBegin + "\n" + mine + contextsEnd + " 0\n", map[string]string{"mine": "studio.example"}, "mine", ""},
		{"a line that looks like a list in the login file", "[{\"name\":\"theirs\",\"server\":\"other.example\"}]\n" + answered("", 0), map[string]string{}, "", ""},
		{"an empty list", answered("[]", 0), map[string]string{}, "", ""},
		{"lines ending in CR LF", strings.ReplaceAll(answered(mine, 0), "\n", "\r\n"), map[string]string{"mine": "studio.example"}, "mine", ""},
		{"pw failed", answered("", 1), nil, "", "pw context ls ended with status 1"},
		{"no pw there", answered("", 127), nil, "", "pw is not on its PATH"},
		{"not a list", answered("Usage: pw context [command]", 0), nil, "", "what it printed is not a list of contexts"},
		{"cut off before the end", "Welcome\n" + contextsBegin + "\n" + mine, nil, "", "its answer was cut off"},
		{"nothing of the script", "Welcome\n[]", nil, "", "its answer was cut off"},
	} {
		names, current, unread := contextsListed(c.out)
		if unread != c.unread || current != c.current || !maps.Equal(names, c.names) || (c.unread == "" && names == nil) {
			t.Errorf("%s: %v %q %q, want %v %q %q", c.what, names, current, unread, c.names, c.current, c.unread)
		}
	}
}

// Where pw on a machine could not list its sign-ins, nothing is started
// there: a daemon already running is used only where it is on the Studio's
// platform (read only), and with none running the person is told why.
func TestNothingStartsWherePwCouldNotListItsSignIns(t *testing.T) {
	ctx := context.Background()
	s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
	s.bridges.command = func(resource, key, remote string) *exec.Cmd {
		return exec.Command("printf", "%s", answered("", 1))
	}
	at := daemonAt{resource: "pw://me/cluster-a", key: "k"}
	tg, err := s.target(ctx, at)
	want := "pw on cluster-a did not list its sign-ins: pw context ls ended with status 1. Run pw context ls there to see why."
	if err != nil || tg.unread != want || tg.flags != "" {
		t.Fatalf("%+v %v", tg, err)
	}
	cmd, err := s.Remote(at.resource, at.key).(*remoteClient).command(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := cmd.Args[len(cmd.Args)-1]; got != "pw code daemon proxy" {
		t.Errorf("not read only: %q", got)
	}
}

// Where pw on a machine has contexts, none on the Studio's platform and
// none current, nothing is started, and it is named by one of them.
func TestContextsElsewhereWithNoCurrentOneStartNothing(t *testing.T) {
	ctx := context.Background()
	s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
	s.bridges.command = func(resource, key, remote string) *exec.Cmd {
		return exec.Command("printf", "%s", answered(pwLists(`{"name":"b","server":"b.example"}`, `{"name":"a","server":"a.example"}`), 0))
	}
	tg, err := s.target(ctx, daemonAt{resource: "pw://me/cluster-a", key: "k"})
	if err != nil || tg.other != "a.example" || tg.flags != "" {
		t.Fatalf("%+v %v", tg, err)
	}
}

// On the Studio's computer, pw ssh with no key of the person's names the
// context of pw's on the Studio's platform; where pw has contexts and none
// is on it, it does not start and says why; where pw has none at all, it
// runs as before, so a first sign-in through it (pw auth --device on the
// machine) still goes.
func TestTheStudiosPwSshWithNoKey(t *testing.T) {
	for _, c := range []struct {
		what    string
		ids     map[string]any
		context string
		refused bool
	}{
		{"no context at all: a first sign-in", nil, "", false},
		{"one on the Studio's platform", map[string]any{"s": map[string]any{"server": "platform.test:8443", "token": "tok"}}, "s", false},
		{"only one elsewhere", map[string]any{"e": map[string]any{"server": "elsewhere.test", "apikey": "made-up"}}, "", true},
	} {
		creds := t.TempDir()
		env := map[string]string{"PW_CLI": "/bin/true", "PW_GATEWAY_URL": "https://platform.test:8443/api/openai/v1", "PW_CREDENTIALS_DIR": creds}
		if c.ids != nil {
			writeCredentials(t, creds, c.ids)
		}
		s := New(newPlatform(t, env))
		cmd := s.bridges.proxy("pw auth --device " + s.platformHost())("pw://me/cluster-a", "")
		var se *platform.SignedInElsewhere
		if c.refused {
			if err := cmd.Start(); !errors.As(err, &se) || se.Signed != "elsewhere.test" {
				t.Errorf("%s: %v, want refused", c.what, err)
				if err == nil {
					cmd.Wait()
				}
			}
			continue
		}
		want := []string{"/bin/true", "ssh", "--platform-host", "platform.test:8443", "pw://me/cluster-a", "pw auth --device platform.test:8443"}
		if c.context != "" {
			want = []string{"/bin/true", "ssh", "--context", c.context, "--platform-host", "platform.test:8443", "pw://me/cluster-a", "pw auth --device platform.test:8443"}
		}
		if cmd.Err != nil || strings.Join(cmd.Args, " ") != strings.Join(want, " ") {
			t.Errorf("%s: %q %v, want %q", c.what, cmd.Args, cmd.Err, want)
		}
	}
}

// writeCredentials writes pw's credentials file in dir with ids, none
// current.
func writeCredentials(t *testing.T, dir string, ids map[string]any) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"identities": ids})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The person's daemon on this computer is not started where pw has
// contexts and none is on the Studio's platform: pw is never run, and the
// answer names both platforms.
func TestTheDaemonIsNotStartedOnAnotherPlatformsSignIn(t *testing.T) {
	dir, creds := t.TempDir(), t.TempDir()
	sock, calls, cli := filepath.Join(dir, "code.sock"), filepath.Join(dir, "calls"), filepath.Join(dir, "pw")
	os.WriteFile(cli, []byte("#!/bin/sh\necho \"$@\" >> "+calls+"\n"), 0o755)
	writeCredentials(t, creds, map[string]any{"e": map[string]any{"server": "elsewhere.test", "apikey": "made-up"}})
	s := checkedService(t, sock)
	s.p = newPlatform(t, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli, "PW_GATEWAY_URL": "https://" + studioHost + "/api/openai/v1", "PW_CREDENTIALS_DIR": creds})
	_, err := s.start(context.Background(), s.account, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "pw on this computer is signed in to elsewhere.test; this Studio uses "+studioHost+",") {
		t.Fatalf("%v", err)
	}
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Errorf("pw was run: %q", b)
	}
}
