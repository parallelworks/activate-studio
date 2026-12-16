// Package dataless tells a file that is online only: a placeholder kept
// by a cloud storage provider (OneDrive, Google Drive, Dropbox, Box,
// iCloud Drive) whose content is not on this computer, so that reading it
// downloads it. On macOS these are the dataless files of File Provider,
// marked SF_DATALESS in st_flags; a stat or a listing does not download
// them, an open for reading does.
package dataless

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// MarkEnv names an extended attribute that marks a file as online only
// where the system has no such files (Linux, Windows): a stand-in for
// tests. Unset, nothing is online only there.
const MarkEnv = "STUDIO_DATALESS_XATTR"

// Possible says whether any file can be online only here, so a caller can
// skip the check, and its stat, where none can.
func Possible() bool { return native || strings.TrimSpace(os.Getenv(MarkEnv)) != "" }

// Is says whether the file at path, whose os.Stat is st, is online only.
func Is(path string, st os.FileInfo) bool {
	if st == nil || !st.Mode().IsRegular() {
		return false
	}
	if native {
		return flagged(st)
	}
	return marked(path)
}

// Unavailable is the stand-in's value (MarkEnv's attribute) for a file
// whose download fails: Fetch says so, as a provider that cannot fetch a
// file would.
const Unavailable = "unavailable"

// Fetch is called before an online only file is read, which downloads
// it. On macOS the read itself downloads it and Fetch does nothing; the
// stand-in fails a file marked Unavailable.
func Fetch(path string) error {
	if native {
		return nil
	}
	name := strings.TrimSpace(os.Getenv(MarkEnv))
	if name != "" && xattrValue(path, name) == Unavailable {
		return errors.New("the provider could not download it")
	}
	return nil
}

// Still says whether path is online only after a read of it failed:
// the download did not happen. Only macOS can tell.
func Still(path string) bool {
	if !native {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && flagged(st)
}

// CloudFolder says whether path is in a cloud storage provider's folder,
// where files can be online only: on macOS, ~/Library/CloudStorage (OneDrive,
// Google Drive, Dropbox, Box) and iCloud Drive's ~/Library/Mobile Documents.
// A link to one (~/OneDrive) counts.
func CloudFolder(path string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	for _, d := range []string{"CloudStorage", "Mobile Documents"} {
		root := filepath.Join(home, "Library", d)
		if rel, err := filepath.Rel(root, path); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
