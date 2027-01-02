package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// commandLines is every process's command line on this machine that this
// account can read, as ps shows them to every account.
func commandLines(t *testing.T) []string {
	t.Helper()
	ms, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	var out []string
	for _, m := range ms {
		b, err := os.ReadFile(m)
		if err == nil && len(b) > 0 {
			out = append(out, strings.ReplaceAll(string(b), "\x00", " "))
		}
	}
	return out
}

// Values a reading as the person is made by reach the command as files in
// the session's own folder, which only the person's account may open, and
// no process's command line or environment holds them while it runs. A
// value past the 128 KiB Linux allows an environment value comes whole,
// bytes the shell cannot hold included, and the files go when the command
// ends.
func TestHiddenValuesAreInNoCommandLine(t *testing.T) {
	if _, err := os.Stat("/proc/self/cmdline"); err != nil {
		t.Skip("no /proc here")
	}
	p := localPool(t, nil)
	ctx := AsPersonReading(context.Background())
	// Made at run time, so no other command line here holds it.
	mark := fmt.Sprintf("q%dv", time.Now().UnixNano())
	big := strings.Repeat(mark+" big ", 20000) + "\x00\xff end"
	values := []string{mark + " it's \"quoted\"", "line one\n" + mark, big}
	// The command runs until the test has looked at it, however long its
	// start takes on a loaded machine.
	release := filepath.Join(t.TempDir(), "release")
	done := make(chan Result, 1)
	go func() {
		r, err := p.RunHidden(ctx, "cluster", "k", []string{"bash", "-c", `for f in "$STUDIO_HF1" "$STUDIO_HF2" "$STUDIO_HF3"; do d=${f%/*}; printf '%s %s %s|' "$(stat -c %a "$d")" "$(stat -c %a "$f")" "$(od -An -tx1 "$f" | tr -d ' \n' | sha256sum | cut -c1-16)"; done; printf '%s' "$STUDIO_HF1" >&2; while [ ! -e "$0" ]; do sleep 0.05; done`, release}, values, 60*time.Second)
		if err != nil {
			t.Error(err)
		}
		done <- r
	}()
	// Looked at until it has been seen running and looked at four times
	// more, for at most 30 s.
	seen, after := false, 0
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && after < 4; time.Sleep(50 * time.Millisecond) {
		if seen {
			after++
		}
		for _, l := range commandLines(t) {
			if strings.Contains(l, mark) {
				t.Fatalf("a command line holds a hidden value: %.200q", l)
			}
			if strings.Contains(l, release) {
				seen = true
			}
		}
		ms, _ := filepath.Glob("/proc/[0-9]*/environ")
		for _, m := range ms {
			if b, err := os.ReadFile(m); err == nil && strings.Contains(string(b), mark) {
				t.Fatalf("an environment holds a hidden value: %s", m)
			}
		}
	}
	os.WriteFile(release, nil, 0o600)
	if !seen {
		t.Fatal("the command was not seen running")
	}
	r := <-done
	want := ""
	for _, v := range values {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%x", v)))
		want += "700 600 " + fmt.Sprintf("%x", sum)[:16] + "|"
	}
	if r.Stdout != want {
		t.Fatalf("got %q, want %q", r.Stdout, want)
	}
	f := strings.TrimSpace(r.Stderr)
	if home, _ := os.UserHomeDir(); f == "" || (home != "" && strings.HasPrefix(f, home+"/")) {
		t.Fatalf("the values' file: %q", f)
	}
	if _, err := os.Stat(f); err == nil {
		t.Fatalf("%s outlived the command", f)
	}
	if _, err := p.RunHidden(context.Background(), "cluster", "k", []string{"true"}, values, time.Second); err == nil {
		t.Fatal("hidden values outside a reading as the person")
	}
}

