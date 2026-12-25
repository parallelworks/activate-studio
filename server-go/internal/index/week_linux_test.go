package index

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// weekEvents are what happens to a Studio with the folders' permissions on
// in an ordinary week, each run in a Studio of its own process
// (TestWeekChild) that is killed at some moment of it.
var weekEvents = []string{
	"a sync with changes",
	"index depth lowered, synced",
	"index depth raised, applied",
	"settings changed with nothing to apply, synced",
	"a type left out no longer",
	"a folder job",
	"a whole build",
	"a snapshot taken, a sync, the snapshot put back",
	"a full disk while it syncs",
	"a restart",
}

// A week's worth of ordinary events, each with a kill at a random moment
// and a start after it: the index stays on, is never built again whole
// where nothing was lost, and opens no private text.
func TestAWeekOfOrdinaryEvents(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	for i := range 12 {
		write(t, filepath.Join(f.kb, fmt.Sprintf("w%02d", i), "p.md"), fmt.Sprintf("qzjvweek%02d\n", i))
	}
	f.boot(f.kb).settled().sync()
	seed := time.Now().UnixNano()
	t.Logf("seed %d", seed)
	r := rand.New(rand.NewSource(seed))
	rebuilt := 0
	// The second day runs the events over what the first left. It costs
	// most of a minute, so it runs in go-race (on main) and not in the
	// checks of each pull request.
	days := 1
	if raceBuild {
		days = 2
	}
	for day := range days {
		for _, ev := range weekEvents {
			// Something changes in the library each time: files closed or
			// opened, one written.
			time.Sleep(1100 * time.Millisecond)
			mode := os.FileMode(0o600)
			if r.Intn(2) == 0 {
				mode = 0o644
			}
			for i := range 12 {
				os.Chmod(filepath.Join(f.kb, fmt.Sprintf("w%02d", i), "p.md"), mode)
			}
			write(t, filepath.Join(f.kb, "open", fmt.Sprintf("d%d.md", day)), ev+"\n")
			cmd := exec.Command(os.Args[0], "-test.run", "^TestWeekChild$")
			cmd.Env = append(os.Environ(), "WEEK_EVENT="+ev, "INDEX_ACCESS_KB="+f.kb, "INDEX_ACCESS_BASE="+f.base)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			mark := filepath.Join(filepath.Dir(f.kb), "week-go")
			for end := time.Now().Add(30 * time.Second); !exists(mark) && time.Now().Before(end); {
				time.Sleep(5 * time.Millisecond)
			}
			os.Remove(mark)
			kill := time.Duration(r.Intn(2500)) * time.Millisecond
			done := make(chan struct{})
			go func() { cmd.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(kill):
				cmd.Process.Signal(syscall.SIGKILL)
				<-done
			}
			os.Chmod(f.base, 0o755)
			g := f.boot(f.kb)
			rebuild := g.ix.inUse.Rebuild
			g.settled()
			if rebuild {
				rebuilt++
				t.Errorf("day %d, %s, killed after %s: built again whole: %s", day, ev, kill, g.ix.unknown)
				g = f.boot(f.kb).settled()
			}
			if g.a.FolderState() != app.FoldersOn {
				t.Fatalf("day %d, %s, killed after %s: %v %q", day, ev, kill, g.a.FolderState(), g.ix.unknown)
			}
			g.sync()
			n := 0
			for i := range 12 {
				n += len(openText(t, g.ix.P.GufiIndex, fmt.Sprintf("qzjvweek%02d", i)))
			}
			// Never the text of a file only its owner reads (open files'
			// text is there only at a depth that keeps text).
			if mode == 0o600 && n != 0 {
				t.Errorf("day %d, %s: files only their owner reads, and their text open in %d", day, ev, n)
			}
			safe(t, g, fmt.Sprintf("day %d, %s", day, ev))
		}
	}
	t.Logf("%d events, built again whole %d times", days*len(weekEvents), rebuilt)
}

