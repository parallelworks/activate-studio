package pwcode

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/testshells"
)

// cluster is a machine whose person's login shell is shell, with a pw of
// theirs that lists contexts as pw prints them, and a pw code daemon as pw
// runs one: named in the process list with its version, which leaves
// nothing of its environment to read, and started with args.
func cluster(t *testing.T, s *Service, shell string, contexts []string, args ...string) (pid int) {
	t.Helper()
	home, bin := t.TempDir(), t.TempDir()
	// What a login shell says as it starts.
	for _, rc := range []string{".cshrc", ".tcshrc", ".zshenv"} {
		os.WriteFile(filepath.Join(home, rc), []byte("echo 'Welcome [to] the cluster'\n"), 0o644)
	}
	os.WriteFile(filepath.Join(bin, "pw"), []byte("#!/bin/sh\n[ \"$1 $2 $3 $4\" = 'context ls -o json' ] && cat "+filepath.Join(home, "contexts")+"\n"), 0o755)
	os.WriteFile(filepath.Join(home, "contexts"), []byte(pwLists(contexts...)), 0o644)
	// Newer than the daemon, as pw leaves it.
	os.MkdirAll(filepath.Join(home, ".config", "pw"), 0o755)
	cred := filepath.Join(home, ".config", "pw", "credentials")
	os.WriteFile(cred, []byte("{}"), 0o600)
	later := time.Now().Add(time.Minute)
	os.Chtimes(cred, later, later)
	exe, _ := os.Executable()
	daemon := exec.Command(exe)
	daemon.Args = append([]string{"/opt/bin/pw", "code[v8.1.2]", "daemon", "run"}, args...)
	daemon.Env = []string{"PWC_SLEEP=1"}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	time.Sleep(100 * time.Millisecond)
	s.processOf = nil
	s.bridges.command = func(resource, key, remote string) *exec.Cmd {
		cmd := exec.Command(shell, "-c", remote)
		cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":" + os.Getenv("PATH")}
		return cmd
	}
	return daemon.Process.Pid
}

const (
	mineJSON   = `{"name":"mine","server":"studio.example","organization":"","isCurrent":true}`
	theirsJSON = `{"name":"theirs","server":"https://other.example","organization":"","isCurrent":false}`
)

// The daemon a cluster normally has, started with no flags by a person's
// own pw code, an older Studio or a later pw, is on the one platform pw
// there is signed in to, whatever shell reads the Studio's command.
func TestClusterDaemonPlatform(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}
	at := daemonAt{resource: "pw://me/cluster-a", key: "k"}
	testshells.Each(t, func(t *testing.T, _, shell string) {
		for _, c := range []struct {
			name     string
			contexts []string
			args     []string
			want     string
		}{
			{"no flags, one platform", []string{mineJSON}, nil, studioHost},
			{"no flags, another platform", []string{theirsJSON}, nil, otherHost},
			{"no flags, two platforms", []string{mineJSON, theirsJSON}, nil, ""},
			{"no flags, not signed in", nil, nil, ""},
			{"--context", []string{mineJSON, theirsJSON}, []string{"--context", "theirs"}, otherHost},
			{"as the Studio starts it", []string{mineJSON, theirsJSON}, []string{"--context", "mine", "--platform-host", studioHost}, studioHost},
		} {
			s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
			pid := cluster(t, s, shell, c.contexts, c.args...)
			seen := &platformSeen{}
			if got := s.daemonHost(context.Background(), at, jsonv.NewObject("pid", float64(pid)), seen); got != c.want || seen.unread {
				out, err := s.readProcess(context.Background(), at, pid)
				t.Errorf("%s: %q, unread %v\n%s%v", c.name, got, seen.unread, out, err)
			}
		}
		// Where pw there is signed in to both, one is started on the Studio's.
		s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
		cluster(t, s, shell, []string{theirsJSON, mineJSON})
		start, err := s.target(context.Background(), at)
		if want := " --context mine --platform-host " + studioHost; err != nil || start.flags != want {
			t.Errorf("target: %q %v", start.flags, err)
		}
	})
}

