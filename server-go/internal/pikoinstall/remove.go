package pikoinstall

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
)

// Removed is what RemovePW took away, and what it left, with why.
type Removed struct {
	Removed []string `json:"removed"`
	Notes   []string `json:"notes,omitempty"`
}

// ErrNotOurs is a pw the Studio did not install: it is never removed.
var ErrNotOurs = errors.New("This pw was not installed by the Studio, so the Studio leaves it as it is.")

// RemovePW takes away the pw the Studio installed, the piko link it made
// beside it and its PATH line; nothing else. Never while a turn runs, an
// install or an update. The daemon of that pw is stopped, its sessions
// kept to resume, since its program is gone.
func (m *Module) RemovePW(r *http.Request) (*Removed, error) {
	o := m.State(r)
	if o.Installed == nil {
		return nil, errors.New("There is no pw here to remove.")
	}
	rec, ok := m.ours(o.Installed.Path)
	if !ok {
		return nil, ErrNotOurs
	}
	m.mu.Lock()
	installing := m.cancel != nil
	m.mu.Unlock()
	m.updMu.Lock()
	updating := m.updCancel != nil
	m.updMu.Unlock()
	if installing || updating {
		return nil, errors.New("piko is being installed or updated; remove it once that is done.")
	}
	n, err := m.turnsRunning(r.Context())
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, &TurnsRunning{N: n}
	}
	out := &Removed{Removed: []string{}}
	// The link first: it is ours only while it still leads to pw.
	if rec.Piko != "" {
		if t, err := os.Readlink(rec.Piko); err == nil && (t == "pw" || t == rec.PW) {
			if err := os.Remove(rec.Piko); err == nil {
				out.Removed = append(out.Removed, tilde(m.Home, rec.Piko))
			} else {
				out.Notes = append(out.Notes, tilde(m.Home, rec.Piko)+" was not removed: "+err.Error())
			}
		}
	}
	if _, plain := statRegular(rec.PW); plain {
		if err := os.Remove(rec.PW); err != nil {
			return nil, errors.New("pw could not be removed: " + err.Error())
		}
		out.Removed = append(out.Removed, tilde(m.Home, rec.PW))
	}
	if rec.PathFile != "" {
		pl := PathLine{File: tilde(m.Home, rec.PathFile), path: rec.PathFile, fish: strings.HasSuffix(rec.PathFile, ".fish")}
		if err := pl.Remove(); err != nil {
			out.Notes = append(out.Notes, "The PATH line was left in "+pl.File+": "+err.Error())
		} else {
			out.Removed = append(out.Removed, "the PATH line in "+pl.File)
		}
	}
	m.forgetReceipt()
	m.stopDaemon(r)
	if m.FindPW != nil {
		m.FindPW()
	}
	m.log("piko: removed", "removed", strings.Join(out.Removed, ", "))
	return out, nil
}

// stopDaemon asks the daemon the Studio uses to stop, its program gone.
func (m *Module) stopDaemon(r *http.Request) {
	if m.StopDaemon != nil {
		m.StopDaemon()
		return
	}
	sites := agentsites.Current()
	if sites == nil || sites.Daemon == nil {
		return
	}
	c := sites.Daemon.Local()
	if sites.Daemon.Status(r.Context(), c) == nil {
		return
	}
	_, _ = c.Call(r.Context(), http.MethodPost, "/v1/shutdown", nil, 30*time.Second)
}

// keepInstall records what run installed, for Remove.
func (m *Module) keepInstall(in *Installed, pl *PathLine) {
	rec := Receipt{PW: in.PW, Piko: in.Piko, Version: in.Version, At: time.Now().UTC()}
	if pl != nil && pl.path != "" && filepath.IsAbs(pl.path) {
		rec.PathFile = pl.path
	}
	if err := m.keepReceipt(rec); err != nil {
		m.log("piko: the install's record was not kept", "err", err.Error())
	}
}
