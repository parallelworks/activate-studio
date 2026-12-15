package pwcode

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// What ioreg answers on a Mac, cut short.
const ioregOut = `+-o J316sAP  <class IOPlatformExpertDevice, id 0x100000229, registered, matched, active, busy 0 (0 ms), retain 38>
    {
      "compatible" = <"J316sAP","MacBookPro18,1","AppleARM">
      "IOPlatformUUID" = "0A1B2C3D-4E5F-6071-8293-A4B5C6D7E8F9"
      "IOPlatformSerialNumber" = "X0X0X0X0X0"
    }
`

// The first six bytes of that UUID's SHA-256 (printf %s UUID | sha256sum).
const ioregKey = "mac-d7d1353fbc64"

func TestHostKey(t *testing.T) {
	says := func(out string, err error) func() ([]byte, error) {
		return func() ([]byte, error) { return []byte(out), err }
	}
	for _, c := range []struct {
		name, goos string
		ioreg      func() ([]byte, error)
		want       string
	}{
		{"a Mac's hardware UUID", "darwin", says(ioregOut, nil), ioregKey},
		{"a Mac whose ioreg fails", "darwin", says("", errors.New("exit status 1")), "Mac.local"},
		{"a Mac whose ioreg names no UUID", "darwin", says(`"model" = "x"`, nil), "Mac.local"},
		{"a UUID that is empty", "darwin", says(`"IOPlatformUUID" = ""`, nil), "Mac.local"},
		{"a UUID cut off", "darwin", says(`"IOPlatformUUID" = "0A1B`, nil), "Mac.local"},
		{"elsewhere, the hostname", "linux", func() ([]byte, error) { t.Error("ioreg was run off macOS"); return nil, nil }, "Mac.local"},
	} {
		if got := hostKey(c.goos, c.ioreg, "Mac.local"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// onMachine has the pw CLI name its files key on a machine called host.
// Short names keep the sockets' paths within a socket's limit.
func onMachine(t *testing.T, key, host string) {
	t.Helper()
	wasKey, wasHost := HostKey, hostName
	HostKey, hostName = func() string { return key }, func() string { return host }
	t.Cleanup(func() { HostKey, hostName = wasKey, wasHost })
}

func TestSocketPaths(t *testing.T) {
	// An absolute folder of this system's (on Windows "/st" is not one).
	st := t.TempDir()
	s := New(newPlatform(t, map[string]string{"XDG_STATE_HOME": st}))
	byHost := filepath.Join(st, "pw", "code-Mac.local.sock")
	onMachine(t, ioregKey, "Mac.local")
	if got := s.SocketPaths(); !slices.Equal(got, []string{filepath.Join(st, "pw", "code-"+ioregKey+".sock"), byHost}) {
		t.Fatal(got)
	}
	onMachine(t, "Mac.local", "Mac.local")
	if got := s.SocketPaths(); !slices.Equal(got, []string{byHost}) {
		t.Fatal(got)
	}
	s = New(newPlatform(t, map[string]string{"XDG_STATE_HOME": st, "PW_CODE_SOCKET": "/my.sock"}))
	if got := s.SocketPaths(); !slices.Equal(got, []string{"/my.sock"}) {
		t.Fatal(got)
	}
}

// The daemon answers on the socket its CLI names by the hardware or, an
// older CLI's, by the hostname, whatever else is left in the folder.
func TestDaemonOnEitherSocket(t *testing.T) {
	serving := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { send(w, 200, map[string]any{"name": name}) })
	}
	setup := func(t *testing.T) (s *Service, byKey, byHost string) {
		dir, err := os.MkdirTemp("", "pwk")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		if err := os.Mkdir(filepath.Join(dir, "pw"), 0o700); err != nil {
			t.Fatal(err)
		}
		onMachine(t, "mac-k", "Mac")
		s = New(newPlatform(t, map[string]string{"XDG_STATE_HOME": dir}))
		at := s.SocketPaths()
		return s, at[0], at[1]
	}
	asked := func(t *testing.T, s *Service) string {
		t.Helper()
		v, err := s.Local().Call(context.Background(), "GET", "/v1/status", nil, 0)
		if err != nil {
			return err.Error()
		}
		o, err := obj(v, nil)
		if err != nil {
			t.Fatal(err)
		}
		name, _ := o.Get("name")
		return name.(string)
	}
	// A socket file with nothing behind it, as a killed daemon leaves.
	abandon := func(t *testing.T, sock string) {
		t.Helper()
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		l.(*net.UnixListener).SetUnlinkOnClose(false)
		l.Close()
	}
	t.Run("the hardware's", func(t *testing.T) {
		s, byKey, byHost := setup(t)
		pwcodetest.Listen(t, byHost, serving("older"))
		pwcodetest.Listen(t, byKey, serving("newer"))
		if got := asked(t, s); got != "newer" {
			t.Fatal(got)
		}
	})
	t.Run("the hostname's", func(t *testing.T) {
		s, _, byHost := setup(t)
		pwcodetest.Listen(t, byHost, serving("older"))
		if got := asked(t, s); got != "older" {
			t.Fatal(got)
		}
	})
	t.Run("the hostname's past one left behind", func(t *testing.T) {
		s, byKey, byHost := setup(t)
		abandon(t, byKey)
		pwcodetest.Listen(t, byHost, serving("older"))
		if got := asked(t, s); got != "older" {
			t.Fatal(got)
		}
	})
	t.Run("one started later", func(t *testing.T) {
		s, byKey, byHost := setup(t)
		abandon(t, byHost)
		if got := asked(t, s); got != "pw code daemon unreachable: ENOENT" {
			t.Fatal(got)
		}
		pwcodetest.Listen(t, byKey, serving("newer"))
		if got := asked(t, s); got != "newer" {
			t.Fatal(got)
		}
	})
}