// Where mktemp fails, the session's folder is made new, closed to other
// accounts, or there is no session: a folder of that name someone made
// first is never used.
func TestAPersonsSessionFolderIsTheirsOrNone(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "mktemp"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
	tmp := filepath.Join(dir, "tmp")
	os.MkdirAll(tmp, 0o755)
	pool := func(tmpdir string) *Pool {
		p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
			c := exec.Command("bash", "-c", command)
			c.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "TMPDIR="+tmpdir)
			return c
		}})
		t.Cleanup(p.Shutdown)
		return p
	}
	ctx := AsPersonReading(context.Background())
	r, err := pool(tmp).RunHidden(ctx, "cluster", "k", []string{"bash", "-c", `stat -c %a "${STUDIO_HF1%/*}"; ls "${STUDIO_HF1%/*}/.." | grep -c studio-loop`}, []string{"x"}, 10*time.Second)
	if err != nil || r.Stdout != "700\n1\n" {
		t.Fatalf("the fallback folder: %+v %v", r, err)
	}
	shut := filepath.Join(dir, "shut")
	os.MkdirAll(shut, 0o555)
	if _, err := pool(shut).RunHidden(ctx, "cluster", "k", []string{"true"}, []string{"x"}, 5*time.Second); err == nil {
		t.Fatal("a session without its own folder")
	}
}

// A reading as the person past its time limit ends on the host, where the
// far side outlives the session's process as pw ssh's does, and its
// session stays for the next.
func TestAPersonReadingPastItsTimeEndsOnTheHost(t *testing.T) {
	dir := t.TempDir()
	// The session's far side: the loop reads a fifo that a process of its
	// own keeps open, so ending the local process closes nothing there.
	far := `d=$1; mkfifo "$d/in"; setsid bash -c "$0" <"$d/in" & sleep 300 >"$d/in" & echo $! >"$d/holder"; exec cat >"$d/in"`
	n := 0
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		n++
		d := filepath.Join(dir, strconv.Itoa(n))
		os.MkdirAll(d, 0o700)
		return exec.Command("bash", "-c", far, command, d)
	}})
	t.Cleanup(func() {
		p.Shutdown()
		ms, _ := filepath.Glob(filepath.Join(dir, "*", "holder"))
		for _, m := range ms {
			if b, err := os.ReadFile(m); err == nil {
				if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
					if pr, err := os.FindProcess(pid); err == nil {
						pr.Signal(syscall.SIGTERM)
					}
				}
			}
		}
	})
	person := AsPersonReading(context.Background())
	if r, err := p.Run(person, "cluster", "k", []string{"echo", "up"}, 10*time.Second); err != nil || strings.TrimSpace(r.Stdout) != "up" {
		t.Fatalf("up: %+v %v", r, err)
	}
	start := time.Now()
	_, err := p.Run(person, "cluster", "k", []string{"sleep", "44.5"}, 700*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not answer in 1 second") || time.Since(start) > 3*time.Second {
		t.Fatalf("past its time: %v after %s", err, time.Since(start))
	}
	gone(t, "sleep 44.5")
	// The stopped reading's answer reaches the session after its command
	// has gone from the host: until then the session is busy, and a reading
	// sent then opens another beside it.
	id := channelID("cluster", "k") + personChannel
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		p.mu.Lock()
		busy := len(p.channels[id]) != 1
		for _, c := range p.channels[id] {
			c.mu.Lock()
			busy = busy || len(c.queue) > 0
			c.mu.Unlock()
		}
		p.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the stopped reading's answer never reached its session")
		}
	}
	if r, err := p.Run(person, "cluster", "k", []string{"echo", "after"}, 10*time.Second); err != nil || strings.TrimSpace(r.Stdout) != "after" {
		t.Fatalf("after: %+v %v", r, err)
	}
	if n != 1 {
		t.Fatalf("%d sessions opened", n)
	}
}

