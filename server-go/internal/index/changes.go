package index

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Change is one change made to the main library in the Studio, by whom
// (mainlib.Changed), kept beside the snapshots so History says who
// changed what between two of them.
type Change struct {
	// At is when, in milliseconds since 1970.
	At      int64  `json:"at"`
	Account string `json:"account"`
	Action  string `json:"action"`
	Path    string `json:"path"`
	To      string `json:"to,omitempty"`
}

// changesMax is how large the record grows before its older half goes.
const changesMax = 4 << 20

func (h *History) changesFile() string { return filepath.Join(h.dir, "changes.jsonl") }

// RecordChange adds c to the record; the older half goes once it is over
// changesMax. A record that cannot be written loses the change, which
// the app log keeps.
func (h *History) RecordChange(at time.Time, account, action, path, to string) {
	b, err := json.Marshal(Change{At: at.UnixMilli(), Account: account, Action: action, Path: path, To: to})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if os.MkdirAll(h.dir, 0o755) != nil {
		return
	}
	f, err := os.OpenFile(h.changesFile(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
	st, err := f.Stat()
	f.Close()
	if err == nil && st.Size() > changesMax {
		h.trimChanges()
	}
}

// trimChanges keeps the newer half of the record; h.mu is held.
func (h *History) trimChanges() {
	data, err := os.ReadFile(h.changesFile())
	if err != nil {
		return
	}
	cut := len(data) / 2
	if i := bytes.IndexByte(data[cut:], '\n'); i >= 0 {
		cut += i + 1
	}
	tmp := h.changesFile() + ".tmp"
	if os.WriteFile(tmp, data[cut:], 0o644) == nil {
		os.Rename(tmp, h.changesFile())
	}
}

// changesBetween is what the record holds after the snapshot taken at
// from and up to the one taken at to (seconds, as TakenAt), oldest
// first, the last max of them.
func (h *History) changesBetween(from, to int64, max int) []Change {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []Change{}
	f, err := os.Open(h.changesFile())
	if err != nil {
		return out
	}
	defer f.Close()
	lo, hi := (from+1)*1000, (to+1)*1000
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var c Change
		if json.Unmarshal(sc.Bytes(), &c) != nil || c.At < lo || c.At >= hi {
			continue
		}
		out = append(out, c)
		if len(out) > max {
			out = out[1:]
		}
	}
	return out
}
