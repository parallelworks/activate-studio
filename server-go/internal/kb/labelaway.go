package kb

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Labels the Studio keeps in a file of its own (Overlay, LibraryLabels) are
// dropped once their file is gone. A look at the file that fails does not
// say so: a folder may be closed for a while, or its disk not mounted.

// labelPlace is what a look at a labeled file's path found.
type labelPlace int

const (
	// placeTaken: something is there.
	placeTaken labelPlace = iota
	// placeGone: nothing is there, and its folder is, with other things in
	// it: the file was deleted or moved.
	placeGone
	// placeAway: its folder is missing or empty, it is a folder and is
	// missing itself, or it is a link that leads to nothing, as where a disk
	// is not mounted. Also what a deleted folder leaves.
	placeAway
	// placeClosed: it could not be looked at.
	placeClosed
)

// lookAtPlace looks at the path abs of a labeled file, or of a folder (dir:
// what it was last). isDir is whether what is there now is a folder.
func lookAtPlace(abs string, dir bool) (at labelPlace, isDir bool) {
	st, err := os.Stat(abs)
	if err == nil {
		return placeTaken, st.IsDir()
	}
	return missedPlace(abs, dir, err), false
}

// missedPlace is lookAtPlace where the look failed with err.
func missedPlace(abs string, dir bool, err error) labelPlace {
	if !errors.Is(err, fs.ErrNotExist) {
		if st, err := os.Stat(filepath.Dir(abs)); err == nil && !st.IsDir() {
			return placeAway
		}
		return placeClosed
	}
	if _, err := os.Lstat(abs); dir || err == nil {
		return placeAway
	}
	return inFolder(filepath.Dir(abs))
}

// inFolder is placeGone for a folder with something in it, placeAway for
// one missing or empty, and placeClosed for one that does not open.
func inFolder(dir string) labelPlace {
	d, err := os.Open(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return placeAway
		}
		return placeClosed
	}
	defer d.Close()
	switch _, err := d.Readdirnames(1); {
	case err == nil:
		return placeGone
	case errors.Is(err, io.EOF):
		return placeAway
	default:
		return placeClosed
	}
}

// labelsAwayFor is how long a label stays whose file's folder is missing
// or empty, from the first look that missed it: a folder that was really
// deleted looks the same.
const labelsAwayFor = 30 * 24 * time.Hour

// labelClock is now, for tests.
var labelClock = time.Now

// awayTooLong keeps in since when a label's file was first missed, and is
// whether that is labelsAwayFor ago.
func awayTooLong(since *string) bool {
	now := labelClock()
	at, err := time.Parse(time.RFC3339, *since)
	if err != nil || at.After(now) {
		*since = now.UTC().Format(time.RFC3339)
		return false
	}
	return now.Sub(at) >= labelsAwayFor
}