// A reading as the person given up on ends on the host, where it runs and
// where it waits behind another, and its session stays for the next.
func TestAPersonReadingGivenUpOnEndsOnTheHost(t *testing.T) {
	p := localPool(t, map[string]string{"STUDIO_REMOTE_SESSIONS": "1"})
	person := AsPersonReading(context.Background())
	ctx, cancel := context.WithCancel(person)
	time.AfterFunc(700*time.Millisecond, cancel)
	if _, err := p.Run(ctx, "cluster", "k", []string{"sleep", "43.5"}, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped: %v", err)
	}
	gone(t, "sleep 43.5")
	id := channelID("cluster", "k") + personChannel
	p.mu.Lock()
	n := len(p.channels[id])
	p.mu.Unlock()
	if n != 1 {
		t.Fatalf("the person's session ended: %d sessions", n)
	}

	// One behind a running one, given up on before it starts, never runs.
	mark := filepath.Join(t.TempDir(), "ran")
	first := make(chan error, 1)
	go func() {
		_, err := p.Run(person, "cluster", "k", []string{"sleep", "0.8"}, time.Minute)
		first <- err
	}()
	time.Sleep(150 * time.Millisecond)
	behind, cancelBehind := context.WithCancel(person)
	time.AfterFunc(100*time.Millisecond, cancelBehind)
	if _, err := p.Run(behind, "cluster", "k", []string{"touch", mark}, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("behind: %v", err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if r, err := p.Run(person, "cluster", "k", []string{"echo", "after"}, 10*time.Second); err != nil || strings.TrimSpace(r.Stdout) != "after" {
		t.Fatalf("after: %+v %v", r, err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("a reading given up on before it started ran")
	}
}

// A system that stops reading while a request is written to it: the
// reading ends at its time limit, or as soon as it is given up on, for a
// reading as the person and for any other, and the session is dropped, so
// the next reading runs on a new one.
func TestASystemThatStopsReadingEndsTheReading(t *testing.T) {
	saved := writeGrace
	writeGrace = 300 * time.Millisecond
	t.Cleanup(func() { writeGrace = saved })
	big := strings.Repeat("x", 300000)
	for _, person := range []bool{true, false} {
		for _, how := range []string{"limit", "given up"} {
			spawned := 0
			p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
				spawned++
				if spawned == 1 {
					return exec.Command("bash", "-c", "echo "+readyLine+"; exec sleep 60")
				}
				return exec.Command("bash", "-c", command)
			}})
			ctx := context.Background()
			if person {
				ctx = AsPersonReading(ctx)
			}
			limit := time.Second
			if how == "given up" {
				limit = time.Minute
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Second)
				defer cancel()
			}
			start := time.Now()
			var err error
			if person {
				_, err = p.RunHidden(ctx, "cluster", "k", []string{"true"}, []string{big}, limit)
			} else {
				_, err = p.Run(ctx, "cluster", "k", []string{"true", big}, limit)
			}
			if err == nil || time.Since(start) > 3*time.Second {
				t.Fatalf("person %v, %s: %v after %s", person, how, err, time.Since(start))
			}
			next := AsPersonReading(context.Background())
			if !person {
				next = context.Background()
			}
			var r Result
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				if r, err = p.Run(next, "cluster", "k", []string{"echo", "next"}, 5*time.Second); err == nil || time.Now().After(end) {
					break
				}
			}
			if err != nil || strings.TrimSpace(r.Stdout) != "next" || spawned != 2 {
				t.Fatalf("person %v, %s: the next reading: %+v %v, %d sessions", person, how, r, err, spawned)
			}
			p.Shutdown()
		}
	}
}

