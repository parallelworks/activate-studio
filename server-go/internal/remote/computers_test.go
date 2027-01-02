package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// computersRig is a pool whose ssh -G and whoami are counted fakes: -G
// answers from g by the destination, whoami from who by the key.
type computersRig struct {
	p       *Pool
	base    string
	env     map[string]string
	gs      atomic.Int64
	whoamis atomic.Int64
	learned chan struct{}
}

func newComputersRig(t *testing.T, base string, g map[string]string, who map[string]string) *computersRig {
	t.Helper()
	r := &computersRig{base: base, env: map[string]string{}, learned: make(chan struct{}, 16)}
	r.p = New(Options{IndexBase: base, Getenv: func(k string) string { return r.env[k] },
		SSHLocal: func(args []string, _ time.Duration) LocalResult {
			if len(args) == 0 || args[0] != "-G" {
				return LocalResult{Code: 255}
			}
			r.gs.Add(1)
			out, ok := g[args[len(args)-1]]
			if !ok {
				return LocalResult{Code: 255}
			}
			return LocalResult{Code: 0, Stdout: out}
		},
		Whoami: func(_ context.Context, key string) (string, bool, error) {
			r.whoamis.Add(1)
			if name, ok := who[key]; ok {
				return name, true, nil
			}
			return "", false, errors.New("the platform did not answer")
		},
	})
	r.p.learned = func() { r.learned <- struct{}{} }
	t.Cleanup(r.p.Shutdown)
	return r
}

// said makes site's computer, as key reaches it, have said n processors.
func (r *computersRig) said(site, key string, n int) {
	e := &cpuEntry{done: make(chan struct{}), n: n, said: true}
	close(e.done)
	r.p.mu.Lock()
	r.p.cpus[channelID(site, key)] = e
	r.p.mu.Unlock()
}

func (r *computersRig) waitLearned(t *testing.T) {
	t.Helper()
	select {
	case <-r.learned:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was learned in the background")
	}
}

