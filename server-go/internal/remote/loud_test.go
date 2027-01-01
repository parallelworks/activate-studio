package remote

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// loudPool is a pool whose person's sessions run pre, then the loop.
func loudPool(t *testing.T, pre string) *Pool {
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", pre+command)
	}})
	t.Cleanup(p.Shutdown)
	return p
}

// A person's login that prints too much (a banner without end, more than
// 1 MB before the loop starts, a line of its own longer than 64 KB or
// more than 1 MB of them once the loop runs) is dropped at once, and the
// reading says why in a sentence that says what to look at.
func TestALoginThatPrintsTooMuchIsDropped(t *testing.T) {
	for name, pre := range map[string]string{
		"a banner without end":              "yes banner; ",
		"1.1 MB before the loop":            "head -c 1100000 /dev/zero | tr '\\0' b | fold -w 100; ",
		"a line of 100 KB in the loop":      "( sleep 0.5; head -c 100000 /dev/zero | tr '\\0' b; echo ) & ",
		"lines without end in the loop":     "( sleep 0.5; exec yes banner ) & ",
		"1.1 MB of short lines in the loop": "( sleep 0.5; head -c 1100000 /dev/zero | tr '\\0' b | fold -w 100 ) & ",
	} {
		t.Run(name, func(t *testing.T) {
			p := loudPool(t, pre)
			t0 := time.Now()
			_, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"sleep", "3"}, 20*time.Second)
			took := time.Since(t0)
			if err == nil || !errors.Is(err, ErrLoginPrintsTooMuch) || !strings.Contains(err.Error(), "prints too much") || !strings.Contains(err.Error(), ".bashrc") {
				t.Errorf("after %s: %v", took.Round(10*time.Millisecond), err)
			}
			if took > 2900*time.Millisecond {
				t.Errorf("dropped after %s, not at once", took.Round(10*time.Millisecond))
			}
		})
	}
}

// A site's banner of 20 KB, in lines or in one line, and a line of 20 KB
// once the loop runs, are read past.
func TestABannerOfASiteIsReadPast(t *testing.T) {
	for name, pre := range map[string]string{
		"20 KB in lines":          "head -c 20000 /dev/zero | tr '\\0' b | fold -w 80; echo; ",
		"20 KB in one line":       "head -c 20000 /dev/zero | tr '\\0' b; echo; ",
		"a line of 20 KB in loop": "( sleep 0.3; head -c 20000 /dev/zero | tr '\\0' b; echo ) & ",
	} {
		t.Run(name, func(t *testing.T) {
			p := loudPool(t, pre)
			ctx := AsPersonReading(context.Background())
			for i := range 3 {
				r, err := p.Run(ctx, "cluster", "k", []string{"bash", "-c", "sleep 0.2; echo ok"}, 10*time.Second)
				if err != nil || r.Stdout != "ok\n" {
					t.Errorf("reading %d: %q %v", i, r.Stdout, err)
				}
			}
		})
	}
}
