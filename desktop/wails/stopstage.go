package main

// The server's stop stage (server-go/internal/app/stopstage.go): a server
// that has begun its stop writes, before it cuts anything, a file naming
// itself and what it still waits for. The shell gives such a server up to
// stopStaged from its TERM to end, so that what it was saving is stored,
// and one that wrote no stage within stopNoStage (frozen, stopped with
// SIGSTOP, in a deadlock, or of a version without the stage) is ended then,
// as before. The guard (pdeathsig_linux.go) and a launch waiting for a
// closing shell (instance.go) read it the same way.
//
// The shell names the file (STUDIO_STOP_STAGE, run/server-stopping.json in
// the data folder, beside its own files) and the server removes it at its
// start. A stage counts only while the server it names runs, with the
// start time it names where the system tells it, and only for a stop begun
// after the server was started and within stageFresh: an old file never
// stands for a new stop.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// stageEnv names the file to the server.
const stageEnv = "STUDIO_STOP_STAGE"

var (
	// stopNoStage: a server that wrote no stage by then is ended.
	stopNoStage = 5 * time.Second
	// stopStaged: a server stopping is ended by then all the same. The
	// server's own limits end within it (the longest waits are 20 s).
	stopStaged = 30 * time.Second
	// stageFresh: a stage older than this is not of the stop under way,
	// which never takes as long.
	stageFresh = time.Minute
)

// serverStage is the file's content, as far as the shell reads it.
type serverStage struct {
	PID    int       `json:"pid"`
	Server string    `json:"server"`
	Began  time.Time `json:"began"`
	Left   []string  `json:"left"`
}

// stageFile is where the server of dataDir writes its stage.
func stageFile(dataDir string) string {
	return filepath.Join(dataDir, "run", "server-stopping.json")
}

// readStage is the stage at path, where it stands for a stop under way of
// a server started at since or later (zero: any).
func readStage(path string, since time.Time) (serverStage, bool) {
	var s serverStage
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &s) != nil || s.PID <= 1 || s.Began.IsZero() {
		return s, false
	}
	now := time.Now()
	if now.Sub(s.Began) > stageFresh || s.Began.After(now.Add(time.Second)) {
		return s, false
	}
	if !since.IsZero() && s.Began.Before(since.Add(-time.Second)) {
		return s, false
	}
	if !procAlive(s.PID) {
		return s, false
	}
	if p, start, ok := strings.Cut(s.Server, "."); ok && p == strconv.Itoa(s.PID) && start != "0" {
		if now, known := procStart(s.PID); known && strconv.FormatUint(now, 10) != start {
			return s, false
		}
	}
	return s, true
}

// waitStopped waits, after a TERM sent at term, for done: up to stopNoStage
// from term, and up to stopStaged where the stage at path shows the server
// stopping meanwhile. It reports whether done came and whether a stage was
// seen.
func waitStopped(done <-chan struct{}, path string, since, term time.Time) (ended, staged bool) {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		limit := stopNoStage
		if staged {
			limit = stopStaged
		}
		left := time.Until(term.Add(limit))
		if left <= 0 {
			return false, staged
		}
		select {
		case <-done:
			return true, staged
		case <-tick.C:
		case <-time.After(left):
		}
		if !staged && path != "" {
			_, staged = readStage(path, since)
		}
	}
}

// stageWords is what a stage says the stop waits for, for a log line.
func stageWords(s serverStage) string {
	if len(s.Left) == 0 {
		return "nothing more"
	}
	return strings.Join(s.Left, ", ")
}
