package index

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// stoppingJob queues a build that, once stopped, ends only when release is
// closed, and returns its id once it runs.
func (f *fixture) stoppingJob(release <-chan struct{}) int {
	f.t.Helper()
	started := make(chan struct{})
	rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error {
		close(started)
		<-c.ctx.Done()
		<-release
		return c.ctx.Err()
	}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	<-started
	return rec.pub.ID
}

// drain runs the Studio's stop with the index lock held, and returns a
// channel closed when it is over.
func (f *fixture) drain() <-chan struct{} {
	if !f.a.Lock.Acquire(context.Background(), func(string) {}, 0) {
		f.t.Fatal("no index lock")
	}
	done := make(chan struct{})
	go func() {
		f.a.Drain("the test stops the Studio", 0)
		close(done)
	}()
	return done
}

// lastRun is the id and state of the last build in the record.
func (f *fixture) lastRun() (int, string) {
	var last struct {
		ID    int    `json:"id"`
		State string `json:"state"`
	}
	json.Unmarshal(f.ix.loadRuns().LastBuild, &last)
	return last.ID, last.State
}

func (f *fixture) logText() string {
	b, _ := os.ReadFile(f.ix.Log.File)
	return string(b)
}

// The Studio's stop waits for the job it stopped to end, its run recorded,
// before it lets go of the index lock; no job is queued meanwhile.
func TestTheStopWaitsForTheJobItStopped(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	defer close(release)
	id := f.stoppingJob(release)
	drained := f.drain()
	time.Sleep(300 * time.Millisecond)
	select {
	case <-drained:
		t.Fatal("the stop was over while the job it stopped still ran")
	default:
	}
	if !f.a.Lock.Held() {
		t.Error("the index lock was let go while the job still ran")
	}
	if j, _ := f.ix.Job(id); j.State != "running" {
		t.Errorf("the job is %s", j.State)
	}
	if _, err := f.ix.enqueue("folder", "", "later", func(c *jobCtx) error { return nil }, ""); err == nil || !strings.Contains(err.Error(), "stopping") {
		t.Errorf("a job queued during the stop: %v", err)
	}
	release <- struct{}{}
	select {
	case <-drained:
	case <-time.After(30 * time.Second):
		t.Fatal("the stop did not end once the job did")
	}
	if j, _ := f.ix.Job(id); j.State != "cancelled" {
		t.Errorf("after the stop the job is %s", j.State)
	}
	if b, s := f.lastRun(); b != id || s != "cancelled" {
		t.Errorf("after the stop the record's last build is %d %s", b, s)
	}
	if f.a.Lock.Held() {
		t.Error("the index lock is still held after the stop")
	}
}

// A build cut off in the middle by the Studio's stop: its run is in the
// record by the moment the index lock is let go.
func TestABuildCutOffByTheStopIsRecordedBeforeTheLockIsLetGo(t *testing.T) {
	f := newFixture(t)
	hold := filepath.Join(t.TempDir(), "hold")
	write(t, hold, "")
	f.ix.holdFile = hold
	code, body, _ := f.do("POST", "/api/index/build", map[string]any{})
	if code != 200 {
		t.Fatal(code, body)
	}
	id := int(body["id"].(float64))
	end := time.Now().Add(30 * time.Second)
	for {
		j, _ := f.ix.Job(id)
		if len(j.Phases) > 2 && j.Phases[2].State == "running" {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the build was not held: %+v", j)
		}
		time.Sleep(5 * time.Millisecond)
	}
	drained := f.drain()
	// The record as the lock goes.
	seen := make(chan [2]any, 1)
	go func() {
		for f.a.Lock.Held() {
			time.Sleep(time.Millisecond)
		}
		b, s := f.lastRun()
		seen <- [2]any{b, s}
	}()
	select {
	case <-drained:
	case <-time.After(30 * time.Second):
		t.Fatal("the stop did not end")
	}
	if got := <-seen; got[0] != id || got[1] != "cancelled" {
		t.Errorf("as the lock was let go, the record's last build: %v", got)
	}
	if j, _ := f.ix.Job(id); j.State != "cancelled" {
		t.Errorf("the build is %s", j.State)
	}
}

// A program that ignores TERM: at the Studio's stop it is killed 2 s
// after, so the stop is over before the desktop window kills the server
// (5 s); a person's stop keeps 5 s.
func TestAProgramThatIgnoresTERM(t *testing.T) {
	stubborn := func(f *fixture) (int, string) {
		mark := filepath.Join(t.TempDir(), "up")
		rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error {
			_, err := c.runTool(nil, tool{name: "stubborn", cmd: "/bin/sh", args: []string{"-c", "trap '' TERM; : > " + mark + "; sleep 60"}})
			return err
		}, "")
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(30 * time.Second); !exists(mark); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the program did not start")
			}
		}
		return rec.pub.ID, mark
	}
	t.Run("the Studio's stop", func(t *testing.T) {
		f := newFixture(t)
		id, _ := stubborn(f)
		t0 := time.Now()
		drained := f.drain()
		select {
		case <-drained:
		case <-time.After(jobStopWait):
			t.Fatal("the stop waited its whole bound")
		}
		if d := time.Since(t0); d < 1500*time.Millisecond || d > 4500*time.Millisecond {
			t.Errorf("the stop took %v, want about 2 s", d)
		}
		if j, _ := f.ix.Job(id); j.State != "cancelled" {
			t.Errorf("the job is %s", j.State)
		}
	})
	t.Run("a person's stop", func(t *testing.T) {
		f := newFixture(t)
		id, _ := stubborn(f)
		f.ix.mu.Lock()
		rec := f.ix.recs[id]
		f.ix.mu.Unlock()
		t0 := time.Now()
		f.ix.Cancel(id)
		select {
		case <-rec.done:
		case <-time.After(30 * time.Second):
			t.Fatal("the job did not end")
		}
		if d := time.Since(t0); d < 4500*time.Millisecond {
			t.Errorf("the job ended %v after a person stopped it, want about 5 s", d)
		}
	})
}

