package pikoinstall

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Removed is what RemovePW took away, and what it left, with why.
type Removed struct {
	Removed []string `json:"removed"`
	Notes   []string `json:"notes,omitempty"`
}

// ErrNotOurs is a pw the Studio did not install: it is never removed.
var ErrNotOurs = errors.New("This pw was not installed by the Studio, so the Studio leaves it as it is.")

// InUse is a removal asked while a program of this Studio's runs that pw:
// it waits for the person's second word.
type InUse struct{ Uses []Use }

func (e *InUse) Error() string {
	what := make([]string, 0, len(e.Uses))
	for _, u := range e.Uses {
		what = append(what, u.What)
	}
	return "pw is in use: " + strings.Join(what, "; ") + ". Removing it now ends that."
}

// RemovePW takes away the pw the Studio installed, a piko link beside it
// that leads to it (the install's, or one pw upgrade added since) and its
// PATH line; nothing else. Never while a turn runs, an
// install or an update, and while a program of this Studio's runs that pw
// only on the person's second word (inUseOK). The daemons go first: where
// one does not stop, nothing is removed. Then the endpoint the Studio
// handed to piko, while pw is still there to take it away, then the files.
func (m *Module) RemovePW(r *http.Request, inUseOK bool) (*Removed, error) {
	o := m.State(r)
	if o.Installed == nil {
		return nil, errors.New("There is no pw here to remove.")
	}
	rec, ok := m.ours(o.Installed.Path)
	if !ok {
		return nil, ErrNotOurs
	}
	// One removal at a time, and none while an install or an update runs;
	// those wait for it in turn (removing).
	m.mu.Lock()
	m.updMu.Lock()
	busy := m.cancel != nil || m.updCancel != nil || m.removing
	m.updMu.Unlock()
	if !busy {
		m.removing = true
	}
	m.mu.Unlock()
	if busy {
		return nil, errors.New("piko is being installed, updated or removed; remove it once that is done.")
	}
	defer func() {
		m.mu.Lock()
		m.removing = false
		m.mu.Unlock()
	}()
	if !inUseOK {
		var studio []Use
		for _, u := range m.inUse(rec.PW) {
			if u.Studio {
				studio = append(studio, u)
			}
		}
		if len(studio) > 0 {
			return nil, &InUse{Uses: studio}
		}
	}
	ctx := r.Context()
	n, err := m.turnsRunning(ctx)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, &TurnsRunning{N: n}
	}
	if err := m.stopDaemons(ctx); err != nil {
		var turns *TurnsRunning
		if errors.As(err, &turns) {
			return nil, err
		}
		return nil, &notStopped{name: "piko", err: errors.New(strings.TrimPrefix(err.Error(), "piko did not stop: ") + "; nothing was removed")}
	}
	out := &Removed{Removed: []string{}}
	if left, err := m.forgetHanded(ctx); err != nil {
		note := "The key the Studio gave piko for its endpoint was not removed"
		if left != "" {
			note += "; it is still in " + left
		}
		out.Notes = append(out.Notes, note+": "+err.Error())
	}
	// The link first: it is ours only while it still leads to pw. The one
	// beside pw is looked at too where the install made none, since pw
	// upgrade adds piko -> pw there; anything else named piko stays.
	for _, link := range pikoLinks(rec) {
		if err := os.Remove(link); err == nil {
			out.Removed = append(out.Removed, tilde(m.Home, link))
		} else {
			out.Notes = append(out.Notes, tilde(m.Home, link)+" was not removed: "+err.Error())
		}
	}
	if _, plain := statRegular(rec.PW); plain {
		if err := os.Remove(rec.PW); err != nil {
			return nil, errors.New("pw could not be removed: " + err.Error())
		}
		out.Removed = append(out.Removed, tilde(m.Home, rec.PW))
	}
	if rec.PathFile != "" {
		pl := PathLine{File: tilde(m.Home, rec.PathFile), path: rec.PathFile, fish: strings.HasSuffix(rec.PathFile, ".fish"), home: m.Home}
		if kept, err := pl.remove(); err != nil {
			out.Notes = append(out.Notes, "The PATH line was left in "+pl.File+": "+err.Error())
		} else if !kept {
			out.Removed = append(out.Removed, "the PATH line in "+pl.File)
		}
	}
	m.forgetReceipt()
	// An update done says nothing of the pw found after.
	m.updMu.Lock()
	m.upd = UpdateProgress{}
	m.updMu.Unlock()
	// One started again meanwhile, from the pw now gone, is stopped too.
	gone := map[int]bool{}
	for _, p := range m.processes() {
		if samePath(p.Exe, rec.PW) && isDaemon(p.Args) {
			gone[p.PID] = true
		}
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*daemonStopLimit)
	defer cancel()
	for _, d := range m.daemons() {
		if st := d.State(stop); st != nil && gone[st.PID] {
			if err := d.Stop(stop); err != nil {
				out.Notes = append(out.Notes, d.Name+" started again from the pw removed, and did not stop: "+err.Error())
			}
		}
	}
	if m.FindPW != nil {
		m.FindPW()
	}
	m.log("piko: removed", "removed", strings.Join(out.Removed, ", "))
	return out, nil
}

// pikoLinks is the links named piko that lead to the Studio's pw: the one
// its install made, and the one beside pw, which pw upgrade may have added
// since. Asked while pw is still there.
func pikoLinks(rec *Receipt) []string {
	var out []string
	for _, link := range []string{rec.Piko, filepath.Join(filepath.Dir(rec.PW), "piko")} {
		if link == "" || slices.Contains(out, link) {
			continue
		}
		t, err := os.Readlink(link)
		if err == nil && (t == "pw" || t == rec.PW || samePath(link, rec.PW)) {
			out = append(out, link)
		}
	}
	return out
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

// handedName is the entry the Studio made of its own endpoint in piko's
// list (endpoints.go), "" for none.
func (m *Module) handedName() string {
	if m.HandedName != nil {
		return m.HandedName()
	}
	return m.Handed()
}

// forgetHanded takes away the entry the Studio made of its own endpoint,
// and its key (RemoveHanded), and says where the key is left where that
// fails: the Keychain's item or the key file.
func (m *Module) forgetHanded(ctx context.Context) (left string, err error) {
	if m.ForgetHanded != nil {
		return m.ForgetHanded(ctx)
	}
	_, h, ok := m.handedNow()
	if !ok {
		return "", nil
	}
	if err := m.RemoveHanded(ctx); err != nil {
		switch {
		case h.Token == "keychain":
			left = "the Keychain (service \"" + TokenService + "\")"
		case h.File != "":
			left = h.File
		}
		return left, err
	}
	return "", nil
}
