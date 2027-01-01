package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingPool is a pool whose person's sessions run pre(n), then the loop,
// for the nth login, and the number of logins it has started.
func countingPool(t *testing.T, pre func(n int64) string) (*Pool, *atomic.Int64) {
	var n atomic.Int64
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", pre(n.Add(1))+command)
	}})
	t.Cleanup(p.Shutdown)
	return p, &n
}

func always(s string) func(int64) string { return func(int64) string { return s } }

// live is how many of p's sessions are neither ended nor being ended.
func live(p *Pool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, cs := range p.channels {
		for _, c := range cs {
			c.mu.Lock()
			if !c.dead && !c.killed {
				n++
			}
			c.mu.Unlock()
		}
	}
	return n
}

func b64len(n int) int { return 4 * ((n + 2) / 3) }

// Honest answers of every size come whole: from none to 200 KB, at every
// length where the output's end or the line's end crosses a 64 KB edge of
// the Studio's reading by a byte either way, with each padding base64
// gives, with no error text and with 1, 4,000 and 70,000 bytes of it.
func TestHonestAnswersOfEverySizeComeWhole(t *testing.T) {
	if testing.Short() {
		t.Skip("about a thousand readings")
	}
	p, _ := countingPool(t, always(""))
	ctx := AsPersonReading(context.Background())
	for _, m := range []int{0, 1, 4000, 70000} {
		tail := min(m, stderrTail)
		outEnd := func(n int) int { return len("0 o") + b64len(n) }
		lineEnd := func(n int) int { return outEnd(n) + len(" e") + b64len(tail) + 1 }
		sizes := map[int]bool{}
		for n := 0; n <= 200<<10; n += 1531 {
			sizes[n] = true
		}
		for _, e := range []int{personNoiseLineMax, 2 * personNoiseLineMax, 3 * personNoiseLineMax} {
			for _, end := range []func(int) int{outEnd, lineEnd} {
				n0 := (e - end(0)) * 3 / 4
				for n := n0 - 12; n <= n0+12; n++ {
					if n >= 0 {
						sizes[n] = true
					}
				}
			}
		}
		lost := 0
		for n := range sizes {
			r, err := p.Run(ctx, "cluster", "k", []string{"bash", "-c", `head -c "$1" /dev/zero | tr '\0' a; [ "$2" -eq 0 ] || head -c "$2" /dev/zero | tr '\0' e >&2; true`, "_", strconv.Itoa(n), strconv.Itoa(m)}, 30*time.Second)
			if err != nil || len(r.Stdout) != n || len(r.Stderr) != tail {
				if lost++; lost <= 5 {
					t.Errorf("%d bytes of output and %d of error text: %d and %d came, %v", n, m, len(r.Stdout), len(r.Stderr), err)
				}
			}
		}
		if lost > 5 {
			t.Errorf("%d bytes of error text: %d of %d sizes lost", m, lost, len(sizes))
		}
	}
}

// A session whose folder goes, said by the account or from a temporary
// folder that is full, is made again once; then the reading says so and
// names the folder to look at.
func TestAFolderThatGoesIsTriedOnceThenSaid(t *testing.T) {
	p, n := countingPool(t, always("echo "+readyLine+"; read -r x; echo \""+loopGone+"\" >&2; exit 71; "))
	t0 := time.Now()
	_, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"echo", "x"}, 5*time.Second)
	if !errors.Is(err, ErrLoopFolderGone) || !strings.Contains(err.Error(), "temporary folder") || n.Load() != 2 {
		t.Errorf("after %s, %d logins: %v", time.Since(t0).Round(10*time.Millisecond), n.Load(), err)
	}
	dir := t.TempDir()
	if o, err := exec.Command("sudo", "-n", "mount", "-t", "tmpfs", "-o", "size=64k,mode=1777", "tmpfs", dir).CombinedOutput(); err != nil {
		t.Skipf("no tmpfs here: %s", o)
	}
	t.Cleanup(func() { exec.Command("sudo", "-n", "umount", "-l", dir).Run() })
	exec.Command("sh", "-c", "cat /dev/zero >"+dir+"/fill").Run()
	p, n = countingPool(t, always("export TMPDIR="+dir+"; "))
	_, err = p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"echo", "x"}, 6*time.Second)
	if err == nil || !strings.Contains(err.Error(), "temporary folder") || n.Load() > 2 {
		t.Errorf("a full temporary folder, %d logins: %v", n.Load(), err)
	}
}

