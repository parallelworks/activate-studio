package app

// The stop's stage: what a server that has begun its stop still waits for,
// in Cfg.StopStage (STUDIO_STOP_STAGE; without it, nothing), so that whoever ends it (the desktop shell, its guard,
// a launch waiting for an old window) can tell a server that is stopping,
// which it gives up to 30 seconds, from one that does not answer the TERM
// at all (frozen, stopped by SIGSTOP, in a deadlock), which it ends after
// 5 seconds as before.
//
// Drain writes it first, before any cut, and again as each wait ends. It
// names the server (its pid, and its id: pid and start time, as
// memlimit.ServerEnv has it) and holds the words of the waits that are
// left: never a file name, a chat's title or a path. The next start
// removes it (ClearStopStage), and a reader takes it only while the
// server it names runs, so an old file never stands for a new stop.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// StopStageEnv names the file; without it nothing is written. The server
// takes it out of its environment once read, so nothing it starts has it.
const StopStageEnv = "STUDIO_STOP_STAGE"

// StopStage is the file's content.
type StopStage struct {
	PID    int       `json:"pid"`
	Server string    `json:"server,omitempty"`
	Began  time.Time `json:"began"`
	Left   []string  `json:"left"`
}

// stageWords are the stop hooks' waits as the stage says them; a hook not
// here is said by its name, which is fixed in the code.
var stageWords = map[string]string{
	"outside harnesses":            "outside agents to stop",
	"chat replies":                 "answers being saved",
	"index jobs":                   "indexing to stop",
	"files: end uploads":           "uploads to end",
	"files: writes under way":      "files being saved",
	"libraries: stop builds":       "library builds to stop",
	"semantic maps":                "the semantic map to stop",
	"user libraries: ssh sessions": "ssh sessions to close",
	"voice: stop Speakrail":        "voice to stop",
}

// The steps after the waits, as main names them (SetStopStage).
const (
	StageStreams     = "answers being sent"
	StageNode        = "the Node server to stop"
	StageConnections = "open connections to close"
	StageJobs        = "background jobs to end"
)

func stageWord(name string) string {
	if w, ok := stageWords[name]; ok {
		return w
	}
	return name
}

// SetStopStage writes the stage with left as what the stop waits for; main
// says its own steps after Drain with it. Before Drain it does nothing.
func (a *App) SetStopStage(left ...string) {
	a.stageMu.Lock()
	defer a.stageMu.Unlock()
	if a.stageBegan.IsZero() {
		return
	}
	a.stageLeft = slices.Clone(left)
	a.writeStageLocked()
}

func (a *App) beginStage(left []string) {
	a.stageMu.Lock()
	defer a.stageMu.Unlock()
	a.stageBegan = time.Now()
	a.stageLeft = left
	a.writeStageLocked()
}

// stageDone takes one wait off the stage.
func (a *App) stageDone(word string) {
	a.stageMu.Lock()
	defer a.stageMu.Unlock()
	if i := slices.Index(a.stageLeft, word); i >= 0 {
		a.stageLeft = slices.Delete(slices.Clone(a.stageLeft), i, i+1)
		a.writeStageLocked()
	}
}

func (a *App) writeStageLocked() {
	path := a.Cfg.StopStage
	if path == "" {
		return
	}
	left := a.stageLeft
	if left == nil {
		left = []string{}
	}
	b, _ := json.Marshal(StopStage{PID: os.Getpid(), Server: os.Getenv(memlimit.ServerEnv), Began: a.stageBegan, Left: left})
	tmp := path + ".tmp" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err == nil {
		err = os.Rename(tmp, path)
		if err == nil {
			return
		}
		_ = os.Remove(tmp)
	}
	if !a.stageWarned && a.Log != nil {
		a.stageWarned = true
		a.Log.Warn("stop: the stage could not be written, so whatever ends this server gives it 5 seconds")
	}
}

// ClearStopStage removes the stage an earlier server left, at a start.
func ClearStopStage(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
	dir, base := filepath.Split(path)
	if names, err := os.ReadDir(filepath.Clean(dir)); err == nil {
		for _, n := range names {
			if strings.HasPrefix(n.Name(), base+".tmp") {
				_ = os.Remove(filepath.Join(dir, n.Name()))
			}
		}
	}
}
