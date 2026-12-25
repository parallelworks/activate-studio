package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// holdRecord holds the next run f's indexer writes (recordRun) until the
// returned release is called: held is closed once it is held.
func (f *fixture) holdRecord() (held <-chan struct{}, release func()) {
	h, r := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.ix.recording = func() {
		once.Do(func() {
			close(h)
			<-r
		})
	}
	var rel sync.Once
	release = func() { rel.Do(func() { close(r) }) }
	f.t.Cleanup(release)
	return h, release
}

// status is the index's status as a page reads it.
func (f *fixture) status() map[string]any {
	b, err := json.Marshal(f.ix.Status()["\x00ordered"])
	if err != nil {
		f.t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

// lastBuildOf is the id and state of the last build in the record, as the
// status gives it.
func lastBuildOf(st map[string]any) (int, string) {
	lb, _ := st["lastBuild"].(map[string]any)
	id, _ := lb["id"].(float64)
	state, _ := lb["state"].(string)
	return int(id), state
}

func (f *fixture) logged() string {
	b, _ := os.ReadFile(f.ix.Log.File)
	return string(b)
}

// A job shows as ended only with its run in the record and its lines in
// the log: while the record is written, the job still runs, for the status
// and for the next job; once it shows as ended, the status's last build is
// that job, and a first build that is done makes the main library built,
// all at once.
func TestAJobShowsEndedOnlyWithItsRun(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		start       func(f *fixture) int
	}{
		{"a first build, done", "done", func(f *fixture) int {
			code, body, _ := f.do("POST", "/api/index/build", map[string]any{})
			if code != 200 {
				f.t.Fatalf("%d %v", code, body)
			}
			return int(body["id"].(float64))
		}},
		{"a build that fails", "error", func(f *fixture) int {
			rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error { return errors.New("it broke") }, "")
			if err != nil {
				f.t.Fatal(err)
			}
			return rec.pub.ID
		}},
		{"a build stopped", "cancelled", func(f *fixture) int {
			started := make(chan struct{})
			rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error {
				close(started)
				<-c.ctx.Done()
				return c.ctx.Err()
			}, "")
			if err != nil {
				f.t.Fatal(err)
			}
			<-started
			f.ix.Cancel(rec.pub.ID)
			return rec.pub.ID
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			held, release := f.holdRecord()
			id := tc.start(f)
			select {
			case <-held:
			case <-time.After(60 * time.Second):
				t.Fatal("the job's run was not recorded")
			}
			// Meanwhile: its lines are logged, and it runs.
			if want := fmt.Sprintf(": %s in ", tc.state); !strings.Contains(f.logged(), want) {
				t.Errorf("the log has no %q line while the run is recorded:\n%s", want, f.logged())
			}
			if j, _ := f.ix.Job(id); j.State != "running" {
				t.Errorf("while its run is recorded, the job is %s", j.State)
			}
			st := f.status()
			if b, _ := lastBuildOf(st); st["running"] != true || st["job"] == nil || b != 0 {
				t.Errorf("while its run is recorded, the status: running %v, job %v, last build %d", st["running"], st["job"] != nil, b)
			}
			if f.ix.PrimaryBuilt() {
				t.Error("built while the first build's run is recorded")
			}
			release()
			// The moment it shows as ended, the record has it.
			end := time.Now().Add(60 * time.Second)
			for {
				j, _ := f.ix.Job(id)
				if j.State != "running" {
					built := f.ix.PrimaryBuilt()
					b, s := lastBuildOf(f.status())
					if j.State != tc.state || b != id || s != tc.state || built != (tc.state == "done") {
						t.Errorf("ended %s: last build %d %s (want %d %s), built %v", j.State, b, s, id, tc.state, built)
					}
					break
				}
				if time.Now().After(end) {
					t.Fatal("the job did not end")
				}
				time.Sleep(time.Millisecond)
			}
			// And the status, read over and over, never shows it ended
			// without its run.
			for {
				st := f.status()
				if st["running"] == true {
					continue
				}
				if b, s := lastBuildOf(st); b != id || s != tc.state {
					t.Errorf("the status says no job runs, with the last build %d %s", b, s)
				}
				break
			}
		})
	}
}

// Where its run cannot be recorded, a job still ends as it would, with the
// reason in the log, and the record stays as it was, whole.
func TestAJobWhoseRunCannotBeRecordedEnds(t *testing.T) {
	f := newFixture(t)
	ok := func() int {
		rec, err := f.ix.enqueue("build", "", "test", func(c *jobCtx) error { return nil }, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rec.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		return rec.pub.ID
	}
	first := ok()
	// Where the record is written first, there is a folder that is not
	// empty: the write fails there.
	tmp := fmt.Sprintf("%s.%d.tmp", f.ix.P.RunsFile, os.Getpid())
	write(t, filepath.Join(tmp, "x"), "x")
	second := ok()
	if j, _ := f.ix.Job(second); j.State != "done" || f.ix.Running() {
		t.Errorf("the job is %s, and the index runs: %v", j.State, f.ix.Running())
	}
	if !strings.Contains(f.logged(), "test: its run could not be recorded: ") {
		t.Errorf("no reason in the log:\n%s", f.logged())
	}
	if b, s := lastBuildOf(f.status()); b != first || s != "done" {
		t.Errorf("the record's last build: %d %s, want %d done", b, s, first)
	}
	if r := f.ix.loadRuns(); len(r.Runs) != 1 {
		t.Errorf("the record holds %d runs, want 1", len(r.Runs))
	}
}