// A startup file that prints without a newline (echo -n, a terminal's
// title, a prompt) hides neither the ready line nor an answer, and a long
// first reading is neither taken for a banner nor cut at the opening
// limit while another waits.
func TestAStartupFileThatPrintsWithoutANewline(t *testing.T) {
	saved := personOpenLimit
	personOpenLimit = 2 * time.Second
	t.Cleanup(func() { personOpenLimit = saved })
	for name, pre := range map[string]string{
		"echo -n":         "echo -n junk; ",
		"a title":         `printf '\033]0;me@host\007'; `,
		"a prompt":        `printf 'me@host:~$ '; `,
		"after the ready": `( sleep 0.3; printf 'later' ) & `,
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := countingPool(t, always(pre))
			ctx := AsPersonReading(context.Background())
			for _, size := range []int{100, 900000, 3000000} {
				r, err := p.Run(ctx, "cluster", "k", []string{"bash", "-c", `head -c "$1" /dev/zero | tr '\0' a`, "_", strconv.Itoa(size)}, 20*time.Second)
				if err != nil || len(r.Stdout) != size {
					t.Errorf("%d bytes: %d came, %v", size, len(r.Stdout), err)
				}
				// What prints late does so between readings.
				time.Sleep(600 * time.Millisecond)
			}
			q, _ := countingPool(t, always(pre))
			var wg sync.WaitGroup
			for i := range 2 {
				wg.Go(func() {
					if _, err := q.Run(ctx, "cluster", "k", []string{"sleep", "4"}, 20*time.Second); err != nil {
						t.Errorf("reading %d of 4 s with another waiting: %v", i, err)
					}
				})
			}
			wg.Wait()
		})
	}
}

// Everything a session sends that is not the answer waited for counts
// toward the same 1 MB, whichever stream: answers nobody asked for, the
// ready line again, empty lines, error text.
func TestEverythingButTheAnswerWaitedForIsCounted(t *testing.T) {
	for name, pre := range map[string]string{
		"answers nobody asked for": "( sleep 0.5; exec yes '0 o e' ) & ",
		"the ready line again":     "( sleep 0.5; exec yes " + readyLine + " ) & ",
		"empty lines":              "( sleep 0.5; exec yes '' ) & ",
		"error text":               "( sleep 0.5; exec yes banner >&2 ) & ",
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := countingPool(t, always(pre))
			if r, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"echo", "ok"}, 10*time.Second); err != nil || r.Stdout != "ok\n" {
				t.Fatalf("first: %q %v", r.Stdout, err)
			}
			// Empty lines are counted one at a time, which takes the race
			// detector on a small runner over 3 s to reach the limit.
			end := time.Now().Add(30 * time.Second)
			for live(p) > 0 && time.Now().Before(end) {
				time.Sleep(50 * time.Millisecond)
			}
			if n := live(p); n > 0 {
				t.Errorf("%d sessions still read 30 s on", n)
			}
		})
	}
}