// A session killed outright leaves its folder, values and all; the next
// session on that host removes the account's own folders whose loop is
// gone, and leaves those of live loops, of other hosts, and links.
func TestAKilledSessionsFolderGoesWithTheNext(t *testing.T) {
	tmp := t.TempDir()
	var sess *exec.Cmd
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		c := exec.Command("bash", "-c", command)
		c.Env = append(os.Environ(), "TMPDIR="+tmp)
		sess = c
		return c
	}})
	t.Cleanup(p.Shutdown)
	ctx := AsPersonReading(context.Background())
	if _, err := p.RunHidden(ctx, "cluster", "k", []string{"true"}, []string{"v"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	first, _ := filepath.Glob(filepath.Join(tmp, "studio-loop1.*"))
	if len(first) != 1 {
		t.Fatalf("session folders: %v", first)
	}
	host, _ := os.Hostname()
	live := exec.Command("sleep", "60")
	live.Start()
	t.Cleanup(func() { live.Process.Kill(); live.Wait() })
	plant := func(name, pid string) string {
		d := filepath.Join(tmp, name)
		os.Mkdir(d, 0o700)
		os.WriteFile(filepath.Join(d, "pid"), []byte(pid+"\n"), 0o600)
		return d
	}
	keep := []string{
		plant("studio-loop1.live", host+" "+strconv.Itoa(live.Process.Pid)),
		plant("studio-loop1.other", "another-host 999999"),
	}
	ns, _ := os.Readlink("/proc/self/ns/pid")
	keep = append(keep, plant("studio-loop1.nospace", host+" 999999"), plant("studio-loop1.otherspace", host+" 999999 pid:[1]"))
	// Only what has exactly the fields this version writes: another
	// version's folder, or one with a field more or a pid that is not a
	// number, is left.
	keep = append(keep, plant("studio-loop.dead", host+" 999999 "+ns), plant("studio-loop1.more", host+" 999999 "+ns+" more"),
		plant("studio-loop1.word", host+" x999999 "+ns), plant("studio-loop2.dead", host+" 999999 "+ns))
	gone := plant("studio-loop1.dead", host+" 999999 "+ns)
	link := filepath.Join(tmp, "studio-loop1.link")
	os.Symlink(plant("elsewhere", host+" 999999"), link)
	keep = append(keep, link)
	// The session and everything it started, by PID, as a machine that
	// goes down would leave it.
	var tree func(pid int) []int
	tree = func(pid int) []int {
		out := []int{pid}
		o, _ := exec.Command("ps", "-o", "pid=", "--ppid", strconv.Itoa(pid)).Output()
		for _, f := range strings.Fields(string(o)) {
			if k, err := strconv.Atoi(f); err == nil {
				out = append(out, tree(k)...)
			}
		}
		return out
	}
	for _, pid := range tree(sess.Process.Pid) {
		if p, err := os.FindProcess(pid); err == nil {
			p.Signal(os.Kill)
		}
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := p.RunHidden(ctx, "cluster", "k", []string{"true"}, []string{"v"}, 10*time.Second); err == nil {
			break
		} else if time.Now().After(end) {
			t.Fatalf("no new session: %v", err)
		}
	}
	for _, d := range append([]string{gone}, first...) {
		if _, err := os.Lstat(d); err == nil {
			t.Errorf("%s is left", d)
		}
	}
	for _, d := range keep {
		if _, err := os.Lstat(d); err != nil {
			t.Errorf("%s was removed", d)
		}
	}
	if now, _ := filepath.Glob(filepath.Join(tmp, "studio-loop*")); len(now) != len(keep)+1 {
		t.Errorf("session folders now: %v", now)
	}
}

// No reading, as the person or not, outlives its limit, or its caller
// giving up, by more than the grace, whatever the account at the other end
// does: answer before it has read the request, answer late, twice, never,
// half a line, or never read. Each is asked a large request and small ones
// behind it on one session, some given up on and some left to their limit.
func TestNoReadingOutlivesItsLimitAndTheGrace(t *testing.T) {
	saved, savedWrite := stopGrace, writeGrace
	stopGrace, writeGrace = time.Second, time.Second
	t.Cleanup(func() { stopGrace, writeGrace = saved, savedWrite })
	accounts := map[string]string{
		"answers early": "echo " + readyLine + "; read -r -N 100 x; echo '0 o e'; exec sleep 300",
		"answers late":  "echo " + readyLine + "; while read -r l; do sleep 3; echo '0 o e'; done",
		"answers twice": "echo " + readyLine + "; while read -r l; do echo '0 o e'; echo '0 o e'; done",
		"never answers": "echo " + readyLine + "; while read -r l; do :; done",
		"half a line":   "echo " + readyLine + "; read -r l; printf '0 o'; exec sleep 300",
		"never reads":   "echo " + readyLine + "; exec sleep 300",
	}
	big := strings.Repeat("x", 300000)
	limit := time.Second
	bound := limit + stopGrace + 1500*time.Millisecond
	for name, script := range accounts {
		for _, person := range []bool{true, false} {
			p := New(Options{Getenv: func(k string) string {
				if k == "STUDIO_REMOTE_SESSIONS" {
					return "1"
				}
				return ""
			}, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
				return exec.Command("bash", "-c", script, command)
			}})
			var wg sync.WaitGroup
			var mu sync.Mutex
			var late []string
			for i := 0; i < 6; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					time.Sleep(time.Duration(i) * 150 * time.Millisecond)
					ctx := context.Background()
					if person {
						ctx = AsPersonReading(ctx)
					}
					lim := limit
					if i%2 == 1 {
						// Given up on by its caller at 1 s, its own limit far off.
						lim = time.Minute
						var cancel context.CancelFunc
						ctx, cancel = context.WithTimeout(ctx, limit)
						defer cancel()
					}
					v := "small"
					if i == 0 {
						v = big
					}
					t0 := time.Now()
					if person {
						p.RunHidden(ctx, "cluster", "k", []string{"true"}, []string{v}, lim)
					} else {
						p.Run(ctx, "cluster", "k", []string{"true", v}, lim)
					}
					if d := time.Since(t0); d > bound {
						mu.Lock()
						late = append(late, fmt.Sprintf("request %d after %s", i, d.Round(100*time.Millisecond)))
						mu.Unlock()
					}
				}()
			}
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				late = append(late, "some still waiting after 30 s")
			}
			p.Shutdown()
			if len(late) > 0 {
				t.Errorf("%s, person %v: past %s: %v", name, person, bound, late)
			}
		}
	}
}

