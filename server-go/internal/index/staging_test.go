package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A job the server never finished (killed, crashed, the Mac shut down)
// leaves its staging copy of the index; the next start removes it, and
// keeps the copy a job running here builds in.
func TestStartRemovesTheStagingCopiesOfJobsThatNeverFinished(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	left := []string{"inc-7-123456", "inc-alone-9-42", "gufi.staging-12", "gufi.staging-15.gone"}
	for _, n := range left {
		write(t, filepath.Join(f.ix.P.IndexDir, n, "kb", "db.db"), "")
	}

	hold := filepath.Join(t.TempDir(), "hold")
	write(t, hold, "")
	f.ix.holdFile = hold
	j, err := f.ix.Enqueue("alpha")
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(30 * time.Second)
	for {
		now, _ := f.ix.Job(j.ID)
		if slices.ContainsFunc(now.Phases, func(p *Phase) bool { return p.ID == "text" && p.State == "running" }) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("not held")
		}
		time.Sleep(10 * time.Millisecond)
	}
	own, _ := filepath.Glob(filepath.Join(f.ix.P.IndexDir, fmt.Sprintf("inc-%d-*", j.ID)))
	if len(own) != 1 {
		t.Fatalf("the held job's staging copies: %v", own)
	}

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		f.ix.Start(ctx, nil)
		close(stopped)
	}()
	end = time.Now().Add(10 * time.Second)
	for slices.ContainsFunc(left, func(n string) bool { return exists(filepath.Join(f.ix.P.IndexDir, n)) }) && time.Now().Before(end) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-stopped
	for _, n := range left {
		if exists(filepath.Join(f.ix.P.IndexDir, n)) {
			t.Errorf("after the start %s is left", n)
		}
	}
	if !exists(own[0]) {
		t.Error("the start removed the staging copy of the job running here")
	}
	os.Remove(hold)
	if j := f.finished(j.ID); j.State != "done" {
		t.Fatalf("the held job: %s %v", j.State, j.Error)
	}
}