// After a drop for printing too much or a folder gone, that account on
// that system rests, 1 s, then 2, 4 and so on to 60, and readings meanwhile
// get the sentence at once; a good answer ends the rest.
func TestAnAccountRestsAfterADrop(t *testing.T) {
	p, n := countingPool(t, func(n int64) string {
		if n <= 2 {
			return "yes banner; "
		}
		return ""
	})
	ctx := AsPersonReading(context.Background())
	t0 := time.Now()
	var wg sync.WaitGroup
	var told atomic.Int64
	for range 30 {
		wg.Go(func() {
			if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); errors.Is(err, ErrLoginPrintsTooMuch) {
				told.Add(1)
			}
		})
	}
	wg.Wait()
	if n.Load() != 1 || told.Load() != 30 || time.Since(t0) > 900*time.Millisecond {
		t.Errorf("30 readings: %d logins, %d told why, after %s", n.Load(), told.Load(), time.Since(t0).Round(10*time.Millisecond))
	}
	// rested is the account's rest: how long, and when it ends.
	rested := func() (time.Duration, time.Time) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, r := range p.rests {
			return r.step, r.until
		}
		return 0, time.Time{}
	}
	step, until := rested()
	if step != time.Second {
		t.Errorf("the first rest is %s", step)
	}
	time.Sleep(time.Until(until.Add(50 * time.Millisecond)))
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); !errors.Is(err, ErrLoginPrintsTooMuch) || n.Load() != 2 {
		t.Errorf("after the first rest: %d logins, %v", n.Load(), err)
	}
	step, until = rested()
	if step != 2*time.Second {
		t.Errorf("the second rest is %s", step)
	}
	time.Sleep(time.Until(until.Add(-time.Second)))
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); !errors.Is(err, ErrLoginPrintsTooMuch) || n.Load() != 2 {
		t.Errorf("a second before the second rest ends: %d logins, %v", n.Load(), err)
	}
	time.Sleep(time.Until(until.Add(50 * time.Millisecond)))
	if r, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err != nil || r.Stdout != "x\n" || n.Load() != 3 {
		t.Errorf("after the second rest: %d logins, %q %v", n.Load(), r.Stdout, err)
	}
	p.mu.Lock()
	left := len(p.rests)
	p.mu.Unlock()
	if left != 0 {
		t.Errorf("a good answer leaves %d rests", left)
	}
}

// Once the pool is shut down, readings that wait for a session end, and
// no login is opened for them.
func TestShutdownEndsTheReadingsThatWait(t *testing.T) {
	p, n := countingPool(t, always(""))
	ctx := AsPersonReading(context.Background())
	var wg sync.WaitGroup
	var failed atomic.Int64
	for range 12 {
		wg.Go(func() {
			if _, err := p.Run(ctx, "cluster", "k", []string{"sleep", "2"}, 20*time.Second); err != nil {
				failed.Add(1)
			}
		})
	}
	time.Sleep(500 * time.Millisecond)
	at := n.Load()
	t0 := time.Now()
	p.Shutdown()
	wg.Wait()
	time.Sleep(300 * time.Millisecond)
	if failed.Load() != 12 || time.Since(t0) > 1500*time.Millisecond || n.Load() != at {
		t.Errorf("%d of 12 ended after %s; %d logins at the shutdown, %d after", failed.Load(), time.Since(t0).Round(10*time.Millisecond), at, n.Load())
	}
}

