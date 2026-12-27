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

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
)

const (
	fileName = "reopen-place"
	// maxPlace bounds a place's length, and the file's.
	maxPlace = 2048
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
	b, rerr := io.ReadAll(io.LimitReader(f, maxPlace*4))
	f.Close()
	_ = os.Remove(path)
	var p Place
	if rerr != nil || json.Unmarshal(b, &p) != nil || !p.Valid() {
		return Place{}
	}
	return p
}
