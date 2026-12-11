//go:build !windows

package remote

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// socketsFolder is a folder under /tmp: a socket's path must be short, and
// the temporary folder on macOS is long.
func socketsFolder(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "studio-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func modeFolder(t *testing.T, dir, name string, mode os.FileMode) string {
	t.Helper()
	d := filepath.Join(dir, name)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(d, mode)
	return d
}

// A data folder too long for a socket, as under a long macOS user name.
func longDataFolder(short string) string {
	return filepath.Join(short, "Users", "firstname.lastname.example", "Library", "Application Support", "ACTIVATE Studio", "index")
}

// controlArgs as a Studio with this data folder and environment gives them.
func controlArgs(t *testing.T, indexBase string, env map[string]string) []string {
	t.Helper()
	p := New(Options{Getenv: func(k string) string { return env[k] }, IndexBase: indexBase})
	t.Cleanup(p.Shutdown)
	return p.ControlArgs(SSHHost{Destination: "me@host", Port: 2222})
}

func socketOf(args []string) string {
	return strings.TrimSuffix(strings.TrimPrefix(args[3], `ControlPath="`), `"`)
}

// sshConfig is what ssh makes of these arguments: -G prints it and stops.
func sshConfig(t *testing.T, args []string, port int, dest string) string {
	t.Helper()
	argv := append(append([]string{"-G", "-F", "/dev/null"}, args...), "-p", strconv.Itoa(port), dest)
	out, err := exec.Command("ssh", argv...).Output()
	if err != nil {
		t.Fatalf("ssh -G: %v", err)
	}
	return string(out)
}

// permOf is a folder's own mode bits, or 0 when it is not there.
func permOf(p string) os.FileMode {
	st, err := os.Lstat(p)
	if err != nil {
		return 0
	}
	return st.Mode().Perm()
}

func needSSH(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}
}

func TestTheSocketGoesInTheRuntimeFolder(t *testing.T) {
	short := socketsFolder(t)
	long := longDataFolder(short)
	if n := len(filepath.Join(long, "ssh", strings.Repeat("x", 12))); n <= 90 {
		t.Fatalf("the data folder is not too long for a socket: %d", n)
	}
	run := modeFolder(t, short, "run time", 0o700)
	args := controlArgs(t, long, map[string]string{"XDG_RUNTIME_DIR": run})
	sock := socketOf(args)
	if want := []string{"-o", "ControlMaster=auto", "-o", `ControlPath="` + sock + `"`, "-o", "ControlPersist=600"}; !slices.Equal(args, want) {
		t.Fatalf("args %q", args)
	}
	if filepath.Dir(sock) != filepath.Join(run, "activate-studio") {
		t.Errorf("socket %s", sock)
	}
	// ssh's %C where the folder leaves room for it; a 12-character name otherwise.
	if !regexp.MustCompile(`^(?:%C|[0-9a-f]{12})$`).MatchString(filepath.Base(sock)) {
		t.Errorf("socket name %s", filepath.Base(sock))
	}
	if m := permOf(filepath.Dir(sock)); m != 0o700 {
		t.Errorf("the socket folder is not the user's alone: %v", m)
	}

	needSSH(t)
	conf := sshConfig(t, args, 2222, "me@host")
	if !regexp.MustCompile(`(?m)^controlmaster auto$`).MatchString(conf) || !regexp.MustCompile(`(?m)^controlpersist 600$`).MatchString(conf) {
		t.Errorf("ssh read:\n%s", conf)
	}
	path := regexp.QuoteMeta(sock)
	if filepath.Base(sock) == "%C" {
		path = regexp.QuoteMeta(filepath.Dir(sock)) + "/[0-9a-f]{40}"
	}
	if !regexp.MustCompile(`(?m)^controlpath ` + path + `$`).MatchString(conf) {
		t.Errorf("ssh's socket is not %s:\n%s", sock, conf)
	}
}