// A login that takes longer than the opening limit to start but prints
// meanwhile is not dropped; one that shows nothing is.
func TestASlowLoginThatPrintsIsNotDropped(t *testing.T) {
	saved := personOpenLimit
	personOpenLimit = time.Second
	t.Cleanup(func() { personOpenLimit = saved })
	p, n := countingPool(t, always(`for i in 1 2 3 4; do echo "waiting $i"; sleep 0.6; done; `))
	ctx := AsPersonReading(context.Background())
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 15*time.Second); err != nil {
				t.Errorf("reading %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	// Two readings at once may have two sessions, once the first is up.
	if n.Load() > 2 {
		t.Errorf("%d logins for a slow one that prints", n.Load())
	}
}

// rested is the rest of the one account p knows: how long, and when it
// ends.
func rested(p *Pool) (time.Duration, time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.rests {
		return r.step, r.until
	}
	return 0, time.Time{}
}

// A login refused at once: 30 readings at once make at most 2 logins, all
// told the login's own error; then it rests 1 s, 2 s, and so on.
func TestRefusedLoginsRestFromTheSecond(t *testing.T) {
	p, n := countingPool(t, always("echo 'login refused here' >&2; exit 1; "))
	ctx := AsPersonReading(context.Background())
	var wg sync.WaitGroup
	var told atomic.Int64
	for range 30 {
		wg.Go(func() {
			if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err != nil && strings.Contains(err.Error(), "login refused here") {
				told.Add(1)
			}
		})
	}
	wg.Wait()
	if n.Load() > 2 || told.Load() != 30 {
		t.Fatalf("30 readings: %d logins, %d told the login's error", n.Load(), told.Load())
	}
	step, until := rested(p)
	if step != time.Second {
		t.Errorf("the first rest is %s", step)
	}
	at := n.Load()
	time.Sleep(time.Until(until.Add(50 * time.Millisecond)))
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err == nil || !strings.Contains(err.Error(), "login refused here") || n.Load() != at+1 {
		t.Errorf("after the first rest: %d logins, %v", n.Load(), err)
	}
	step, until = rested(p)
	if step != 2*time.Second {
		t.Errorf("the second rest is %s", step)
	}
	time.Sleep(time.Until(until.Add(-time.Second)))
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err == nil || n.Load() != at+1 {
		t.Errorf("a second before the second rest ends: %d logins, %v", n.Load(), err)
	}
}

// A single failed login rests nothing: the next reading goes at once.
func TestOneFailedLoginRestsNothing(t *testing.T) {
	p, n := countingPool(t, func(n int64) string {
		if n == 1 {
			return "exit 1; "
		}
		return ""
	})
	ctx := AsPersonReading(context.Background())
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err == nil {
		t.Fatal("the failed login answered")
	}
	t0 := time.Now()
	if r, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err != nil || r.Stdout != "x\n" || n.Load() != 2 || time.Since(t0) > time.Second {
		t.Errorf("the next reading: %d logins after %s, %q %v", n.Load(), time.Since(t0).Round(10*time.Millisecond), r.Stdout, err)
	}
	p.mu.Lock()
	left := len(p.rests) + len(p.refused)
	p.mu.Unlock()
	if left != 0 {
		t.Errorf("%d rests or counts left after a good answer", left)
	}
}

// One person's rest, count and sentence are theirs alone: another on the
// same system reads at once, on a login of their own.
func TestOnePersonsRestIsTheirsAlone(t *testing.T) {
	for name, pre := range map[string]string{
		"refused":         "echo 'login refused here' >&2; exit 1; ",
		"prints too much": "yes banner; ",
		"folder gone":     "echo " + readyLine + "; read -r x; echo \"" + loopGone + ": /tmp\" >&2; exit 71; ",
	} {
		t.Run(name, func(t *testing.T) {
			var other atomic.Int64
			p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
				if key == "a" {
					return exec.Command("bash", "-c", pre+command)
				}
				other.Add(1)
				return exec.Command("bash", "-c", command)
			}})
			t.Cleanup(p.Shutdown)
			ctx := AsPersonReading(context.Background())
			var wg sync.WaitGroup
			for range 10 {
				wg.Go(func() { p.Run(ctx, "cluster", "a", []string{"echo", "x"}, 10*time.Second) })
			}
			wg.Wait()
			if _, until := rested(p); until.IsZero() {
				t.Fatal("a has no rest")
			}
			t0 := time.Now()
			r, err := p.Run(ctx, "cluster", "b", []string{"echo", "x"}, 10*time.Second)
			if err != nil || r.Stdout != "x\n" || other.Load() != 1 || time.Since(t0) > time.Second {
				t.Errorf("b, while a rests: %d logins of b after %s, %q %v", other.Load(), time.Since(t0).Round(10*time.Millisecond), r.Stdout, err)
			}
			p.mu.Lock()
			for id := range p.rests {
				if strings.HasPrefix(id, KeyID("b")) {
					t.Errorf("b has a rest: %s", id)
				}
			}
			for id := range p.refused {
				if strings.HasPrefix(id, KeyID("b")) {
					t.Errorf("b has a count: %s", id)
				}
			}
			p.mu.Unlock()
		})
	}
}

