//go:build linux

package transfers

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Measurements, not run in CI: a working query that says nothing for 60 s
// beside a large upload on a slow uplink, and a silent query on a network
// that drops everything for 15 s. ssh has one TCP stream for the whole
// master, so a question of the master (remote/answer.go) waits behind the
// upload data queued before it.
//
// They run in a network of the test's own where, as root and before the
// test, lo is shaped: packets to STUDIO_TEST_SHAPED_PORT (the uplink to
// Lab disk's sshd, which listens there) go through
//
//	tc qdisc add dev lo parent 1:1 handle 10: tbf rate 1mbit burst 32kbit limit 1mb
//
// (or 256kbit), the rest has 10 ms of delay, and a file "drop" in
// STUDIO_TEST_SHAPE_CTL makes every packet lost for 15 s (netem loss
// 100%). STUDIO_TEST_SHAPED=upload or drop picks the measurement.
func shaped(t *testing.T, what string) string {
	if os.Getenv("STUDIO_TEST_SHAPED") != what || os.Getenv("STUDIO_TEST_SHAPED_PORT") == "" {
		t.Skip("a measurement on a shaped link; see shaped_sshd_test.go")
	}
	return os.Getenv("STUDIO_TEST_SHAPE_CTL")
}

// silentQueries runs a query on a kept session and a call run once on
// Lab disk's shared connection, each saying nothing for secs, and gives
// what each came to.
func (r *sshdRig) silentQueries(t *testing.T, secs int) []string {
	t.Helper()
	site := r.diskSite(t)
	argv := []string{"sh", "-c", fmt.Sprintf("sleep %d; echo done", secs)}
	out := make([]string, 2)
	var wg sync.WaitGroup
	// What a question of the master (remote/answer.go) takes meanwhile,
	// asked every 2 s the same way: the far side's confirmation of a
	// session that runs `true`.
	sampling, sampled := make(chan struct{}), make(chan struct{})
	var samples []string
	go func() {
		defer close(sampled)
		base, _, _ := r.p.RemoteShell(site, "")
		argv := append([]string{"ssh", "-o", "ControlMaster=no", "-o", "ProxyCommand=false", "-T", "-v"}, base[1:]...)
		// The pool's argv ends with the destination.
		argv = append(argv, "true")
		for {
			select {
			case <-sampling:
				return
			case <-time.After(2 * time.Second):
			}
			began := time.Now()
			cmd := exec.Command(argv[0], argv[1:]...)
			e, _ := cmd.StderrPipe()
			cmd.Start()
			got := "no answer in 20 s"
			seen := make(chan struct{})
			go func() {
				sc := bufio.NewScanner(e)
				for sc.Scan() {
					if strings.Contains(sc.Text(), "master session id") {
						close(seen)
						break
					}
				}
				io.Copy(io.Discard, e)
			}()
			select {
			case <-seen:
				got = time.Since(began).Round(100 * time.Millisecond).String()
			case <-time.After(20 * time.Second):
			}
			cmd.Process.Kill()
			cmd.Wait()
			samples = append(samples, got)
		}
	}()
	for i, name := range []string{"query (kept session)", "call run once"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			began := time.Now()
			var res remote.Result
			var err error
			if i == 0 {
				res, err = r.p.Run(press(), site, "", argv, time.Duration(secs+300)*time.Second)
			} else {
				res, err = r.p.RunOnce(press(), site, "", argv, time.Duration(secs+300)*time.Second, nil)
			}
			took := time.Since(began).Round(100 * time.Millisecond)
			if err != nil {
				out[i] = fmt.Sprintf("%s: CUT after %v: %v", name, took, err)
			} else {
				out[i] = fmt.Sprintf("%s: answered %q after %v", name, strings.TrimSpace(res.Stdout), took)
			}
		}()
		time.Sleep(200 * time.Millisecond)
	}
	wg.Wait()
	close(sampling)
	<-sampled
	return append(out, "the master's answer, every 2 s: "+strings.Join(samples, " "))
}

func (r *sshdRig) diskSite(t *testing.T) string {
	site, err := r.s.d.Settings.Load().SavedLocations[1].site()
	if err != nil {
		t.Fatal(err)
	}
	return site
}

// countingReader counts what goes through it.
type countingReader struct {
	r     io.Reader
	n     int64
	moved func()
	sync.Mutex
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 && c.moved != nil {
		c.moved()
	}
	c.Lock()
	c.n += int64(n)
	c.Unlock()
	return n, err
}

func (c *countingReader) count() int64 {
	c.Lock()
	defer c.Unlock()
	return c.n
}

