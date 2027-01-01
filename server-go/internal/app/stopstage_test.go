package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func readStopStage(t *testing.T, path string) (StopStage, bool) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return StopStage{}, false
	}
	var s StopStage
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("the stage is not JSON: %q", b)
	}
	return s, true
}

// The stop says it has begun before it cuts anything, naming this server
// and the waits left in words, and takes each wait off as it ends.
func TestTheStopSaysWhatItWaitsForBeforeItCutsAnything(t *testing.T) {
	stage := filepath.Join(t.TempDir(), "server-stopping.json")
	a := testApp(t, map[string]string{"STUDIO_NODE": "off", "STUDIO_STOP_STAGE": stage}, nil)
	var mu sync.Mutex
	var atCut StopStage
	var seenAtCut bool
	var midway []string
	firstDone := make(chan struct{})
	a.OnStopWait("chat replies", func() int {
		mu.Lock()
		atCut, seenAtCut = readStopStage(t, stage)
		mu.Unlock()
		return 0
	}, func() { close(firstDone) })
	a.OnStopWait("files: end uploads", func() int { return 0 }, func() {
		<-firstDone
		// The other wait ended; its stage is written right after.
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if s, ok := readStopStage(t, stage); ok && len(s.Left) == 1 {
				mu.Lock()
				midway = s.Left
				mu.Unlock()
				return
			}
		}
	})
	a.OnStop("transfers", func() int { return 0 })
	a.Drain("SIGTERM", 0)
	mu.Lock()
	defer mu.Unlock()
	if !seenAtCut {
		t.Fatal("the first cut ran before the stage was written")
	}
	if atCut.PID != os.Getpid() || atCut.Began.IsZero() || time.Since(atCut.Began) > time.Minute {
		t.Errorf("the stage does not name this server's stop: %+v", atCut)
	}
	if !slices.Equal(atCut.Left, []string{"answers being saved", "uploads to end"}) {
		t.Errorf("at the cut it waits for %q", atCut.Left)
	}
	if !slices.Equal(midway, []string{"uploads to end"}) {
		t.Errorf("once the replies were stored it waits for %q", midway)
	}
	if end, ok := readStopStage(t, stage); !ok || len(end.Left) != 0 {
		t.Errorf("after the drain: %+v %v", end, ok)
	}
	a.SetStopStage(StageConnections)
	if s, _ := readStopStage(t, stage); !slices.Equal(s.Left, []string{"open connections to close"}) {
		t.Errorf("main's own step: %q", s.Left)
	}
}

// The stage holds words only: a hook's name is fixed in the code, and the
// file has no field for anything else.
func TestTheStageHoldsNoNamesOrPaths(t *testing.T) {
	stage := filepath.Join(t.TempDir(), "server-stopping.json")
	a := testApp(t, map[string]string{"STUDIO_NODE": "off", "STUDIO_STOP_STAGE": stage}, nil)
	for name := range stageWords {
		a.OnStopWait(name, func() int { return 0 }, func() {})
	}
	done := a.Stream()
	go func() { time.Sleep(300 * time.Millisecond); done() }()
	var keys map[string]any
	a.OnStop("look", func() int {
		b, _ := os.ReadFile(stage)
		_ = json.Unmarshal(b, &keys)
		return 0
	})
	a.Drain("SIGTERM", 5*time.Second)
	for k := range keys {
		if !slices.Contains([]string{"pid", "server", "began", "left"}, k) {
			t.Errorf("the stage has %q", k)
		}
	}
	left, _ := keys["left"].([]any)
	if len(left) != len(stageWords)+1 {
		t.Errorf("left: %v", left)
	}
	for _, w := range left {
		if s, _ := w.(string); strings.ContainsAny(s, "/\\") {
			t.Errorf("a path in the stage: %q", s)
		}
	}
}

// The next start removes a stage an earlier server left, and the
// temporary files of one cut off while writing it.
func TestTheNextStartRemovesAnEarlierStage(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "server-stopping.json")
	for _, f := range []string{stage, stage + ".tmp123", filepath.Join(dir, "other.json")} {
		os.WriteFile(f, []byte("{}"), 0o644)
	}
	ClearStopStage(stage)
	names, _ := os.ReadDir(dir)
	if len(names) != 1 || names[0].Name() != "other.json" {
		t.Errorf("left: %v", names)
	}
}

// Without STUDIO_STOP_STAGE nothing is written anywhere, and the stop runs
// as before: every cut, then every wait.
func TestWithoutTheVariableNoStageIsWritten(t *testing.T) {
	a := testApp(t, map[string]string{"STUDIO_NODE": "off"}, nil)
	if a.Cfg.StopStage != "" {
		t.Fatalf("a stage at %q with no variable", a.Cfg.StopStage)
	}
	var order []string
	a.OnStopWait("chat replies", func() int { order = append(order, "cut"); return 0 }, func() { order = append(order, "wait") })
	a.Drain("SIGTERM", 0)
	a.SetStopStage(StageConnections)
	if !slices.Equal(order, []string{"cut", "wait"}) {
		t.Errorf("the stop ran %v", order)
	}
	var found []string
	for _, dir := range []string{a.Cfg.IndexBase, a.Cfg.KBRoot} {
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && strings.Contains(d.Name(), "stopping") {
				found = append(found, p)
			}
			return nil
		})
	}
	if len(found) > 0 {
		t.Errorf("a stage was written: %v", found)
	}
}
