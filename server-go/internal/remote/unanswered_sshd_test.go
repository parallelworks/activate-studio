//go:build !windows

package remote

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var saidSecs = regexp.MustCompile(` did not answer in (\d+) seconds\.`)

// saysItsWait fails the test unless err is the words of a computer that
// did not answer, with the seconds the call took in all.
func saysItsWait(t *testing.T, what string, err error, took time.Duration) {
	t.Helper()
	m := saidSecs.FindStringSubmatch(errText(err))
	if m == nil {
		t.Fatalf("%s: %v after %v", what, err, took)
	}
	n, _ := strconv.Atoi(m[1])
	if d := time.Duration(n)*time.Second - took; d > 1500*time.Millisecond || d < -1500*time.Millisecond {
		t.Fatalf("%s says %d s, took %v", what, n, took)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// A request that waits for a new session over a connection to a computer
// that froze (the one session there busy, as when a search runs two
// commands at once) ends in the time a request on a session would, with
// the computer's name and the whole time it waited, a proof before it
// included; nobody signs in. Before, it waited for the session until its
// own time or its caller's, as a search did up to its time limit.
func TestARequestWaitingForASessionOnAFrozenComputerEndsInItsOwnTime(t *testing.T) {
	longest := quickAsk(t)
	s := startSSHD(t)
	if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	before := s.signIns()
	busy := make(chan error, 1)
	go func() {
		_, err := s.p.Run(Auto(context.Background()), s.site, "", []string{"sleep", "60"}, 90*time.Second)
		busy <- err
	}()
	time.Sleep(500 * time.Millisecond)
	s.freeze()
	// The busy one marks the connection silent: the press proves it first.
	time.Sleep(silentMin + 200*time.Millisecond)
	began := time.Now()
	_, err := s.p.Run(press(), s.site, "", []string{"echo", "q"}, 60*time.Second)
	took := time.Since(began)
	saysItsWait(t, "the press", err, took)
	if took > proofMax+longest {
		t.Fatalf("the press took %v", took)
	}
	t.Logf("the press: %v after %v", err, took.Round(100*time.Millisecond))
	if e := <-busy; e == nil || !strings.Contains(e.Error(), " did not answer in ") {
		t.Fatalf("the busy request: %v", e)
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
}

// Requests behind one that its master found not answering, on the same
// session, are told the same, each with its own wait, never that the ssh
// session ended.
func TestRequestsBehindOneCutAreToldTheComputerDidNotAnswer(t *testing.T) {
	quickAsk(t)
	s := startSSHD(t)
	s.p.poolMax = 1
	if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	before := s.signIns()
	s.dropOld()
	var wg sync.WaitGroup
	errs := make([]error, 3)
	took := make([]time.Duration, 3)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			b := time.Now()
			_, errs[i] = s.p.Run(Auto(context.Background()), s.site, "", []string{"echo", "q"}, 60*time.Second)
			took[i] = time.Since(b)
		}(i)
		time.Sleep(700 * time.Millisecond)
	}
	wg.Wait()
	for i, err := range errs {
		saysItsWait(t, "request "+strconv.Itoa(i+1), err, took[i])
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
}

// A call its caller gives up on at its own limit (a search at its time
// limit) before the master's question has run out: the pool can say
// whether the computer answered at all meanwhile. Frozen, it did not; a
// slow command on a working connection did. Nobody signs in.
func TestACallGivenUpOnKnowsWhetherTheComputerAnswered(t *testing.T) {
	quick(t)
	was := [...]time.Duration{askFirst, askAgain, answerWait, answerSure}
	askFirst, askAgain, answerWait, answerSure = time.Second, 30*time.Second, 20*time.Second, time.Second
	t.Cleanup(func() { askFirst, askAgain, answerWait, answerSure = was[0], was[1], was[2], was[3] })
	s := startSSHD(t)
	if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	before := s.signIns()

	began := time.Now()
	// Calls the Studio makes by itself, so no press proves the connection.
	ctx, cancel := context.WithTimeout(Auto(context.Background()), 4*time.Second)
	_, err := s.p.Run(ctx, s.site, "", []string{"sh", "-c", "sleep 6; echo done"}, 120*time.Second)
	if err == nil || ctx.Err() == nil {
		t.Fatalf("the slow command: %v", err)
	}
	if s.p.Unanswered(s.site, began) {
		t.Fatal("a slow command on a working connection taken for a computer that did not answer")
	}
	cancel()

	s.dropOld()
	began = time.Now()
	ctx, cancel = context.WithTimeout(Auto(context.Background()), 4*time.Second)
	defer cancel()
	_, err = s.p.Run(ctx, s.site, "", []string{"echo", "q"}, 120*time.Second)
	if err == nil || ctx.Err() == nil {
		t.Fatalf("the call on the dead connection: %v", err)
	}
	if !s.p.Unanswered(s.site, began) {
		t.Fatal("a computer that did not answer is not said so")
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
}

// A request riding on a connection that a press then proves dead and
// renews is told so in plain words, on a kept session, and by a call run
// once where ssh does not go on by itself over a new connection: never
// ssh's own words, and nothing is asked again for it. The sign-ins are
// the press's (its proof's and the new connection's), and a call run once
// that went on by itself made the new connection the press rode on.
func TestARequestCutByARenewalSaysSoInPlainWords(t *testing.T) {
	for _, kept := range []bool{false, true} {
		name := "run once"
		if kept {
			name = "kept session"
		}
		t.Run(name, func(t *testing.T) {
			quick(t)
			// The request's own watch waits past the proof.
			was := [...]time.Duration{askFirst, answerWait}
			askFirst, answerWait = 8*time.Second, 5*time.Second
			t.Cleanup(func() { askFirst, answerWait = was[0], was[1] })
			s := startSSHD(t)
			if kept {
				if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
					t.Fatal(err)
				}
			} else {
				s.shareUp()
			}
			before := s.signIns()
			s.dropOld()
			s.quiet()
			type res struct {
				out string
				err error
			}
			read := make(chan res, 1)
			go func() {
				var r Result
				var err error
				if kept {
					r, err = s.p.Run(Auto(context.Background()), s.site, "", []string{"echo", "found"}, 30*time.Second)
				} else {
					r, err = s.p.RunOnce(Auto(context.Background()), s.site, "", []string{"echo", "found"}, 30*time.Second, strings.NewReader("in"))
				}
				read <- res{strings.TrimSpace(r.Stdout), err}
			}()
			time.Sleep(300 * time.Millisecond)
			r, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil)
			if err != nil || strings.TrimSpace(r.Stdout) != "y" {
				t.Fatalf("the press: %+v %v", r, err)
			}
			plain := SiteName(s.site) + ": the connection to it ended while this ran. Press again to go over a new one."
			select {
			case got := <-read:
				switch {
				case kept && errText(got.err) != plain:
					t.Fatalf("the request: %q %v", got.out, got.err)
				case !kept && !(got.err == nil && got.out == "found") && errText(got.err) != plain:
					t.Fatalf("the call run once: %q %v", got.out, got.err)
				}
				t.Logf("the request: %q %v", got.out, got.err)
			case <-time.After(15 * time.Second):
				t.Fatal("the request did not end")
			}
			if n := s.signIns(); n != before+2 {
				t.Fatalf("sign-ins: %d, want %d (the proof's and the new connection's)", n, before+2)
			}
		})
	}
}
