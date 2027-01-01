package pwcode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// The pw CLI names its daemon's files (socket, log) after the machine, as
// its state directory can be a home shared by a cluster's nodes. Off macOS
// that name is the hostname. A Mac's hostname changes with the network it
// is on, so there the CLI (its host_key.go, since v7.140) uses a hash of the
// hardware UUID, and an older CLI the hostname. Only file names go by it:
// the hostname a daemon reports, and the ones the platform lists, are
// hostnames still.

// HostKey is the name this machine's pw CLI gives its daemon's files,
// resolved once per process.
var HostKey = sync.OnceValue(func() string { return hostKey(runtime.GOOS, ioreg, hostName()) })

func hostKey(goos string, ioreg func() ([]byte, error), host string) string {
	if goos == "darwin" {
		if out, err := ioreg(); err == nil {
			if key, ok := hardwareKey(out); ok {
				return key
			}
		}
	}
	return host
}

// ioreg is macOS's record of the machine, which names its hardware UUID.
func ioreg() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
}

// hardwareKey is the CLI's key for the Mac ioreg's answer is of.
func hardwareKey(out []byte) (string, bool) {
	_, rest, ok := bytes.Cut(out, []byte(`"IOPlatformUUID" = "`))
	if !ok {
		return "", false
	}
	uuid, _, ok := bytes.Cut(rest, []byte(`"`))
	if !ok || len(uuid) == 0 {
		return "", false
	}
	sum := sha256.Sum256(uuid)
	return "mac-" + hex.EncodeToString(sum[:6]), true
}

// hostName is the hostname now, "local" where there is none, as the CLI
// has it; tests replace it.
var hostName = func() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return "local"
	}
	return host
}

// SocketPaths is where this host's daemon may listen: PW_CODE_SOCKET
// alone where it is set, else $XDG_STATE_HOME/pw/code-<HostKey>.sock, then
// the one an older CLI names after the hostname where that differs.
func (s *Service) SocketPaths() []string {
	if v := s.p.Getenv("PW_CODE_SOCKET"); v != "" {
		return []string{v}
	}
	state := s.stateHome()
	path := func(key string) string { return filepath.Join(state, "pw", "code-"+key+".sock") }
	key, host := HostKey(), hostName()
	if key == host {
		return []string{path(key)}
	}
	return []string{path(key), path(host)}
}

// dial connects to this host's daemon: the first of SocketPaths something
// listens on, else the error of the first, the CLI's own. A socket file a
// daemon left behind is passed over, as the CLI does; any other failure is
// the daemon's.
func (s *Service) dial(ctx context.Context) (net.Conn, error) {
	var first error
	for _, path := range s.SocketPaths() {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
		if err == nil {
			return conn, nil
		}
		if !errors.Is(err, fs.ErrNotExist) && !isRefused(err) {
			return nil, err
		}
		// No socket file at all is ENOENT, as the CLI says it, also where
		// Windows answers a missing path as refused.
		if _, serr := os.Stat(path); errors.Is(serr, fs.ErrNotExist) && !errors.Is(err, fs.ErrNotExist) {
			err = &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", syscall.ENOENT)}
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// transport is for a request of route to this host's daemon, or with at to
// one of the two, on a connection of its own that closes with the answer's
// body. One that carries the person's work goes only to a daemon on the
// Studio's platform (dialCheckedAt). used is which daemon it went to.
func (s *Service) transport(at place, route string) (tr *http.Transport, used func() place) {
	var went atomic.Int32
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var conn net.Conn
		var err error
		to := at
		if at == routed {
			conn, to, err = s.dialFor(ctx, sessionOf(route))
		} else if !openRoute(route) {
			conn, err = s.dialCheckedAt(ctx, at)
		}
		// What asks nothing of the daemon's platform goes to it anyway,
		// unless the daemon took the connection and did not answer its
		// status on it (silent.go): asking again would wait as long.
		if conn == nil && openRoute(route) && !timedOut(err) && !keptSilent(err) {
			if at == routed {
				to = accounts
			}
			conn, err = s.dialAt(ctx, to)
		}
		went.Store(int32(to))
		if err != nil && notRunning(err) {
			// No daemon took the connection: nothing of the request went
			// out (NotSent).
			err = &notReached{err}
		}
		return conn, err
	}
	return &http.Transport{DialContext: dial, DisableKeepAlives: true}, func() place { return place(went.Load()) }
}