func TestWithoutARuntimeFolderTheSocketGoesInTmp(t *testing.T) {
	short := socketsFolder(t)
	long := longDataFolder(short)
	uid := os.Getuid()
	tmp := "/tmp/activate-studio-" + strconv.Itoa(uid)
	if _, err := os.Lstat(tmp); err != nil {
		// Made here as the Studio would make it; removed after when empty.
		t.Cleanup(func() { os.Remove(tmp) })
	}
	if got := filepath.Dir(socketOf(controlArgs(t, long, nil))); got != tmp {
		t.Errorf("without a runtime folder: %s", got)
	}
	run := modeFolder(t, short, "linked", 0o700)
	if err := os.Symlink(modeFolder(t, short, "elsewhere", 0o700), filepath.Join(run, "activate-studio")); err != nil {
		t.Fatal(err)
	}
	if got := filepath.Dir(socketOf(controlArgs(t, long, map[string]string{"XDG_RUNTIME_DIR": run}))); got != tmp {
		t.Errorf("with a link in the runtime folder: %s", got)
	}
	if st, err := os.Lstat(tmp); err != nil || !st.IsDir() || !ownedBy(st, uid) || st.Mode().Perm() != 0o700 {
		t.Errorf("%s is not the user's alone: %v", tmp, err)
	}
	if got := controlArgs(t, long, map[string]string{"STUDIO_SSH_SHARE": "0"}); len(got) != 0 {
		t.Errorf("sharing off: %q", got)
	}
}

func TestASocketFolderNotTheUsersAloneIsPassedOver(t *testing.T) {
	short := socketsFolder(t)
	uid := os.Getuid()
	good := modeFolder(t, short, "good", 0o700)
	link := filepath.Join(short, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	open := modeFolder(t, short, "open", 0o755)
	long := filepath.Join(short, strings.Repeat("x", 80))
	for _, c := range []struct {
		why  string
		dirs []string
		uid  int
	}{
		{"a link, even to a good folder", []string{link}, uid},
		{"mode 755", []string{open}, uid},
		{"owned by another user", []string{good}, uid + 1},
		{"a shared folder", []string{"/tmp"}, uid},
		{"too long for a socket", []string{long}, uid},
	} {
		if got := SocketDir(c.dirs, c.uid); got != "" {
			t.Errorf("%s: %s", c.why, got)
		}
	}
	if m := permOf(open); m != 0o755 {
		t.Errorf("the open folder was changed to %v", m)
	}
	if _, err := os.Stat(long); err == nil {
		t.Error("the long folder was made")
	}
	// In order, down to the data folder, which is made when missing.
	data := filepath.Join(short, "data", "ssh")
	if got := SocketDir([]string{link, open, long, data}, uid); got != data {
		t.Errorf("in order: %s", got)
	}
	if m := permOf(data); m != 0o700 {
		t.Errorf("the data folder: %v", m)
	}
	if got := SocketDir([]string{link, open, long}, uid); got != "" {
		t.Errorf("none will do: %s", got)
	}
}

// A socket left by a master that died is cleared by the next ssh, which
// then connects on its own.
func TestADeadMastersSocketIsCleared(t *testing.T) {
	needSSH(t)
	short := socketsFolder(t)
	args := controlArgs(t, longDataFolder(short), map[string]string{"XDG_RUNTIME_DIR": modeFolder(t, short, "stale", 0o700)})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	var sock string
	for _, line := range strings.Split(sshConfig(t, args, port, "me@127.0.0.1"), "\n") {
		if p, ok := strings.CutPrefix(line, "controlpath "); ok {
			sock = p
		}
	}
	if sock == "" {
		t.Fatal("ssh names no socket")
	}
	// A master killed outright leaves its socket with nothing listening.
	u, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	u.SetUnlinkOnClose(false)
	u.Close()
	if st, err := os.Lstat(sock); err != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("no socket left: %v", err)
	}
	argv := append(append([]string{"-F", "/dev/null", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5"}, args...), "-p", strconv.Itoa(port), "me@127.0.0.1", "true")
	cmd := exec.Command("ssh", argv...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err = cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 255 || !strings.Contains(stderr.String(), "Connection refused") {
		t.Errorf("ssh: %v %s", err, stderr.String())
	}
	if regexp.MustCompile(`(?i)control ?socket|controlpath`).MatchString(stderr.String()) {
		t.Errorf("ssh complained of the socket: %s", stderr.String())
	}
	if _, err := os.Lstat(sock); err == nil {
		t.Error("the dead master's socket is still there")
	}
}
