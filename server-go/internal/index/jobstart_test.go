package index

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// startAt is one start of the Studio on kbRoot and base, its index job ids
// beginning at start in their room; nodeBeside runs it with Node beside
// (STUDIO_GO_INDEX=1), as a Studio between the two servers does.
func startAt(t *testing.T, kbRoot, base string, start int, nodeBeside bool) (*Indexer, *http.ServeMux) {
	t.Helper()
	prev := jobIDStart
	jobIDStart = func() int { return start }
	t.Cleanup(func() { jobIDStart = prev })
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": base, "GUFI_BIN": filepath.Join(base, "no-gufi"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0"}
	if nodeBeside {
		delete(env, "STUDIO_NODE")
		env["STUDIO_GO_INDEX"] = "1"
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	mux := http.NewServeMux()
	Register(mux, a)
	return Of(a), mux
}

// holds are the test's jobs: each runs until the test ends, when all are
// released together and waited for, so nothing writes into the test's
// folders once they go.
type holds struct {
	ix   *Indexer
	free chan struct{}
	recs []*jobRec
}

func holding(t *testing.T, ix *Indexer) *holds {
	h := &holds{ix: ix, free: make(chan struct{})}
	t.Cleanup(func() {
		close(h.free)
		for _, r := range h.recs {
			<-r.done
		}
	})
	return h
}

// held is a job of the test's that runs until it ends; its id.
func (h *holds) held(t *testing.T) int {
	t.Helper()
	rec, err := h.ix.enqueue("folder", "", "a test's", func(c *jobCtx) error {
		select {
		case <-h.free:
		case <-c.ctx.Done():
		}
		return nil
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	h.recs = append(h.recs, rec)
	return rec.pub.ID
}

func askIndexJob(mux *http.ServeMux, id int) (int, map[string]any) {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/index/job/"+strconv.Itoa(id), nil))
	var b map[string]any
	json.Unmarshal(rec.Body.Bytes(), &b)
	return rec.Code, b
}

// A page following an index job from before a restart asks for it after
// it, when the new start has an index job of its own: it is told the Studio
// restarted, never shown the other job's progress as its own. Whether the
// new start begins its ids above the earlier one's or below them.
func TestAnIndexJobFromBeforeARestartIsNeverAnotherJob(t *testing.T) {
	for _, c := range []struct {
		name          string
		before, after int
	}{
		{"the new start's ids above", 10, 500},
		{"the new start's ids below", 500, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			kbRoot, base := t.TempDir(), t.TempDir()
			old, _ := startAt(t, kbRoot, base, c.before, false)
			was := holding(t, old).held(t)
			now, mux := startAt(t, kbRoot, base, c.after, false)
			fresh := holding(t, now).held(t)
			if fresh == was {
				t.Fatalf("the new start gave the held id %d to another job", was)
			}
			if code, b := askIndexJob(mux, was); code != 404 || b["restarted"] != true {
				t.Errorf("the held job after the restart: %d %v", code, b)
			}
			if code, b := askIndexJob(mux, fresh); code != 200 || b["id"] != float64(fresh) {
				t.Errorf("the new start's own job: %d %v", code, b)
			}
		})
	}
}

// Go's index job ids are at or above NodeJobIDs while Node runs beside it
// (Node's own are below), at or above 1 without Node, and far below 2^53,
// whatever place in the room a start begins at.
func TestIndexJobIdsStayBetweenTheirBorders(t *testing.T) {
	for _, nodeBeside := range []bool{false, true} {
		for _, start := range []int{0, jobIDRoom - 1} {
			kbRoot, base := t.TempDir(), t.TempDir()
			ix, mux := startAt(t, kbRoot, base, start, nodeBeside)
			id := holding(t, ix).held(t)
			low := 1
			if nodeBeside {
				low = NodeJobIDs
			}
			if id < low || id >= 1<<52 {
				t.Errorf("node beside %v, start %d: id %d", nodeBeside, start, id)
			}
			if code, b := askIndexJob(mux, id); code != 200 {
				t.Errorf("node beside %v, start %d: id %d read as %d %v", nodeBeside, start, id, code, b)
			}
		}
	}
}

// Only an id this start never gave out says restarted; one it gave and has
// dropped since is a plain "no such job".
func TestOnlyAnIndexIdNeverGivenSaysRestarted(t *testing.T) {
	kbRoot, base := t.TempDir(), t.TempDir()
	ix, mux := startAt(t, kbRoot, base, 1000, false)
	h := holding(t, ix)
	first := h.held(t)
	dropped := h.held(t)
	last := h.held(t)
	ix.mu.Lock()
	delete(ix.recs, dropped)
	ix.mu.Unlock()
	for _, c := range []struct {
		name      string
		id        int
		restarted bool
	}{
		{"dropped since", dropped, false},
		{"below the first", first - 1, true},
		{"above the last", last + 1, true},
	} {
		code, b := askIndexJob(mux, c.id)
		if code != 404 || b["error"] != "no such job" || (b["restarted"] == true) != c.restarted {
			t.Errorf("%s (%d): %d %v", c.name, c.id, code, b)
		}
	}
}

// The restarted answer says whether the background sync takes up what a
// cut off index job left: only where it was started and runs on an
// interval above 0, as a requested sync does.
func TestARestartedIndexJobSaysWhetherTheSyncTakesItUp(t *testing.T) {
	for _, c := range []struct {
		name     string
		sweepSec int
		started  bool
		synced   bool
	}{
		{"every 300 s", 300, true, true},
		{"set to 0", 0, true, false},
		{"not started here", 300, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			kbRoot, base := t.TempDir(), t.TempDir()
			ix, mux := startAt(t, kbRoot, base, 1000, false)
			// The setting, as Settings saves it: the store reads the
			// process's own environment, not the test's.
			if err := ix.App.Settings.Update(map[string]any{"sweepIntervalSec": c.sweepSec}); err != nil {
				t.Fatal(err)
			}
			ix.mu.Lock()
			ix.sweepTimerOn = c.started
			ix.mu.Unlock()
			code, b := askIndexJob(mux, 5)
			if code != 404 || b["restarted"] != true || b["synced"] != c.synced {
				t.Errorf("%d %v, want synced %v", code, b, c.synced)
			}
			if ix.SyncsByItself() != c.synced {
				t.Errorf("SyncsByItself is %v", !c.synced)
			}
		})
	}
}
