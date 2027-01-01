package gufi

import (
	"context"
	"errors"
	"testing"
	"time"
)

type untilEnded struct{ began chan struct{} }

func (u untilEnded) Exec(ctx context.Context, c Command) (Result, error) {
	u.began <- struct{}{}
	<-ctx.Done()
	return Result{Signal: "killed", ExitCode: -1}, ctx.Err()
}

// Stop ends the run under way and the one waiting, and none begins after it.
func TestStopEndsTheRuns(t *testing.T) {
	u := untilEnded{make(chan struct{}, 1)}
	r := NewRunner(u, nil, RunnerOptions{Concurrency: 1})
	ended := make(chan error, 2)
	run := func() { _, err := r.Run(context.Background(), Command{Tool: ToolQuery}); ended <- err }
	go run()
	<-u.began
	go run()
	for r.Stats().Queued == 0 {
		time.Sleep(time.Millisecond)
	}
	other, done := r.Until(context.Background())
	defer done()
	r.Stop()
	if s := r.Stats(); s.Running != 0 || s.Queued != 0 {
		t.Fatalf("after Stop: %+v", s)
	}
	for range 2 {
		if err := <-ended; !errors.Is(err, ErrStopping) {
			t.Fatalf("ended with %v", err)
		}
	}
	<-other.Done()
	if _, err := r.Run(context.Background(), Command{Tool: ToolQuery}); !errors.Is(err, ErrStopping) {
		t.Fatalf("one after Stop: %v", err)
	}
}