// A cleaner of the temporary folder that takes the folders of every idle
// session at once costs one new login, not a failed reading and a rest:
// the reading made again goes to a login newer than itself.
func TestACleanerOfTheTemporaryFolderCostsOneLogin(t *testing.T) {
	for k := 1; k <= 3; k++ {
		dir := t.TempDir()
		p, n := countingPool(t, always("export TMPDIR="+dir+"; "))
		ctx := AsPersonReading(context.Background())
		var wg sync.WaitGroup
		for range k {
			wg.Go(func() { p.Run(ctx, "cluster", "k", []string{"sleep", "1"}, 5*time.Second) })
		}
		wg.Wait()
		fs, _ := filepath.Glob(dir + "/studio-loop1.*")
		for _, f := range fs {
			os.RemoveAll(f)
		}
		before := n.Load()
		r, err := p.Run(ctx, "cluster", "k", []string{"echo", "fine"}, 5*time.Second)
		r2, err2 := p.Run(ctx, "cluster", "k", []string{"echo", "fine"}, 5*time.Second)
		if err != nil || r.Stdout != "fine\n" || err2 != nil || r2.Stdout != "fine\n" || n.Load()-before != 1 {
			t.Errorf("%d idle sessions, %d folders cleaned: %q %v; the next: %q %v; %d logins more", k, len(fs), r.Stdout, err, r2.Stdout, err2, n.Load()-before)
		}
	}
}

// A rest stops new logins only: an idle session of the same person that
// is well answers as always. (Its answer ends the rest; here it came
// before the drop.)
func TestARestLeavesAWellSessionItsReadings(t *testing.T) {
	p, n := countingPool(t, func(n int64) string {
		if n == 2 {
			return "sleep 0.7; yes banner; "
		}
		return ""
	})
	ctx := AsPersonReading(context.Background())
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() { p.Run(ctx, "cluster", "k", []string{"sleep", "0.5"}, 5*time.Second) })
	time.Sleep(30 * time.Millisecond)
	wg.Go(func() { p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second) })
	wg.Wait()
	if _, until := rested(p); time.Until(until) < 200*time.Millisecond {
		t.Fatalf("no rest under way: %s; %d logins", time.Until(until), n.Load())
	}
	if r, err := p.Run(ctx, "cluster", "k", []string{"echo", "ok"}, 5*time.Second); err != nil || r.Stdout != "ok\n" || n.Load() != 2 {
		t.Errorf("in the rest, the well session idle: %d logins, %q %v", n.Load(), r.Stdout, err)
	}
}

// A line that begins like an answer and ends at the cap, with nothing
// asked, is a drop for printing too much, and rests the account.
func TestALineLikeAnAnswerWithoutEndRests(t *testing.T) {
	p, _ := countingPool(t, always("( sleep 0.6; printf '0 o'; tr '\\0' A </dev/zero ) & "))
	saved := personAnswerMax
	personAnswerMax = 1 << 20
	t.Cleanup(func() { personAnswerMax = saved })
	ctx := AsPersonReading(context.Background())
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	// The session is killed at the cap, and the rest set once its process
	// has ended: waited for, not the session's end.
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, until := rested(p); !until.IsZero() {
			break
		}
	}
	if _, until := rested(p); until.IsZero() {
		t.Fatal("no rest after the line")
	}
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second); !errors.Is(err, ErrLoginPrintsTooMuch) {
		t.Errorf("in the rest: %v", err)
	}
}