// A job that does not end in time: the stop says so and goes on.
func TestTheStopGoesOnWithoutAJobThatDoesNotEnd(t *testing.T) {
	was := jobStopWait
	jobStopWait = 300 * time.Millisecond
	t.Cleanup(func() { jobStopWait = was })
	f := newFixture(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.stoppingJob(release)
	t0 := time.Now()
	drained := f.drain()
	select {
	case <-drained:
	case <-time.After(10 * time.Second):
		t.Fatal("the stop waited past its bound")
	}
	if d := time.Since(t0); d < 300*time.Millisecond {
		t.Errorf("the stop was over after %v, before its bound", d)
	}
	if !strings.Contains(f.logText(), "test: still ending 300ms after the Studio began to stop; the stop goes on without it") {
		t.Errorf("the log:\n%s", f.logText())
	}
	if f.a.Lock.Held() {
		t.Error("the index lock is still held after the stop")
	}
}

// A sync in the middle of its walk of the library ends at the Studio's
// stop, which waits for it before it lets go of the index lock; the walk
// reads no folder more, and no sync starts after.
func TestTheStopEndsTheSyncAndWaitsForIt(t *testing.T) {
	f := newFixture(t)
	for i := range 300 {
		write(t, filepath.Join(f.kb, "many", fmt.Sprintf("d%03d", i), "n.md"), "x\n")
	}
	var visits atomic.Int64
	held := make(chan struct{})
	release := make(chan struct{})
	// Every reader waits from the fifth folder on: one that went on while
	// the test was slow to begin the stop would count as after it.
	scanVisit = func() {
		if n := visits.Add(1); n >= 5 {
			if n == 5 {
				close(held)
			}
			<-release
		}
	}
	t.Cleanup(func() { scanVisit = nil })
	synced := make(chan struct{})
	go func() {
		f.ix.Sweep(context.Background(), func(string) {})
		close(synced)
	}()
	select {
	case <-held:
	case <-time.After(30 * time.Second):
		t.Fatal("the sync did not walk the library")
	}
	drained := f.drain()
	time.Sleep(300 * time.Millisecond)
	select {
	case <-drained:
		t.Fatal("the stop was over while the sync still walked the library")
	default:
	}
	if !f.a.Lock.Held() {
		t.Error("the index lock was let go while the sync still ran")
	}
	close(release)
	select {
	case <-drained:
	case <-time.After(jobStopWait):
		t.Fatal("the stop did not end once the sync did")
	}
	// That the stop waits for the sync is checked above, while the walk is
	// held. The stop waits for ix.syncs, which a sync lets go of just before
	// Sweep returns, so it can be over a moment before synced is closed.
	select {
	case <-synced:
	case <-time.After(10 * time.Second):
		t.Error("the sync did not end with the stop")
	}
	if n := visits.Load(); n > 100 {
		t.Errorf("the walk read %d folders after the stop began", n)
	}
	if f.ix.Running() {
		t.Error("a job of the sync runs after the stop")
	}
	before := visits.Load()
	f.ix.Sweep(context.Background(), func(string) {})
	if visits.Load() != before {
		t.Error("a sync ran after the stop")
	}
}

// Each program the index starts is marked with the Studio's data folder
// (its server's id it has from memlimit.Init, as every program does), so
// one a killed server left running is found by the
// next start of the same data folder (memlimit.EndLeftIndexWriters), and
// what it starts inherits the mark.
func TestTheIndexsProgramsAreMarkedWithTheDataFolder(t *testing.T) {
	f := newFixture(t)
	out := filepath.Join(t.TempDir(), "env")
	rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error {
		_, err := c.runTool(nil, tool{name: "marked", cmd: "/bin/sh", args: []string{"-c",
			`sh -c 'printf "%s\n" "$` + memlimit.IndexWriterEnv + `"' > ` + out}})
		return err
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if j := f.finished(rec.pub.ID); j.State != "done" {
		t.Fatalf("the job: %s", j.State)
	}
	b, _ := os.ReadFile(out)
	if got, want := strings.TrimSpace(string(b)), memlimit.IndexWriterMark(f.a.Cfg.IndexBase); got != want || want == "" {
		t.Fatalf("the program's child has %q, want %q", got, want)
	}
}