// TestWeekChild is a Studio that runs one event of the week.
func TestWeekChild(t *testing.T) {
	ev := os.Getenv("WEEK_EVENT")
	if ev == "" {
		t.Skip()
	}
	f := (&fixture{t: t, kb: os.Getenv("INDEX_ACCESS_KB"), base: os.Getenv("INDEX_ACCESS_BASE")}).boot(os.Getenv("INDEX_ACCESS_KB")).settled()
	os.WriteFile(filepath.Join(filepath.Dir(f.kb), "week-go"), nil, 0o600)
	switch ev {
	case "a sync with changes", "a restart":
		f.sync()
	case "index depth lowered, synced":
		f.do("PUT", "/api/index/settings", map[string]any{"depth": "names"})
		f.sync()
	case "index depth raised, applied":
		f.do("PUT", "/api/index/settings", map[string]any{"depth": "text"})
		f.sync()
	case "settings changed with nothing to apply, synced":
		f.do("PUT", "/api/index/settings", map[string]any{"threads": 2})
		f.sync()
	case "a type left out no longer":
		f.do("PUT", "/api/index/skip", map[string]any{"dirs": []string{"node_modules"}, "types": []string{}})
		f.settled()
		f.sync()
	case "a folder job":
		f.do("POST", "/api/index/dir", map[string]any{"dir": "open"})
		f.settled()
	case "a whole build":
		if j, err := f.ix.StartBuild(); err == nil {
			f.finished(j.ID)
		}
	case "a snapshot taken, a sync, the snapshot put back":
		d := state.Dir{Base: f.base}
		snap, err := d.TakeSnapshot(state.SnapshotOpts{From: "test", Reason: "a week"})
		if err != nil {
			t.Fatal(err)
		}
		f.sync()
		if _, err := d.RestoreSnapshot(snap.ID, "test"); err != nil {
			t.Fatal(err)
		}
	case "a full disk while it syncs":
		// A stand-in: nothing can be written in INDEX_BASE.
		os.Chmod(f.base, 0o555)
		f.sync()
		os.Chmod(f.base, 0o755)
	}
	time.Sleep(3 * time.Second)
}

// The reviewer's ordinary events, each run to its end, then a start: on,
// never built again whole. And a sync stopped while it applies a raised
// depth, after the state is written and before the depth record.
func TestOrdinaryEventsKeepItOn(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		name string
		do   func(f, g *fixture)
	}{
		{"index depth lowered, synced", func(f, g *fixture) {
			g.do("PUT", "/api/index/settings", map[string]any{"depth": "names"})
			g.sync()
		}},
		{"index depth lowered, synced twice with a change between", func(f, g *fixture) {
			g.do("PUT", "/api/index/settings", map[string]any{"depth": "names"})
			g.sync()
			time.Sleep(1100 * time.Millisecond)
			write(t, filepath.Join(f.kb, "open", "n.md"), "x\n")
			g.sync()
		}},
		{"a file type left out no longer, depth names", func(f, g *fixture) {
			g.do("PUT", "/api/index/skip", map[string]any{"dirs": []string{"node_modules"}, "types": []string{}})
			time.Sleep(time.Second)
			g.settled()
			g.sync()
		}},
		{"settings changed with nothing to apply", func(f, g *fixture) {
			g.do("PUT", "/api/index/settings", map[string]any{"threads": 3})
			g.sync()
		}},
		{"a folder job", func(f, g *fixture) {
			g.do("POST", "/api/index/dir", map[string]any{"dir": "open"})
			g.settled()
		}},
		{"a whole build", func(f, g *fixture) {
			j, _ := g.ix.StartBuild()
			g.finished(j.ID)
		}},
		{"stopped while a raised depth is applied", func(f, g *fixture) {
			g.do("PUT", "/api/index/settings", map[string]any{"depth": "names"})
			g.sync()
			time.Sleep(1100 * time.Millisecond)
			for i := range 300 {
				write(t, filepath.Join(f.kb, fmt.Sprintf("d%03d", i), "n.md"), "some text here\n")
			}
			g.do("PUT", "/api/index/settings", map[string]any{"depth": "text"})
			before, _ := os.Stat(g.ix.P.SweepState)
			done := make(chan struct{})
			go func() { g.sync(); close(done) }()
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
				if st, err := os.Stat(g.ix.P.SweepState); err == nil && !st.ModTime().Equal(before.ModTime()) {
					break
				}
			}
			time.Sleep(150 * time.Millisecond)
			g.do("POST", "/api/index/cancel", nil)
			<-done
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := stepsFixture(t, true)
			g := f.boot(f.kb).settled()
			g.sync()
			c.do(f, g)
			h := f.boot(f.kb)
			rebuild := h.ix.inUse.Rebuild
			h.settled()
			if rebuild || h.a.FolderState() != app.FoldersOn {
				t.Errorf("%v, built again whole %v: %q", h.a.FolderState(), rebuild, h.ix.unknown)
			}
			safe(t, h, c.name)
		})
	}
}