// A slow login that prints without a newline shows life: it is waited
// for, as one that prints lines is.
func TestALoginThatPrintsDotsShowsLife(t *testing.T) {
	saved := personOpenLimit
	personOpenLimit = time.Second
	t.Cleanup(func() { personOpenLimit = saved })
	for name, pr := range map[string]string{"stdout": "printf .", "stderr": "printf . >&2"} {
		t.Run(name, func(t *testing.T) {
			p, _ := countingPool(t, always("for i in 1 2 3 4 5 6; do "+pr+"; sleep 0.4; done; "))
			ctx := AsPersonReading(context.Background())
			var wg sync.WaitGroup
			for i := range 2 {
				wg.Go(func() {
					if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 8*time.Second); err != nil {
						t.Errorf("reading %d: %v", i, err)
					}
				})
				time.Sleep(20 * time.Millisecond)
			}
			wg.Wait()
		})
	}
}

// Close forgets the rests and counts, with the rest of what it knew of
// the systems.
func TestCloseForgetsTheRests(t *testing.T) {
	p, n := countingPool(t, func(n int64) string {
		if n == 1 {
			return "yes banner; "
		}
		return ""
	})
	ctx := AsPersonReading(context.Background())
	p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second)
	if _, until := rested(p); until.IsZero() {
		t.Fatal("no rest")
	}
	p.Close()
	if r, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second); err != nil || r.Stdout != "x\n" || n.Load() != 2 {
		t.Errorf("after Close: %d logins, %q %v", n.Load(), r.Stdout, err)
	}
}

// A rest after refused logins, or a login that prints too much, holds
// beside an older session that still answers: its answers do not end it,
// so two readings at once make no more than a few logins.
func TestARestHoldsBesideAnOlderSessionThatAnswers(t *testing.T) {
	for name, pre := range map[string]string{
		"refused":         "echo no more >&2; exit 5; ",
		"prints too much": "yes b; ",
	} {
		t.Run(name, func(t *testing.T) {
			p, n := countingPool(t, func(n int64) string {
				if n > 1 {
					return pre
				}
				return ""
			})
			ctx := AsPersonReading(context.Background())
			if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second); err != nil {
				t.Fatal(err)
			}
			t0 := time.Now()
			var wg sync.WaitGroup
			var ok atomic.Int64
			for range 2 {
				wg.Go(func() {
					for time.Since(t0) < 1500*time.Millisecond {
						if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second); err == nil {
							ok.Add(1)
						}
					}
				})
			}
			wg.Wait()
			if n.Load()-1 > 3 || ok.Load() == 0 {
				t.Errorf("in 1.5 s: %d logins that failed, %d readings answered on the older session", n.Load()-1, ok.Load())
			}
		})
	}
}

// A count of refused logins is ended only by a login begun after the
// first of them.
func TestARefusalCountEndsOnlyByANewerLogin(t *testing.T) {
	p, _ := countingPool(t, always(""))
	id := channelID("cluster", "k") + personChannel
	p.mu.Lock()
	p.refused[id] = refusals{n: 1, since: time.Now().Add(time.Hour)}
	p.mu.Unlock()
	if _, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"echo", "x"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	r, ok := p.refused[id]
	p.refused[id] = refusals{n: 1, since: time.Now().Add(-time.Hour)}
	p.mu.Unlock()
	if !ok || r.n != 1 {
		t.Errorf("a login older than the refusals ended their count: %+v %v", r, ok)
	}
	p.Close()
	p.mu.Lock()
	p.refused[id] = refusals{n: 1, since: time.Now()}
	p.mu.Unlock()
	if _, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"echo", "x"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	_, ok = p.refused[id]
	p.mu.Unlock()
	if ok {
		t.Error("a login newer than the refusals left their count")
	}
}

