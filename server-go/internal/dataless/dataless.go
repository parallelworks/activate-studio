// Package dataless tells a file that is online only: a placeholder kept
// by a cloud storage provider (OneDrive, Google Drive, Dropbox, Box,
// iCloud Drive) whose content is not on this computer, so that reading it
// downloads it. On macOS these are the dataless files of File Provider,
// marked SF_DATALESS in st_flags; a stat or a listing does not download
// them, an open for reading does.
package dataless

import (
	"os"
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