// A cluster's daemon with no flags takes the person's work, over the
// bridge the Studio reaches it by.
func TestClusterDaemonIsUsed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}
	ctx := context.Background()
	s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
	pid := cluster(t, s, "/bin/sh", []string{mineJSON})
	d := newCheckedDaemon(t, map[string]any{"pid": pid})
	s.SetBridgeSpawn(func(resource, key string) *exec.Cmd {
		exe, _ := os.Executable()
		cmd := exec.Command(exe, "-test.run=TestHelperSocketBridge")
		cmd.Env = append(os.Environ(), "PWC_BRIDGE="+d.sock)
		return cmd
	})
	c := s.Remote("pw://me/cluster-a", "k")
	if _, err := CreateSession(ctx, c, jsonv.NewObject("workspace", "/w")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(ctx, http.MethodPost, "/v1/sessions/s1/messages", map[string]string{"text": "hi"}, 0); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.asked(), ", "); got != "POST /v1/sessions, POST /v1/sessions/s1/messages" {
		t.Fatal(got)
	}
}

// TestHelperSocketBridge is `pw ssh <cluster> pw code daemon proxy`: its
// stdio is the daemon's socket.
func TestHelperSocketBridge(t *testing.T) {
	sock := os.Getenv("PWC_BRIDGE")
	if sock == "" {
		t.Skip("a helper")
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		os.Exit(1)
	}
	go io.Copy(os.Stdout, conn)
	io.Copy(conn, os.Stdin)
	os.Exit(0)
}

// pw ssh to a cluster may reach another of its login nodes than the one
// the daemon is on, where its process is not: it is asked again.
func TestClusterLoginNodes(t *testing.T) {
	ctx := context.Background()
	at := daemonAt{resource: "pw://me/cluster-a", key: "k"}
	st := jsonv.NewObject("pid", 77.0, "hostname", "login2")
	found := "\npw-code-process\nnode login2\nuid 5\nme 5\nargs pw code[v8.1.2] daemon run\ncontexts\n" + pwLists(mineJSON) + "\n"
	other := "\npw-code-process\nnode login1\nuid \nargs \nme 5\ncontexts\n" + pwLists(mineJSON) + "\n"
	for _, c := range []struct {
		answers []string
		want    string
		reads   int
	}{
		{[]string{other, other, found}, studioHost, 3},
		{[]string{other, other, other, other, found}, "", nodeTries},
		// On its own node, it is just not there.
		{[]string{strings.ReplaceAll(other, "login1", "login2"), found}, "", 1},
	} {
		s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
		reads := 0
		s.processOf = func(daemonAt, int) (string, error) { reads++; return c.answers[reads-1], nil }
		if got := s.daemonHost(ctx, at, st, &platformSeen{}); got != c.want || reads != c.reads {
			t.Errorf("%q after %d", got, reads)
		}
	}
}

// A platform an older pw's status names, where it serves a newer pw, is
// the daemon's.
func TestStatusNamesTheUpdatesPlatform(t *testing.T) {
	s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
	s.processOf = func(daemonAt, int) (string, error) {
		return "uid 5\nme 5\nargs pw code[v8.1.2] daemon run\ncontexts\n" + pwLists(mineJSON) + "\n", nil
	}
	at := daemonAt{resource: "pw://me/cluster-a", key: "k"}
	with := func(host string) error {
		return s.allowed(context.Background(), at, jsonv.NewObject("pid", 77.0, "update", jsonv.NewObject("host", host)))
	}
	if err := with(studioHost); err != nil {
		t.Fatal(err)
	}
	if pe := OnAnotherPlatform(with(otherHost)); pe == nil || pe.Daemon != otherHost {
		t.Fatal(pe)
	}
	// It says nothing of one the process does not tell.
	s.processOf = func(daemonAt, int) (string, error) { return "", errors.New("no process") }
	if pe := OnAnotherPlatform(s.allowed(context.Background(), at, jsonv.NewObject("pid", 78.0, "update", jsonv.NewObject("host", studioHost)))); pe == nil || pe.Daemon != "" {
		t.Fatal(pe)
	}
}