// An output file a cleaner removes after the command ends, with the pid
// file still there, never makes an empty answer: the reading is made again
// and then says the folder is gone, in POSIX mode too.
func TestAnOutputFileRemovedNeverMakesAnEmptyAnswer(t *testing.T) {
	for _, file := range []string{"o", "e"} {
		for _, posix := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s posix %v", file, posix), func(t *testing.T) {
				var n atomic.Int64
				p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
					n.Add(1)
					c := exec.Command("bash", "-c", command)
					if posix {
						c.Env = append(os.Environ(), "POSIXLY_CORRECT=1")
					}
					return c
				}})
				t.Cleanup(p.Shutdown)
				ctx := AsPersonReading(context.Background())
				r, err := p.RunHidden(ctx, "cluster", "k", []string{"sh", "-c", `echo hi; rm -f "${STUDIO_HF1%/*}/$0"`, file}, []string{"v"}, 10*time.Second)
				if err == nil || !errors.Is(err, ErrLoopFolderGone) {
					t.Errorf("%d logins: %q code %d, %v", n.Load(), r.Stdout, r.Code, err)
				}
				if r, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err == nil && r.Stdout != "x\n" {
					t.Errorf("after it: %q", r.Stdout)
				}
			})
		}
	}
}

// In a rest, a reading waits for the person's well session that is only
// busy, and is answered there; where that session ends meanwhile, it is
// told the rest's sentence at once, with when the Studio logs in again.
func TestInARestAReadingWaitsForABusyWellSession(t *testing.T) {
	for _, ends := range []bool{false, true} {
		t.Run(fmt.Sprintf("the session ends %v", ends), func(t *testing.T) {
			p, n := countingPool(t, func(n int64) string {
				if n == 2 {
					return "yes banner; "
				}
				return ""
			})
			ctx := AsPersonReading(context.Background())
			if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second); err != nil {
				t.Fatal(err)
			}
			// Busy for well under the rest's second where the reading is to be
			// answered there: with the rest over first, as on a slow machine,
			// the reading would rightly log in. And for well past the moment
			// it is ended where it ends.
			busy := "0.5"
			if ends {
				busy = "2"
			}
			first := make(chan time.Time, 1)
			go func() {
				p.Run(ctx, "cluster", "k", []string{"sleep", busy}, 5*time.Second)
				first <- time.Now()
			}()
			time.Sleep(100 * time.Millisecond)
			// The second login prints too much: the account rests.
			p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second)
			if _, until := rested(p); time.Until(until) < 500*time.Millisecond {
				t.Fatalf("no rest under way: %s", time.Until(until))
			}
			if ends {
				// The busy session ends, as one dropped does, while the
				// reading waits for it.
				time.AfterFunc(300*time.Millisecond, func() {
					p.mu.Lock()
					defer p.mu.Unlock()
					for _, cs := range p.channels {
						for _, c := range cs {
							c.mu.Lock()
							busy := len(c.queue) > 0
							c.mu.Unlock()
							if busy {
								c.kill()
							}
						}
					}
				})
			}
			r, err := p.Run(ctx, "cluster", "k", []string{"echo", "ok"}, 5*time.Second)
			got := time.Now()
			endedAt := <-first
			if !ends {
				if err != nil || r.Stdout != "ok\n" || n.Load() != 2 {
					t.Errorf("waited for the busy one: %d logins, %q %v", n.Load(), r.Stdout, err)
				}
				return
			}
			if !errors.Is(err, ErrLoginPrintsTooMuch) || !strings.Contains(err.Error(), "The Studio logs in again in 1 second.") || got.Sub(endedAt) > 500*time.Millisecond || n.Load() != 2 {
				t.Errorf("the busy one ended: told %v %s after it, %d logins", err, got.Sub(endedAt).Round(10*time.Millisecond), n.Load())
			}
		})
	}
}

// What a person reads in a rest is the reason and when the Studio logs in
// again.
func TestARestSaysWhenTheStudioLogsInAgain(t *testing.T) {
	p, _ := countingPool(t, always("echo 'login refused here' >&2; exit 1; "))
	ctx := AsPersonReading(context.Background())
	for range 2 {
		p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second)
	}
	_, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "login refused here") || !strings.HasSuffix(err.Error(), " The Studio logs in again in 1 second.") {
		t.Errorf("in the rest: %v", err)
	}
	if reason, left, ok := Resting(err); !ok || reason == nil || left <= 0 || left > time.Second {
		t.Errorf("Resting: %v %s %v", reason, left, ok)
	}
	for left, want := range map[time.Duration]string{40 * time.Second: "in 40 seconds.", 39100 * time.Millisecond: "in 40 seconds.", 300 * time.Millisecond: "in 1 second."} {
		if got := LogsInAgain(left); !strings.HasSuffix(got, want) {
			t.Errorf("%s: %q", left, got)
		}
	}
}

