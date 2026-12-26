package remote

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// folderStand is a pool whose person's sessions run here, with TMPDIR
// tmp, and the number of sessions it has started.
func folderStand(t *testing.T) (*Pool, string, func() int) {
	tmp := t.TempDir()
	var mu sync.Mutex
	n := 0
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		mu.Lock()
		n++
		mu.Unlock()
		c := exec.Command("bash", "-c", command)
		c.Env = append(os.Environ(), "TMPDIR="+tmp)
		return c
	}})
	t.Cleanup(p.Shutdown)
	return p, tmp, func() int { mu.Lock(); defer mu.Unlock(); return n }
}

// A session whose folder is gone, whoever removed it (a /tmp cleaner, a
// session of another version), ends without answering, before a request
// and after one has run; the reading is then made on a new session and
// gets its own answer, never "1" with nothing.
func TestASessionWhoseFolderIsGoneEndsWithoutAnswering(t *testing.T) {
	p, tmp, spawned := folderStand(t)
	ctx := AsPersonReading(context.Background())
	if r, err := p.RunHidden(ctx, "cluster", "k", []string{"echo", "first"}, []string{"v"}, 10*time.Second); err != nil || r.Stdout != "first\n" {
		t.Fatalf("first: %q %v", r.Stdout, err)
	}
	folder := func() string {
		d, _ := filepath.Glob(filepath.Join(tmp, "studio-loop*"))
		if len(d) != 1 {
			t.Fatalf("session folders: %q", d)
		}
		return d[0]
	}
	// Before a request.
	os.RemoveAll(folder())
	t0 := time.Now()
	r, err := p.RunHidden(ctx, "cluster", "k", []string{"bash", "-c", `echo before; cat "$STUDIO_HF1"`}, []string{"value"}, 10*time.Second)
	if err != nil || r.Code != 0 || r.Stdout != "before\nvalue" || time.Since(t0) > 3*time.Second || spawned() != 2 {
		t.Errorf("before a request: %q code %d %v, after %s, sessions %d", r.Stdout, r.Code, err, time.Since(t0).Round(time.Millisecond), spawned())
	}
	// During one.
	d := folder()
	go func() { time.Sleep(300 * time.Millisecond); os.RemoveAll(d) }()
	t0 = time.Now()
	r, err = p.RunHidden(ctx, "cluster", "k", []string{"bash", "-c", `sleep 1; echo during; cat "$STUDIO_HF1"`}, []string{"value"}, 10*time.Second)
	if err != nil || r.Code != 0 || r.Stdout != "during\nvalue" || time.Since(t0) > 4*time.Second || spawned() != 3 {
		t.Errorf("during a request: %q code %d %v, after %s, sessions %d", r.Stdout, r.Code, err, time.Since(t0).Round(time.Millisecond), spawned())
	}
	if now, _ := filepath.Glob(filepath.Join(tmp, "studio-loop*")); len(now) != 1 {
		t.Errorf("session folders now: %q", now)
	}
}

// A session of the script before its folder's name carried its format
// (7fbe12a9b to 21fc33887) starts beside a live one: the live session's
// folder is not its own, so it is left, and the live one answers.
func TestAnOlderSessionLeavesTheFolderOfANewOne(t *testing.T) {
	p, tmp, spawned := folderStand(t)
	ctx := AsPersonReading(context.Background())
	if _, err := p.RunHidden(ctx, "cluster", "k", []string{"true"}, []string{"v"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	old := `tb="${TMPDIR:-/tmp}"; h=$(hostname 2>/dev/null || uname -n)
set +f; for o in "$tb"/studio-loop.*; do [ -d "$o" ] && [ ! -L "$o" ] && [ -O "$o" ] || continue; read -r oh op <"$o/pid" 2>/dev/null || continue; [ "$oh" = "$h" ] && [ -n "$op" ] && ! kill -0 "$op" 2>/dev/null && rm -rf "$o"; done; set -f`
	c := exec.Command("bash", "-c", old)
	c.Env = append(os.Environ(), "TMPDIR="+tmp)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("the older cleanup: %v %s", err, out)
	}
	r, err := p.RunHidden(ctx, "cluster", "k", []string{"bash", "-c", `cat "$STUDIO_HF1"`}, []string{"value"}, 10*time.Second)
	if err != nil || r.Stdout != "value" || spawned() != 1 {
		t.Errorf("after an older session's cleanup: %q %v, sessions %d", r.Stdout, err, spawned())
	}
}

// A person's commands do not go by the login's CDPATH.
func TestAPersonsCommandsHaveNoCDPATH(t *testing.T) {
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		c := exec.Command("bash", "-c", command)
		c.Env = append(os.Environ(), "CDPATH="+t.TempDir())
		return c
	}})
	t.Cleanup(p.Shutdown)
	r, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"bash", "-c", `echo "${CDPATH-none}"`}, 10*time.Second)
	if err != nil || r.Stdout != "none\n" {
		t.Errorf("%q %v", r.Stdout, err)
	}
}
