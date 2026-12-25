//go:build !windows

package chat

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/testshells"
)

// curl's exit 55, failed sending, as a machine meets it: TLS 1.3 refuses a
// missing client certificate after the handshake, and a curl that writes
// its request before it reads the refusal meets the reset there (seen from
// curl 7.61 with OpenSSL 1.1.1k, about one try in thirty with a body); and
// a proxy or firewall that drops the connection while the request goes.
const (
	curl55TLS    = "curl: (55) SSL_write() returned SYSCALL, errno = 104"
	curl55Closed = "curl: (55) Send failure: Connection reset by peer"
	curl55Host   = "studio.example:8443"
)

// Exit 55 is read as 56 is: TLS, with a client certificate among the
// causes, when curl's message says so; a connection closed with no answer
// when it does not.
func TestCurlFailingToSendIsReadAsFailingToReceiveIs(t *testing.T) {
	if w := curlWhy(55, curl55TLS, curl55Host); w != fillHost(tlsWhy, curl55Host) || !strings.Contains(w, "asks for a client certificate") {
		t.Errorf("55, TLS: %q", w)
	}
	if w := curlWhy(55, curl55Closed, curl55Host); w != fillHost(closedWhy, curl55Host) {
		t.Errorf("55, reset: %q", w)
	}
	// Set up for me's look at the machine says it the same way.
	a := readReach("@@reach 55 000 "+curl55TLS+"\n", "https://"+curl55Host+"/api/mcp")
	if a.OK || !strings.Contains(a.Why, "TLS failed") || !strings.Contains(a.Why, "asks for a client certificate") {
		t.Errorf("reach, 55: %+v", a)
	}
}

// curlCaseSays runs curlCase for curl's exit x and message e, with the
// Studio at curl55Host, and prints what it set.
func curlCaseSays(x int, e string) string {
	return "x=" + strconv.Itoa(x) + "; e='" + e + "'; h=" + curl55Host + "; hp=" + curl55Host + "; " + curlCase() + `; printf '%s' "$w"`
}

// The shim's words (curlCase) are curlWhy's for 55 and 56, TLS or closed
// by curl's message, in sh and dash, and run as the Studio runs a script
// on a machine: sh -c through the person's login shell, tcsh's among them.
func TestTheShimSaysWhatTheStudioSaysOfCurlFailingToSend(t *testing.T) {
	tls, closed := fillHost(tlsWhy, curl55Host), fillHost(closedWhy, curl55Host)
	cases := []struct {
		x         int
		msg, want string
	}{{55, curl55TLS, tls}, {55, curl55Closed, closed}, {56, "curl: (56) OpenSSL SSL_read: error:1409445C:SSL routines:ssl3_read_bytes:tlsv13 alert certificate required", tls}, {56, "curl: (56) Recv failure: Connection reset by peer", closed}}
	for _, c := range cases {
		if w := curlWhy(c.x, c.msg, curl55Host); w != c.want {
			t.Errorf("curlWhy %d %q: %q", c.x, c.msg, w)
		}
	}
	for _, name := range []string{"sh", "dash"} {
		path := testshells.Path(t, name)
		if path == "" {
			continue
		}
		for _, c := range cases {
			out, err := exec.Command(path, "-c", curlCaseSays(c.x, c.msg)).Output()
			if err != nil || string(out) != c.want {
				t.Errorf("%s, %d %q: %v\n got %q\nwant %q", name, c.x, c.msg, err, out, c.want)
			}
		}
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash for the session loop")
	}
	testshells.Each(t, func(t *testing.T, _, login string) {
		pool := remote.New(remote.Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
			cmd := exec.Command(login, "-c", command)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "SHELL=" + login}
			return cmd
		}})
		defer pool.Close()
		for _, c := range cases {
			res, err := pool.Run(context.Background(), "m", "k", []string{"sh", "-c", curlCaseSays(c.x, c.msg)}, 30*time.Second)
			if err != nil || res.Stdout != c.want {
				t.Errorf("%d %q: %v\n got %q\nwant %q", c.x, c.msg, err, res.Stdout, c.want)
			}
		}
	})
}