// Retiring the sessions older than a reading made again ends nothing that
// is well: the person's long reading under way on another session comes
// whole, and another person's sessions are not touched.
func TestRetiringLeavesWellReadingsAndOtherPeople(t *testing.T) {
	var logins sync.Map
	dir := t.TempDir()
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		v, _ := logins.LoadOrStore(key, new(atomic.Int64))
		v.(*atomic.Int64).Add(1)
		os.MkdirAll(filepath.Join(dir, key), 0o755)
		c := exec.Command("bash", "-c", command)
		c.Env = append(os.Environ(), "TMPDIR="+filepath.Join(dir, key))
		return c
	}})
	t.Cleanup(p.Shutdown)
	count := func(key string) int64 {
		v, ok := logins.Load(key)
		if !ok {
			return 0
		}
		return v.(*atomic.Int64).Load()
	}
	ask := func(key string, sh string) (string, error) {
		r, err := p.Run(AsPersonReading(context.Background()), "cluster", key, []string{"sh", "-c", sh}, 20*time.Second)
		return r.Stdout, err
	}
	ask("a", "echo x")
	idle, _ := filepath.Glob(filepath.Join(dir, "a", "studio-loop1.*"))
	long := make(chan string, 3)
	run := func(key, sh string) {
		go func() { o, err := ask(key, sh); long <- fmt.Sprint(key, " ", len(o), " ", err) }()
		time.Sleep(150 * time.Millisecond)
	}
	run("a", "sleep 0.6")
	run("a", "sleep 3; head -c 3000000 /dev/zero | tr '\\0' a")
	run("b", "sleep 3; echo x")
	ask("b", "echo x")
	<-long
	for _, f := range idle {
		os.RemoveAll(f)
	}
	nb := count("b")
	o, err := ask("a", "echo fine")
	x, y := <-long, <-long
	if o != "fine\n" || err != nil || strings.Count(x+y, "<nil>") != 2 || !strings.Contains(x+y, "a 3000000") || count("b") != nb {
		t.Errorf("a's reading on the session whose folder went: %q %v; under way meanwhile: %s | %s; b's logins %d to %d", o, err, x, y, nb, count("b"))
	}
}

// Refused, then mended on the system: with the same key the rest is waited
// out, then the reading goes and nothing of the rest is left; a new key is
// another account and reads at once.
func TestAMendedLoginReadsOnceItsRestEnds(t *testing.T) {
	var mended atomic.Bool
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		if mended.Load() || key == "new" {
			return exec.Command("bash", "-c", command)
		}
		return exec.Command("bash", "-c", "echo 'error: SSH username is not set' >&2; exit 1; "+command)
	}})
	t.Cleanup(p.Shutdown)
	ask := func(key string) (string, error) {
		r, err := p.Run(AsPersonReading(context.Background()), "cluster", key, []string{"echo", "x"}, 5*time.Second)
		return r.Stdout, err
	}
	ask("old")
	ask("old")
	mended.Store(true)
	if _, err := ask("old"); err == nil || !strings.Contains(err.Error(), "logs in again") {
		t.Errorf("mended, same key, in the rest: %v", err)
	}
	if o, err := ask("new"); err != nil || o != "x\n" {
		t.Errorf("a new key: %q %v", o, err)
	}
	_, until := rested(p)
	time.Sleep(time.Until(until.Add(50 * time.Millisecond)))
	if o, err := ask("old"); err != nil || o != "x\n" {
		t.Errorf("the same key after the rest: %q %v", o, err)
	}
	p.mu.Lock()
	left := len(p.rests) + len(p.refused)
	p.mu.Unlock()
	if left != 0 {
		t.Errorf("%d rests or counts left", left)
	}
}
