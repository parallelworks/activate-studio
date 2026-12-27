package kb

import (
	"context"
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

// aStart is one start of the Studio: a module of its own, with its jobs in
// memory, on the same folders as the one before.
func aStart(t *testing.T, kbRoot, ix string, start int) (*Module, *http.ServeMux) {
	t.Helper()
	prev := jobIDStart
	jobIDStart = func() int { return start }
	t.Cleanup(func() { jobIDStart = prev })
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(ix, "no-gufi")}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	m := New(app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil))
	m.Jobs.mu.Lock()
	m.Jobs.begin()
	m.Jobs.mu.Unlock()
	mux := http.NewServeMux()
	m.Routes(mux)
	return m, mux
}

// begun starts a job of owner's that runs until the test ends; its id.
func begun(t *testing.T, m *Module, owner string) int {
	t.Helper()
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	o := m.Jobs.StartFor(owner, context.Background(), "copy", 1, nil, func(context.Context, *JobHandle) (any, error) {
		<-hold
		return nil, nil
	})
	v, _ := o.Get("id")
	return v.(int)
}

func askJob(mux *http.ServeMux, id int) (int, map[string]any) {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/jobs/"+strconv.Itoa(id), nil))
	var b map[string]any
	json.Unmarshal(rec.Body.Bytes(), &b)
	return rec.Code, b
}

// A page that started a copy before a restart asks for its job after it,
// when the new start has a job of its own: it is told the Studio restarted,
// never shown the other job's progress as its copy's. Whether the new start
// begins its ids above the earlier one's or below them.
func TestAJobFromBeforeARestartIsNeverAnotherJob(t *testing.T) {
	for _, c := range []struct {
		name          string
		before, after int
	}{
		{"the new start's ids above", 10, 500},
		{"the new start's ids below", 500, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			kbRoot, ix := t.TempDir(), t.TempDir()
			old, _ := aStart(t, kbRoot, ix, c.before)
			held := begun(t, old, "")
			now, mux := aStart(t, kbRoot, ix, c.after)
			fresh := begun(t, now, "")
			if fresh == held {
				t.Fatalf("the new start gave the held id %d to another job", held)
			}
			code, b := askJob(mux, held)
			if code != 404 || b["restarted"] != true {
				t.Errorf("the held job after the restart: %d %v", code, b)
			}
			if code, b := askJob(mux, fresh); code != 200 || b["state"] != "running" {
				t.Errorf("the new start's own job: %d %v", code, b)
			}
		})
	}
}

// Without a random start, a start's first id was always JobIDBase+1, so the
// two starts above gave the same id; now each start begins elsewhere.
func TestEachStartBeginsItsIdsElsewhere(t *testing.T) {
	seen := map[int]bool{}
	for range 8 {
		var j Jobs
		j.mu.Lock()
		j.begin()
		first := j.first
		j.mu.Unlock()
		seen[first] = true
	}
	if len(seen) < 7 {
		t.Errorf("eight starts began at %d places", len(seen))
	}
}

// Every id is at or above JobIDBase, which tells Go's jobs from Node's, and
// far below 2^53, whatever place in the room a start begins at.
func TestJobIdsStayBetweenTheirBorders(t *testing.T) {
	for _, start := range []int{0, jobIDRoom - 1} {
		kbRoot, ix := t.TempDir(), t.TempDir()
		m, mux := aStart(t, kbRoot, ix, start)
		id := begun(t, m, "")
		if id < JobIDBase || id >= 1<<52 {
			t.Errorf("start %d: id %d", start, id)
		}
		if code, b := askJob(mux, id); code != 200 {
			t.Errorf("start %d: id %d read as %d %v", start, id, code, b)
		}
	}
}

// Only an id this start never gave out says restarted. One it gave and has
// dropped since, and another person's, are a plain "no such job", which
// says nothing of whose it is.
func TestOnlyAnIdNeverGivenSaysRestarted(t *testing.T) {
	kbRoot, ix := t.TempDir(), t.TempDir()
	m, mux := aStart(t, kbRoot, ix, 1000)
	prevOwner := JobOwner
	JobOwner = func(*http.Request) string { return "ben" }
	t.Cleanup(func() { JobOwner = prevOwner })
	anas := begun(t, m, "ana")
	dropped := begun(t, m, "")
	last := begun(t, m, "")
	m.Jobs.mu.Lock()
	delete(m.Jobs.jobs, dropped)
	m.Jobs.mu.Unlock()
	for _, c := range []struct {
		name      string
		id        int
		restarted bool
	}{
		{"another person's", anas, false},
		{"dropped since", dropped, false},
		{"below the first", anas - 1, true},
		{"above the last", last + 1, true},
		{"below JobIDBase", 7, true},
	} {
		code, b := askJob(mux, c.id)
		if code != 404 || b["error"] != "no such job" || (b["restarted"] == true) != c.restarted {
			t.Errorf("%s (%d): %d %v", c.name, c.id, code, b)
		}
	}
}