func sshSite(t *testing.T, dest string) string {
	t.Helper()
	s, err := SSHSite(dest, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// With nothing kept, the count is what it was: the variable, else the
// processors up to 16, else 4; and no ssh -G or whoami is run for it.
func TestThreadsWithNoSettingAreAsBefore(t *testing.T) {
	r := newComputersRig(t, t.TempDir(), map[string]string{}, map[string]string{})
	ssh := sshSite(t, "me@box.example.com")
	ctx := context.Background()
	r.said(ssh, "", 64)
	r.said("gpu", "k1", 8)
	r.p.SetDirect("pw://someone/direct", "k1", true)
	for _, c := range []struct {
		env        string
		site, key  string
		want       int
		wantFromed string
	}{
		{"", ssh, "", 16, FromProcessors},
		{"", "gpu", "k1", 8, FromProcessors},
		{"", "pw://someone/direct", "k1", 4, FromUnsaid},
		{"24", ssh, "", 24, FromVariable},
		{"24", "gpu", "k1", 24, FromVariable},
		{"1000", "gpu", "k1", 256, FromVariable},
		{"2.5", "gpu", "k1", 8, FromProcessors},
	} {
		r.env["STUDIO_REMOTE_THREADS"] = c.env
		if n := r.p.Threads(ctx, c.site, c.key); n != c.want {
			t.Errorf("%q on %s: %d threads, want %d", c.env, c.site, n, c.want)
		}
		if k := r.p.ThreadsKnown(c.site, c.key); k.N != c.want || k.From != c.wantFromed {
			t.Errorf("%q on %s: the page shows %+v", c.env, c.site, k)
		}
	}
	if r.gs.Load() != 0 || r.whoamis.Load() != 0 {
		t.Errorf("ssh -G %d times, whoami %d times, for counts with nothing kept", r.gs.Load(), r.whoamis.Load())
	}
	if _, err := os.Stat(filepath.Join(r.base, computersFile)); !os.IsNotExist(err) {
		t.Errorf("%s written with nothing kept: %v", computersFile, err)
	}
}

// The page asks nothing: a computer not asked yet is "not read", and one
// with more than 16 processors shows 16 and how many it has.
func TestThePageAsksNothing(t *testing.T) {
	r := newComputersRig(t, t.TempDir(), map[string]string{}, map[string]string{})
	if k := r.p.ThreadsKnown("gpu", "k1"); k.From != FromNotRead {
		t.Errorf("not asked yet: %+v", k)
	}
	r.said("gpu", "k1", 64)
	if k := r.p.ThreadsKnown("gpu", "k1"); k != (ThreadCount{N: 16, From: FromProcessors, CPUs: 64}) {
		t.Errorf("64 processors: %+v", k)
	}
	r.p.mu.Lock()
	r.p.cpusUnsaid[channelID("quiet", "k1")] = true
	r.p.mu.Unlock()
	if k := r.p.ThreadsKnown("quiet", "k1"); k.N != 4 || k.From != FromUnsaid {
		t.Errorf("a computer that did not say: %+v", k)
	}
}

// A computer's own count comes first, then the variable, then its
// processors; empty takes it back; it is kept across a start.
func TestAComputersOwnCountComesFirst(t *testing.T) {
	base := t.TempDir()
	g := map[string]string{"me@box.example.com": "user me\nhostname box.example.com\nport 22\n", "box": "user other\nhostname box.example.com\nport 22\n"}
	r := newComputersRig(t, base, g, map[string]string{})
	ctx := context.Background()
	ssh := sshSite(t, "me@box.example.com")
	alias := sshSite(t, "box")
	r.said(ssh, "", 64)
	r.said(alias, "", 64)
	r.env["STUDIO_REMOTE_THREADS"] = "24"
	if err := r.p.SetThreads(ctx, ssh, "", 48); err != nil {
		t.Fatal(err)
	}
	if n := r.p.Threads(ctx, ssh, ""); n != 48 {
		t.Errorf("set 48, the next query takes %d", n)
	}
	// The other spelling, reached once (as the library list does), is the
	// same computer.
	r.p.ReachedHost(alias)
	if k := r.p.ThreadsKnown(alias, ""); k != (ThreadCount{N: 48, From: FromComputer}) {
		t.Errorf("the alias of the same computer: %+v", k)
	}
	q := newComputersRig(t, base, g, map[string]string{})
	q.p.ReachedHost(ssh)
	if n := q.p.Threads(ctx, ssh, ""); n != 48 {
		t.Errorf("after a start: %d", n)
	}
	if err := r.p.SetThreads(ctx, ssh, "", 0); err != nil {
		t.Fatal(err)
	}
	if k := r.p.ThreadsKnown(ssh, ""); k.N != 24 || k.From != FromVariable {
		t.Errorf("taken back: %+v", k)
	}
	for _, n := range []int{-1, 257} {
		if err := r.p.SetThreads(ctx, ssh, "", n); !errors.Is(err, ErrThreads) {
			t.Errorf("%d: %v", n, err)
		}
	}
}

// Two computers behind two jumps can have the same host name and port:
// a count for one is not the other's.
func TestTwoComputersBehindTwoJumps(t *testing.T) {
	g := map[string]string{
		"a": "user me\nhostname node01\nport 22\nproxyjump gate-a.example.com\n",
		"b": "user me\nhostname node01\nport 22\nproxyjump gate-b.example.com\n",
		"c": "user me\nhostname 127.0.0.1\nport 22\nproxycommand ssh -W %h:%p gate-a.example.com\n",
		"d": "user me\nhostname 127.0.0.1\nport 22\nproxycommand ssh -W %h:%p gate-b.example.com\n",
	}
	r := newComputersRig(t, t.TempDir(), g, map[string]string{})
	ctx := context.Background()
	a, b, c, d := sshSite(t, "a"), sshSite(t, "b"), sshSite(t, "c"), sshSite(t, "d")
	for _, s := range []string{a, b, c, d} {
		r.said(s, "", 8)
	}
	if err := r.p.SetThreads(ctx, a, "", 32); err != nil {
		t.Fatal(err)
	}
	if err := r.p.SetThreads(ctx, c, "", 12); err != nil {
		t.Fatal(err)
	}
	r.p.ReachedHost(b)
	r.p.ReachedHost(d)
	for site, want := range map[string]int{a: 32, b: 8, c: 12, d: 8} {
		if n := r.p.Threads(ctx, site, ""); n != want {
			t.Errorf("%s: %d threads, want %d", SiteName(site), n, want)
		}
	}
}

// A site over ssh not reached yet is learned in the background where a
// count is kept for a computer over ssh, and takes it from the next query.
func TestASiteNotReachedYetIsLearnedInTheBackground(t *testing.T) {
	base := t.TempDir()
	g := map[string]string{"me@box.example.com": "user me\nhostname box.example.com\nport 22\n"}
	r := newComputersRig(t, base, g, map[string]string{})
	ctx := context.Background()
	ssh := sshSite(t, "me@box.example.com")
	if err := r.p.SetThreads(ctx, ssh, "", 40); err != nil {
		t.Fatal(err)
	}
	q := newComputersRig(t, base, g, map[string]string{})
	q.said(ssh, "", 8)
	if n := q.p.Threads(ctx, ssh, ""); n != 8 {
		t.Errorf("before it is reached: %d", n)
	}
	q.waitLearned(t)
	if n := q.p.Threads(ctx, ssh, ""); n != 40 {
		t.Errorf("the next query: %d", n)
	}
}

// Two people's own "gpu" are two computers: one count, saved in full, is
// the one person's, and reaches those the cluster is shared with.
func TestTwoPeoplesGpuAndOneCount(t *testing.T) {
	base := t.TempDir()
	who := map[string]string{"key-alice": "alice", "key-bob": "bob", "key-alice-2": "alice"}
	r := newComputersRig(t, base, map[string]string{}, who)
	ctx := context.Background()
	for _, k := range []string{"key-alice", "key-bob", "key-alice-2"} {
		r.said("gpu", k, 8)
		r.said("pw://alice/gpu", k, 8)
	}
	if err := r.p.SetThreads(ctx, "gpu", "key-alice", 64); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(base, computersFile))
	if !strings.Contains(string(b), `"pw://alice/gpu":64`) || strings.Contains(string(b), `"gpu":`) || strings.Contains(string(b), "key-alice") {
		t.Errorf("kept %s", b)
	}
	if n := r.p.Threads(ctx, "gpu", "key-alice"); n != 64 {
		t.Errorf("alice's gpu: %d", n)
	}
	if n := r.p.Threads(ctx, "pw://alice/gpu", "key-bob"); n != 64 {
		t.Errorf("alice's gpu shared with bob: %d", n)
	}
	// Bob's own gpu: his account is learned once, it is not alice's count.
	if n := r.p.Threads(ctx, "gpu", "key-bob"); n != 8 {
		t.Errorf("bob's own gpu: %d", n)
	}
	r.waitLearned(t)
	if n := r.p.Threads(ctx, "gpu", "key-bob"); n != 8 {
		t.Errorf("bob's own gpu, his account known: %d", n)
	}
	if n := r.whoamis.Load(); n != 2 {
		t.Errorf("whoami %d times, want alice's at Save and bob's once", n)
	}
	// After a start the accounts are known; a new key of alice's is
	// learned once, and takes her count from the next search.
	q := newComputersRig(t, base, map[string]string{}, who)
	q.said("gpu", "key-alice", 8)
	q.said("gpu", "key-alice-2", 8)
	if n := q.p.Threads(ctx, "gpu", "key-alice"); n != 64 {
		t.Errorf("after a start: %d", n)
	}
	if n := q.p.Threads(ctx, "gpu", "key-alice-2"); n != 8 {
		t.Errorf("a new key, its account not known: %d", n)
	}
	q.waitLearned(t)
	if n := q.p.Threads(ctx, "gpu", "key-alice-2"); n != 64 {
		t.Errorf("a new key, once learned: %d", n)
	}
}

// Save never keeps a count under a bare name: where whoami fails, it
// fails and keeps nothing.
func TestASaveWhoseAccountCannotBeReadFails(t *testing.T) {
	base := t.TempDir()
	r := newComputersRig(t, base, map[string]string{}, map[string]string{})
	err := r.p.SetThreads(context.Background(), "gpu", "key-carol", 8)
	if err == nil || !strings.Contains(err.Error(), "account") {
		t.Errorf("saved with no account: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, computersFile)); !os.IsNotExist(err) {
		t.Errorf("%s written: %v", computersFile, err)
	}
}

// A cluster name with no count kept anywhere runs nothing to learn its
// account.
func TestNoCountKeptLearnsNothing(t *testing.T) {
	base := t.TempDir()
	who := map[string]string{"key-alice": "alice"}
	r := newComputersRig(t, base, map[string]string{}, who)
	ctx := context.Background()
	if err := r.p.SetThreads(ctx, "pw://alice/other", "key-alice", 8); err != nil {
		t.Fatal(err)
	}
	r.said("gpu", "key-dan", 8)
	r.p.Threads(ctx, "gpu", "key-dan")
	r.p.Threads(ctx, sshSite(t, "me@box.example.com"), "")
	time.Sleep(100 * time.Millisecond)
	if r.whoamis.Load() != 0 || r.gs.Load() != 0 {
		t.Errorf("whoami %d, ssh -G %d, with no count that could be theirs", r.whoamis.Load(), r.gs.Load())
	}
}

// A damaged or unreadable file is no settings, never a failed count.
func TestADamagedFileIsNoSettings(t *testing.T) {
	for name, make := range map[string]func(string) error{
		"damaged":    func(f string) error { return os.WriteFile(f, []byte(`{"threads": {"pw://alice/gpu": 6`), 0o600) },
		"unreadable": func(f string) error { return os.Mkdir(f, 0o700) },
		"out of range": func(f string) error {
			return os.WriteFile(f, []byte(`{"threads": {"pw://alice/gpu": 999}}`), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			if err := make(filepath.Join(base, computersFile)); err != nil {
				t.Fatal(err)
			}
			r := newComputersRig(t, base, map[string]string{}, map[string]string{})
			r.said("pw://alice/gpu", "k", 8)
			if n := r.p.Threads(context.Background(), "pw://alice/gpu", "k"); n != 8 {
				t.Errorf("%d threads", n)
			}
		})
	}
}

// A file whose counts were not read is not written over: a damaged one is
// kept aside by the next save, one that cannot be read refuses it, and one
// put right since counts again with no restart, with what it held.
func TestCountsNotReadAreNotWrittenOver(t *testing.T) {
	ctx := context.Background()
	const cut = `{"threads": {"pw://alice/gpu": 6`
	held := func(f string) string {
		for _, h := range unread.HeldFiles() {
			if h.File == f {
				return h.Title
			}
		}
		return ""
	}
	t.Run("damaged", func(t *testing.T) {
		base := t.TempDir()
		f := filepath.Join(base, computersFile)
		os.WriteFile(f, []byte(cut), 0o600)
		r := newComputersRig(t, base, map[string]string{}, map[string]string{})
		r.said("pw://alice/gpu", "k", 8)
		if b, _ := os.ReadFile(f); string(b) != cut || held(f) != "computers.json could not be read" {
			t.Errorf("before a save: %q, the notice %q", b, held(f))
		}
		if err := r.p.SetThreads(ctx, "pw://alice/other", "k", 5); err != nil {
			t.Fatal(err)
		}
		kept, _ := filepath.Glob(filepath.Join(base, unread.Dir, computersFile+".*"))
		if len(kept) != 1 {
			t.Fatalf("kept aside: %v", kept)
		}
		if b, _ := os.ReadFile(kept[0]); string(b) != cut {
			t.Errorf("kept %q", b)
		}
		if b, _ := os.ReadFile(f); !strings.Contains(string(b), `"pw://alice/other":5`) || held(f) != "" {
			t.Errorf("saved %q, the notice %q", b, held(f))
		}
	})
	t.Run("repaired", func(t *testing.T) {
		base := t.TempDir()
		f := filepath.Join(base, computersFile)
		os.WriteFile(f, []byte(cut), 0o600)
		r := newComputersRig(t, base, map[string]string{}, map[string]string{})
		r.said("pw://alice/gpu", "k", 8)
		os.WriteFile(f, []byte(cut+"}}"), 0o600)
		if k := r.p.ThreadsKnown("pw://alice/gpu", "k"); k.N != 6 || k.From != FromComputer {
			t.Errorf("once repaired: %+v", k)
		}
		if err := r.p.SetThreads(ctx, "pw://alice/other", "k", 5); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(f); !strings.Contains(string(b), `"pw://alice/gpu":6`) || !strings.Contains(string(b), `"pw://alice/other":5`) {
			t.Errorf("saved %q", b)
		}
	})
	t.Run("cannot be read", func(t *testing.T) {
		base := t.TempDir()
		f := filepath.Join(base, computersFile)
		os.WriteFile(f, []byte(cut+"}}"), 0o600)
		was := unread.ReadFile
		t.Cleanup(func() { unread.ReadFile = was })
		unread.ReadFile = func(p string) ([]byte, error) {
			if p == f {
				return nil, &os.PathError{Op: "open", Path: p, Err: os.ErrPermission}
			}
			return was(p)
		}
		r := newComputersRig(t, base, map[string]string{}, map[string]string{"k2": "alice"})
		r.said("pw://alice/gpu", "k", 8)
		if err := r.p.SetThreads(ctx, "pw://alice/other", "k", 5); err == nil || !strings.Contains(err.Error(), "computers.json in the Studio's data folder could not be read") {
			t.Errorf("a save: %v", err)
		}
		// An account learned meanwhile is known, and not saved over it.
		if name, err := r.p.Account(ctx, "k2"); name != "alice" || err != nil {
			t.Errorf("account %q %v", name, err)
		}
		if b, _ := os.ReadFile(f); string(b) != cut+"}}" {
			t.Errorf("written over: %q", b)
		}
		unread.ReadFile = was
		if k := r.p.ThreadsKnown("gpu", "k2"); k.N != 6 || k.From != FromComputer {
			t.Errorf("once it reads, by the account learned: %+v", k)
		}
	})
}
