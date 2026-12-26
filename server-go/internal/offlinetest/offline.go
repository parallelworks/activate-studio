// Package offlinetest keeps a package's tests on this machine. Its Run,
// called from TestMain, points the update and release addresses at a
// closed local port, refuses connections from the default transport (and
// every client without a transport of its own) to anything not on this
// machine, and refuses every name lookup that would ask a DNS server.
// Anything refused fails the run, naming what was tried. Test beds point
// the platform's gateway at ClosedAddr themselves (PW_GATEWAY_URL).
package offlinetest

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

var (
	mu   sync.Mutex
	seen = map[string]int{}
)

// tried records an attempt to reach what.
func tried(what string) {
	mu.Lock()
	seen[what]++
	mu.Unlock()
}

// ClosedAddr is a local address nothing listens on: port 9 (discard),
// which no test serves on.
func ClosedAddr() string { return "127.0.0.1:9" }

// Main is os.Exit(Run(m)).
func Main(m *testing.M) { os.Exit(Run(m)) }

// Run runs m's tests offline and is their exit code: 1 where any tried to
// reach another machine.
func Run(m *testing.M) int {
	for k, v := range map[string]string{
		"STUDIO_UPDATE_URL":     "http://" + ClosedAddr(),
		"STUDIO_GITHUB_API_URL": "http://" + ClosedAddr(),
		"STUDIO_GITHUB_RAW_URL": "http://" + ClosedAddr(),
		"PWSTAND_PLATFORM_URL":  "http://" + ClosedAddr(),
	} {
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
	// The default transport, and the platform's clone of it made before
	// this ran, dial only this machine.
	guard(http.DefaultTransport)
	guard(platform.HTTPClient.Transport)
	// A name not in the hosts file is never looked up.
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		// The resolver writes its question to the pipe: the name is read
		// from it, and no answer comes.
		mine, theirs := net.Pipe()
		go func() {
			defer mine.Close()
			var n [2]byte
			if _, err := io.ReadFull(mine, n[:]); err != nil {
				return
			}
			msg := make([]byte, int(n[0])<<8|int(n[1]))
			if _, err := io.ReadFull(mine, msg); err != nil {
				return
			}
			tried("a name lookup of " + questionName(msg))
		}()
		return theirs, nil
	}}
	code := m.Run()
	mu.Lock()
	defer mu.Unlock()
	if len(seen) > 0 {
		var what []string
		for a, n := range seen {
			what = append(what, fmt.Sprintf("%s (%d)", a, n))
		}
		sort.Strings(what)
		fmt.Fprintf(os.Stderr, "FAIL: tests tried to reach another machine: %v\n", what)
		if code == 0 {
			code = 1
		}
	}
	return code
}

// Local reports whether addr (host:port or host) is on this machine.
func Local(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "localhost" || host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// Seen is what was tried so far, for a test of this package.
func Seen() map[string]int {
	mu.Lock()
	defer mu.Unlock()
	out := map[string]int{}
	for k, v := range seen {
		out[k] = v
	}
	return out
}

// Forget clears what was seen, for a test of this package.
func Forget() {
	mu.Lock()
	seen = map[string]int{}
	mu.Unlock()
}

// questionName is the name a DNS query asks about.
func questionName(msg []byte) string {
	var labels []string
	for i := 12; i < len(msg); {
		n := int(msg[i])
		if n == 0 || i+1+n > len(msg) {
			break
		}
		labels = append(labels, string(msg[i+1:i+1+n]))
		i += 1 + n
	}
	if len(labels) == 0 {
		return "a name"
	}
	return strings.Join(labels, ".")
}

// guard makes rt, where it is an *http.Transport, dial only this machine.
func guard(rt http.RoundTripper) {
	t, ok := rt.(*http.Transport)
	if !ok {
		return
	}
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !Local(addr) {
			tried(addr)
			return nil, fmt.Errorf("tests do not leave this machine: %s", addr)
		}
		return dial(ctx, network, addr)
	}
}
