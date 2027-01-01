// Package reopenplace is the place after Reopen, apart from the window
// (desktop/wails/app.go), so it is tested with no web view.
package reopenplace

// The page asks the window to reopen (Relaunch)
// with where it was: a chat or a place in a library (its hash), and who it
// was for. Where the window really opens again as a new program (reopen,
// reopenBundle), it keeps that in updates/reopen-place, only readable by
// the person, written beside and renamed so a reader never finds half of
// it. The next window of the data folder to start takes it and removes it,
// whether or not it can use it, and opens the Studio at
// #reopen=<place>&by=<person>, which the page puts back as a refresh's
// place (web/src/lastLocation.ts). Every other start opens as before. The
// place is never written to a log.
//
// On Windows the page does not ask: an update there is put in place by a
// helper outside the app (server-go/internal/updates, swap.ps1), once the
// server has exited for it and the window has quit. So the page says where
// it is as it moves, which the window holds in memory only (Held), and the
// window writes that, as it quits for the update, before the note that a
// window was open (BeforeSwap). The helper starts the new copy with no
// argument, and its first window takes the place as here.
//
// A place older than maxAge is removed unused: one left by an update whose
// helper never opened the app (the computer turned off part way) is not
// opened days later.

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"time"
)

const (
	fileName = "reopen-place"
	// maxPlace bounds a place's length, and the file's.
	maxPlace = 2048
	// maxAge is how long a kept place is used: well past the longest the
	// Windows helper waits and tries before it opens the app (2 minutes
	// for the window, 2 for the app's other programs, 5 for the swap),
	// and far past a reopen on Linux or macOS, which takes seconds.
	maxAge = 15 * time.Minute
	// openWindow is the note to the Windows helper that a window was open
	// (swap.ps1 reads it).
	openWindow = "open-window"
)

// placeForm is a hash the page itself gives a place: a chat by its id, a
// file or item open in a library (#open=kind:target, &lib=), or the
// library page. Nothing else is kept.
var placeForm = regexp.MustCompile(`^#(?:chat=[A-Za-z0-9_-]{1,128}|open=[A-Za-z0-9._~%/:&=+,!*'()-]+|view=library[A-Za-z0-9._~%/:&=?+,!*'()-]*)$`)

// personForm is who the page was for: a person's id, or "" for no one.
var personForm = regexp.MustCompile(`^[A-Za-z0-9._@+-]{0,128}$`)

type Place struct {
	Place string `json:"place"`
	By    string `json:"by,omitempty"`
}

// Valid: a place the page could have given, for a person it could name.
func (p Place) Valid() bool {
	return len(p.Place) <= maxPlace && placeForm.MatchString(p.Place) && personForm.MatchString(p.By)
}

// Hash is where the window opens the Studio for it; "" for none.
func (p Place) Hash() string {
	if p.Place == "" {
		return ""
	}
	return "#reopen=" + url.QueryEscape(p.Place) + "&by=" + url.QueryEscape(p.By)
}

func path(dataDir string) string {
	return filepath.Join(dataDir, "updates", fileName)
}

// Keep writes p for the next window: mode 0600, beside the file
// and renamed into place. False, with nothing written, for a place that is
// not valid or a write that fails.
func Keep(dataDir string, p Place) bool {
	if p.Place == "" || !p.Valid() {
		return false
	}
	b, err := json.Marshal(p)
	if err != nil {
		return false
	}
	dir := filepath.Dir(path(dataDir))
	if os.MkdirAll(dir, 0o755) != nil {
		return false
	}
	f, err := os.CreateTemp(dir, "."+fileName+"-*")
	if err != nil {
		return false
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	cerr := f.Chmod(0o600)
	if err := f.Close(); werr != nil || cerr != nil || err != nil {
		os.Remove(tmp)
		return false
	}
	if os.Rename(tmp, path(dataDir)) != nil {
		os.Remove(tmp)
		return false
	}
	return true
}

// Drop removes a kept place: the window did not reopen after all.
func Drop(dataDir string) {
	_ = os.Remove(path(dataDir))
}

// Take reads the kept place and removes it, whatever it holds;
// the zero place where there is none or it is not one the page could give.
func Take(dataDir string) Place {
	path := path(dataDir)
	f, err := os.Open(path)
	if err != nil {
		return Place{}
	}
	st, serr := f.Stat()
	b, rerr := io.ReadAll(io.LimitReader(f, maxPlace*4))
	f.Close()
	_ = os.Remove(path)
	if serr != nil || time.Since(st.ModTime()) > maxAge {
		return Place{}
	}
	var p Place
	if rerr != nil || json.Unmarshal(b, &p) != nil || !p.Valid() {
		return Place{}
	}
	return p
}

// Held is where the page last said it is, and who for, in memory only:
// it is written once, as the window quits for a Windows update
// (BeforeSwap). The zero Held holds nothing.
type Held struct{ p atomic.Pointer[Place] }

// Set holds p; a place that is not valid, or "" (the page loaded again,
// or its person signed out), clears what was held. True when p is held.
func (h *Held) Set(p Place) bool {
	if p.Place == "" || !p.Valid() {
		h.p.Store(nil)
		return false
	}
	h.p.Store(&p)
	return true
}

// Get is the place held, or nil.
func (h *Held) Get() *Place { return h.p.Load() }

// BeforeSwap is what the window leaves the Windows update's helper as it
// quits: the place held, kept for the next window, or else an older one
// removed; then the note that a window was open. In that order: the helper
// reads the note only once every program of the app has ended, and the
// window opens after that.
func BeforeSwap(dataDir string, held *Place) {
	if held == nil || !Keep(dataDir, *held) {
		Drop(dataDir)
	}
	dir := filepath.Dir(path(dataDir))
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, openWindow), nil, 0o644)
}
