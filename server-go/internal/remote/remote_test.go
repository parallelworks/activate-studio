package remote

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// localPool runs every session on this host in bash, as the Node tests'
// setRemoteSpawn seam does; a site named "nobash*" has a login that runs
// only what it is given through sh with no bash.
func localPool(t *testing.T, env map[string]string) *Pool {
	t.Helper()
	get := func(k string) string { return env[k] }
	p := New(Options{Getenv: get, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		if strings.Contains(site, "nobash") {
			// The forced command: only gufi_query passes; the loop is refused.
			return exec.Command("sh", "-c", `case "$0" in gufi_query*) echo "gufi_query 0.8" ;; *) echo "only gufi_query is allowed" >&2; exit 1 ;; esac`, command)
		}
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	return p
}

func TestRunCarriesArgumentsUnquoted(t *testing.T) {
	p := localPool(t, nil)
	args := []string{"printf", "%s|", "a b", "it's", "$HOME", "", "x;y", "naïve\n"}
	r, err := p.Run(context.Background(), "cluster", "k", args, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// The loop decodes each argument through $(...), which drops its
	// trailing newlines, as Node's loop does.
	if want := "a b|it's|$HOME||x;y|naïve|"; r.Stdout != want || r.Code != 0 {
		t.Fatalf("got %q code %d, want %q", r.Stdout, r.Code, want)
	}
	r, err = p.Run(context.Background(), "cluster", "k", []string{"sh", "-c", "echo oops >&2; exit 3"}, 10*time.Second)
	if err != nil || r.Code != 3 || strings.TrimSpace(r.Stderr) != "oops" {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestPoolRunsSideBySide(t *testing.T) {
	p := localPool(t, nil)
	// A barrier on disk: each run marks itself and waits until all three
	// have, so the runs pass only if they are open at the same time. Run
	// one after another, the first waits out its bound and fails.
	dir := t.TempDir()
	barrier := `touch "$0/$1"; i=0; while [ "$(ls "$0" | wc -l)" -lt 3 ]; do i=$((i+1)); [ $i -gt 600 ] && exit 9; sleep 0.05; done`
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := p.Run(context.Background(), "c", "k", []string{"sh", "-c", barrier, dir, strconv.Itoa(i)}, 60*time.Second)
			if err != nil {
				t.Error(err)
			} else if r.Code != 0 {
				t.Errorf("run %d did not see the other two at the same time (code %d)", i, r.Code)
			}
		}()
	}
	wg.Wait()
	p.mu.Lock()
	n := len(p.channels[channelID("c", "k")])
	p.mu.Unlock()
	if n != 3 {
		t.Fatalf("%d sessions, want 3", n)
	}
}

func TestTimeoutDropsTheSession(t *testing.T) {
	p := localPool(t, nil)
	_, err := p.Run(context.Background(), "c", "k", []string{"sleep", "5"}, 300*time.Millisecond)
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 504 || !strings.Contains(ae.Message, "did not answer in 0 seconds") {
		t.Fatalf("got %v", err)
	}
	r, err := p.Run(context.Background(), "c", "k", []string{"echo", "again"}, 10*time.Second)
	if err != nil || r.Stdout != "again\n" {
		t.Fatalf("after a timeout: %+v %v", r, err)
	}
}

func TestRefusedLoopMarksTheHostDirect(t *testing.T) {
	p := localPool(t, nil)
	site := "ssh://me@nobash"
	r, err := p.Run(context.Background(), site, "", []string{"gufi_query", "--version"}, 10*time.Second)
	if err != nil || !strings.Contains(r.Stdout, "gufi_query 0.8") {
		t.Fatalf("query tool on a direct host: %+v %v", r, err)
	}
	if !p.IsDirect(site, "") {
		t.Fatal("not marked direct")
	}
	if p.IsDirect(site, "another-key") {
		t.Fatal("marked direct for another account's sessions")
	}
	_, err = p.Run(context.Background(), site, "", []string{"cat", "/etc/hostname"}, 10*time.Second)
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 409 || ae.Message != NoShell(site) {
		t.Fatalf("got %v", err)
	}
	if n := p.CPUs(context.Background(), site, ""); n != 4 {
		t.Fatalf("cpus on a direct host %d", n)
	}
}

func TestThreadsAndCPUs(t *testing.T) {
	p := localPool(t, map[string]string{})
	n := p.CPUs(context.Background(), "c", "k")
	if n < 1 {
		t.Fatal(n)
	}
	if th := p.Threads(context.Background(), "c", "k"); th != min(n, 16) {
		t.Fatalf("threads %d cpus %d", th, n)
	}
	q := localPool(t, map[string]string{"STUDIO_REMOTE_THREADS": "300"})
	if th := q.Threads(context.Background(), "c", "k"); th != 256 {
		t.Fatal(th)
	}
}

func TestRunOnceStdinAndSSHFailure(t *testing.T) {
	p := localPool(t, nil)
	r, err := p.RunOnce(context.Background(), "c", "k", []string{"cat"}, 10*time.Second, strings.NewReader("in\n"))
	if err != nil || r.Stdout != "in\n" {
		t.Fatalf("%+v %v", r, err)
	}
	q := New(Options{Getenv: func(string) string { return "" }, Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("sh", "-c", "echo 'ssh: Could not resolve hostname x' >&2; exit 255")
	}})
	defer q.Shutdown()
	_, err = q.RunOnce(context.Background(), "ssh://me@x", "", []string{"true"}, 10*time.Second, nil)
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 502 || ae.Message != "me@x: ssh: Could not resolve hostname x" {
		t.Fatalf("got %v", err)
	}
}

func TestExecutorThroughRunner(t *testing.T) {
	p := localPool(t, nil)
	rs := &Runners{Pool: p}
	dir := t.TempDir()
	tool := dir + "/gufi_query"
	os.WriteFile(tool, []byte("#!/bin/sh\nprintf '%s ' \"$@\"\n"), 0o755)
	res, err := rs.For("c", "k", dir).Run(context.Background(), gufi.Command{Tool: gufi.ToolQuery, Args: []string{"-n", "40", "-E", "SELECT 'a b';"}})
	if err != nil || string(res.Stdout) != "-n 40 -E SELECT 'a b'; " {
		t.Fatalf("%q %v", res.Stdout, err)
	}
}

func TestSSHSiteRoundTrip(t *testing.T) {
	site, err := SSHSite("me@box", 2222, []string{"-J", "me@jump", "-o", "ConnectTimeout=5"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := ParseSSHSite(site)
	if err != nil || h.Destination != "me@box" || h.Port != 2222 || strings.Join(h.Options, " ") != "-J me@jump -o ConnectTimeout=5" {
		t.Fatalf("%s %+v %v", site, h, err)
	}
	if SiteName(site) != "me@box:2222" {
		t.Fatal(SiteName(site))
	}
	if _, err := SSHSite("me@box", 22, []string{"-p", "23"}); err == nil {
		t.Fatal("port given twice")
	}
	for _, bad := range []string{"-o ProxyCommand=nc", "-X", "-o BatchMode=no", "-p 0", `-i "x"`} {
		if _, err := ParseSSHOptions(bad); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
}

// Requests made at once on one session each get their own answer: the
// order they are queued in is the order they are written in.
func TestConcurrentRunsGetTheirOwnAnswers(t *testing.T) {
	p := localPool(t, map[string]string{"STUDIO_REMOTE_SESSIONS": "1"})
	ctx := context.Background()
	if _, err := p.Run(ctx, "cluster", "k", []string{"true"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 20; round++ {
		var wg sync.WaitGroup
		errs := make(chan string, 16)
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				want := strconv.Itoa(round*100 + i)
				r, err := p.Run(ctx, "cluster", "k", []string{"echo", want}, 10*time.Second)
				if err != nil || strings.TrimSpace(r.Stdout) != want {
					errs <- want + " got " + strings.TrimSpace(r.Stdout)
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Fatal(e)
		}
	}
}

// Subsystem is ssh -s with every option a site's other calls use.
func TestSubsystem(t *testing.T) {
	env := map[string]string{"STUDIO_SSH_SHARE": "0"}
	p := New(Options{Getenv: func(k string) string { return env[k] }, IndexBase: t.TempDir()})
	defer p.Shutdown()
	site, err := SSHSite("drop@files.example.com", 2222, []string{"-i", "/keys/drop", "-o", "IdentitiesOnly=yes"})
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := p.Subsystem(site, "sftp")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(cmd.Args, " ")
	want := "ssh -T -i /keys/drop -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=30 -o Compression=yes -s -p 2222 drop@files.example.com sftp"
	if got != want {
		t.Fatalf("argv\n got %s\nwant %s", got, want)
	}
	if _, err := p.Subsystem("gpu-cluster", "sftp"); err == nil {
		t.Fatal("a pw ssh site has no subsystem")
	}
}

// An ssh error already names its destination; the site's name is not put
// before it again.
func TestSiteSaidNamesTheSiteOnce(t *testing.T) {
	for _, c := range []struct{ site, said, want string }{
		{SSHScheme + "me@host", "me@host: Permission denied (publickey).", "me@host: Permission denied (publickey)."},
		{SSHScheme + "me@host:2222", "me@host: Permission denied (publickey).", "me@host: Permission denied (publickey)."},
		{SSHScheme + "me@host", "Connection refused", "me@host: Connection refused"},
		{SSHScheme + "me@host:2222", "Connection refused", "me@host:2222: Connection refused"},
		{"cluster-a", "the ssh connection failed", "cluster-a: the ssh connection failed"},
	} {
		if got := siteSaid(c.site, c.said); got != c.want {
			t.Errorf("siteSaid(%q, %q) = %q, want %q", c.site, c.said, got, c.want)
		}
	}
}

// running says whether a process whose command line is exactly cmd runs.
func running(cmd string) bool {
	return exec.Command("pgrep", "-f", "^"+regexp.QuoteMeta(cmd)+"$").Run() == nil
}

// gone waits a few seconds for the process running cmd to end.
func gone(t *testing.T, cmd string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); running(cmd); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%q still runs on the host", cmd)
		}
	}
}

// A command given up on after it has run a while is stopped on the host:
// its session ends, and the loop stops what it runs when its input closes.
// The next request gets a new session. One given up on at once finishes
// there and leaves the session as it was.
func TestStoppingACommandEndsItOnTheHost(t *testing.T) {
	saved := stopAfter
	stopAfter = 300 * time.Millisecond
	t.Cleanup(func() { stopAfter = saved })
	p := localPool(t, map[string]string{"STUDIO_REMOTE_SESSIONS": "1"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(time.Second, cancel)
	if _, err := p.Run(ctx, "cluster", "k", []string{"sleep", "41.25"}, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped: %v", err)
	}
	gone(t, "sleep 41.25")
	if r, err := p.Run(context.Background(), "cluster", "k", []string{"echo", "after"}, 10*time.Second); err != nil || strings.TrimSpace(r.Stdout) != "after" {
		t.Fatalf("after a stop: %+v %v", r, err)
	}

	quick, cancelQuick := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancelQuick)
	if _, err := p.Run(quick, "cluster", "k", []string{"sleep", "0.6"}, 10*time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("given up on at once: %v", err)
	}
	p.mu.Lock()
	n := len(p.channels[channelID("cluster", "k")])
	p.mu.Unlock()
	if n != 1 {
		t.Fatalf("a request given up on at once ended its session: %d sessions", n)
	}
	if r, err := p.Run(context.Background(), "cluster", "k", []string{"echo", "same"}, 10*time.Second); err != nil || strings.TrimSpace(r.Stdout) != "same" {
		t.Fatalf("after a quick cancel: %+v %v", r, err)
	}
}

// A command that outlives its timeout no longer runs on after its session
// is dropped.
func TestTimeoutEndsTheCommandOnTheHost(t *testing.T) {
	p := localPool(t, nil)
	if _, err := p.Run(context.Background(), "cluster", "k", []string{"sleep", "42.75"}, time.Second); err == nil || !strings.Contains(err.Error(), "did not answer in 1 second") {
		t.Fatalf("timeout: %v", err)
	}
	gone(t, "sleep 42.75")
}