// An upload of 64 MB to Lab disk, each way the Studio or a person makes
// one, with a query silent for 60 s beside it once the upload has filled
// the link's queue.
func TestMeasureASilentQueryBesideAnUpload(t *testing.T) {
	shaped(t, "upload")
	const mb = 64
	hows := []string{"helper", "rsync", "sftp", "terminal", "terminal-heard", "scp"}
	if v := os.Getenv("STUDIO_TEST_SHAPED_HOWS"); v != "" {
		hows = strings.Split(v, ",")
	}
	for _, how := range hows {
		t.Run(how, func(t *testing.T) {
			r := newSSHDRig(t, "Subsystem sftp internal-sftp")
			if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
				t.Fatal(err)
			}
			r.bigFile(t, "big", mb)
			src := filepath.Join(r.s.d.Home, "Downloads", "big", "data.bin")
			site := r.diskSite(t)
			var moved func() int64
			stop := func() {}
			switch how {
			case "helper", "rsync":
				q := req(ActionCopy, "computer:Downloads", []string{"big"}, "saved:disk", "in")
				q.Options.Mover = map[string]string{"helper": MoverCopy, "rsync": MoverRsync}[how]
				p, err := r.s.Plan(press(), single, q)
				if err != nil {
					t.Fatalf("plan: %v", err)
				}
				tr, err := r.s.Start(press(), single, p.ID, ByUser, "")
				if err != nil {
					t.Fatal(err)
				}
				moved = func() int64 { got, _ := r.s.Get(single, tr.ID); return got.Bytes.Done }
				stop = func() {
					r.s.Cancel(single, tr.ID)
					got, _ := r.s.Get(single, tr.ID)
					t.Logf("the upload: %s %s", got.State, got.Error)
				}
			case "sftp":
				ctx, cancel := context.WithCancel(context.Background())
				c, err := dialSFTP(ctx, PoolRunner{P: r.p}, site, "")
				if err != nil {
					t.Fatal(err)
				}
				f, _ := os.Open(src)
				cr := &countingReader{r: f}
				dst, err := c.Create(filepath.Join(r.data, "in", "sftp.bin"))
				if err != nil {
					t.Fatal(err)
				}
				go func() { io.Copy(dst, cr); dst.Close() }()
				moved = cr.count
				stop = func() { cancel(); c.Close(); f.Close() }
			case "scp":
				// scp, or any program, in a terminal of this computer: a
				// connection of its own to the same computer, which shares
				// the link and not the master.
				base, _, _ := r.p.RemoteShell(site, "")
				argv := append([]string{"-o", "ControlPath=none", "-o", "ControlMaster=no"}, base[1:]...)
				argv = append(argv, "cat > "+filepath.Join(r.data, "in", "scp.bin"))
				cmd := exec.Command("ssh", argv...)
				f, _ := os.Open(src)
				cr := &countingReader{r: f}
				cmd.Stdin = cr
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				moved = cr.count
				stop = func() { cmd.Process.Kill(); cmd.Wait(); f.Close() }
			case "terminal", "terminal-heard":
				// A paste, or scp, in a terminal: a session on the same
				// master that the pool does not see.
				cmd, err := r.p.Command(site, "", []string{"sh", "-c", "cat > " + filepath.Join(r.data, "in", "pasted.bin")})
				if err != nil {
					t.Fatal(err)
				}
				f, _ := os.Open(src)
				cr := &countingReader{r: f}
				cmd.Stdin = cr
				if how == "terminal-heard" {
					// As the Studio's terminal now counts what goes through
					// to a shell over the shared connection.
					cr.moved = r.p.Heard(site)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				moved = cr.count
				stop = func() { cmd.Process.Kill(); cmd.Wait(); f.Close() }
			}
			defer stop()
			// The queue fills: the upload has run 10 s.
			time.Sleep(10 * time.Second)
			at := moved()
			began := time.Now()
			res := r.silentQueries(t, 60)
			rate := float64(moved()-at) * 8 / 1000 / time.Since(began).Seconds()
			t.Logf("%s upload, %.0f kbit/s handed to ssh meanwhile (%d KB before the queries):", how, rate, at>>10)
			for _, l := range res {
				t.Log("  " + l)
			}
		})
	}
}

// A network that drops everything for 15 s, from 5 s into a query that
// is silent for 60 s.
func TestMeasureASilentQueryOverADrop(t *testing.T) {
	ctl := shaped(t, "drop")
	r := newSSHDRig(t)
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	time.AfterFunc(5*time.Second, func() { os.WriteFile(filepath.Join(ctl, "drop"), nil, 0o644) })
	res := r.silentQueries(t, 60)
	t.Logf("silent 60 s, everything lost from 5 s to 20 s (%v in all):", time.Since(began).Round(time.Second))
	for _, l := range res {
		t.Log("  " + l)
	}
	// And the next press.
	took := time.Now()
	_, err := r.s.Browse(press(), single, "saved:disk", nil)
	t.Logf("  the next listing: %v after %v", err, time.Since(took).Round(100*time.Millisecond))
}