// The same account on the same host, in a process space of its own (a
// container that shares the temporary folder): a session started there
// leaves the folders of live sessions outside it alone, and theirs are
// left alone in turn.
func TestASessionInAnotherProcessSpaceLeavesTheFolders(t *testing.T) {
	if err := exec.Command("unshare", "-r", "-p", "-f", "--mount-proc", "true").Run(); err != nil {
		t.Skip("no process spaces here:", err)
	}
	tmp := t.TempDir()
	mk := func(pre ...string) *Pool {
		p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
			c := exec.Command(pre[0], append(pre[1:], "bash", "-c", command)...)
			c.Env = append(os.Environ(), "TMPDIR="+tmp)
			return c
		}})
		t.Cleanup(p.Shutdown)
		return p
	}
	ctx := AsPersonReading(context.Background())
	read := func(p *Pool) string {
		r, err := p.RunHidden(ctx, "cluster", "k", []string{"bash", "-c", `cat "$STUDIO_HF1"`}, []string{"val"}, 10*time.Second)
		if err != nil {
			return err.Error()
		}
		return strings.TrimSpace(r.Stdout)
	}
	a := mk("env")
	if got := read(a); got != "val" {
		t.Fatalf("a: %q", got)
	}
	b := mk("unshare", "-r", "-p", "-f", "--mount-proc")
	if got := read(b); got != "val" {
		t.Fatalf("b, in its own process space: %q", got)
	}
	c := mk("env")
	if got := read(c); got != "val" {
		t.Fatalf("c: %q", got)
	}
	if got := read(a); got != "val" {
		t.Errorf("a after the others: %q", got)
	}
	if got := read(b); got != "val" {
		t.Errorf("b after the others: %q", got)
	}
}

// An answer of a person's session past personAnswerMax drops the session:
// the reading fails at once and the next runs on a new session.
func TestAnAnswerPastTheCapDropsTheSession(t *testing.T) {
	saved := personAnswerMax
	personAnswerMax = 1 << 20
	t.Cleanup(func() { personAnswerMax = saved })
	spawned := 0
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		spawned++
		if spawned == 1 {
			return exec.Command("bash", "-c", "echo "+readyLine+"; read -r x; printf '0 o'; head -c 5000000 /dev/zero | tr '\\0' A; echo ' e'; exec sleep 60")
		}
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	ctx := AsPersonReading(context.Background())
	t0 := time.Now()
	r, err := p.Run(ctx, "cluster", "k", []string{"true"}, 20*time.Second)
	if err == nil || time.Since(t0) > 5*time.Second {
		t.Fatalf("a 5 MB answer: %d bytes, %v after %s", len(r.Raw), err, time.Since(t0))
	}
	r, err = p.Run(ctx, "cluster", "k", []string{"echo", "next"}, 10*time.Second)
	if err != nil || strings.TrimSpace(r.Stdout) != "next" || spawned != 2 {
		t.Errorf("the next reading: %+v %v, %d sessions", r, err, spawned)
	}
}

// The largest honest answer of a person's session is a download of the
// largest file the Studio sends (search.DownloadMax, 50 MB), 66.7 MB as
// sent: it is taken whole, and an answer past personAnswerMax is not.
func TestTheLargestDownloadFitsAPersonsAnswer(t *testing.T) {
	if testing.Short() {
		t.Skip("50 MB")
	}
	f := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(f, bytes.Repeat([]byte{0xa5}, 50<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	ctx := AsPersonReading(context.Background())
	r, err := p.Run(ctx, "cluster", "k", []string{"cat", f}, 60*time.Second)
	if err != nil || len(r.Raw) != 50<<20 {
		t.Errorf("a 50 MB file: %d bytes, %v", len(r.Raw), err)
	}
	if n := base64.StdEncoding.EncodedLen(50 << 20); personAnswerMax < n || personAnswerMax > n+2<<20 {
		t.Errorf("the cap is %d, the largest download %d as sent", personAnswerMax, n)
	}
	r, err = p.Run(ctx, "cluster", "k", []string{"bash", "-c", "head -c 54000000 /dev/zero"}, 60*time.Second)
	if err == nil {
		t.Errorf("an answer past the cap: %d bytes", len(r.Raw))
	}
}
