package office

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Whose documents LibreOffice may be given. A document it opens can show
// what the Studio's account reads. On a Studio nobody signs in to, that is
// the person's own; where people sign in, or a pass reads the files of
// many, a format from before 2007 is not given to it, as its parts are not
// read here first, and nothing is where an administrator turned it off.
//
// Both are in the environment, which the Studio's child processes have too.
const (
	// AloneEnv is "1" where nobody signs in. The Studio sets it or takes it
	// away when it starts (SetAlone); a process that does not know counts
	// as one for many.
	AloneEnv = "STUDIO_OFFICE_ALONE"
	// PagesEnv is "off" where an administrator keeps LibreOffice from every
	// document of a Studio people sign in to. Its own readers still read
	// the text.
	PagesEnv = "STUDIO_OFFICE_PAGES"
)

var (
	errShared = &Refused{"This is a Word, Excel or PowerPoint file in the format from before 2007. Where people sign in, the Studio does not show the pages of these. Save it as .docx, .xlsx or .pptx to see them.",
		"a Word, Excel or PowerPoint format from before 2007, which the Studio's own readers found no text in; save it as .docx, .xlsx or .pptx"}
	errOff = &Refused{"The pages of Office documents are turned off on this Studio. Download gives the file as it is.",
		"the Studio's own readers found no text in it, and LibreOffice is turned off here"}
)

// SetAlone says, here and to the child processes, whether nobody signs in.
func SetAlone(yes bool) {
	if yes {
		os.Setenv(AloneEnv, "1")
	} else {
		os.Unsetenv(AloneEnv)
	}
}

func isAlone() bool { return os.Getenv(AloneEnv) == "1" }

func isOff() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(PagesEnv))) {
	case "off", "0", "false", "no":
		return !isAlone()
	}
	return false
}

// OldFormats says whether LibreOffice is given the formats from before
// 2007, and Off whether it is given nothing.
func OldFormats() bool { return isAlone() }
func Off() bool        { return isOff() }

// Closed is why a file that begins with head is not given to LibreOffice
// here, whatever is in it; nil where it may be. It is the one place that
// decides it.
func Closed(head []byte) error {
	if isOff() {
		return errOff
	}
	if KindOf(head) == Compound && !isAlone() {
		return errShared
	}
	return nil
}

// turn is had by the one conversion that runs at a time for the pages.
var turn = make(chan struct{}, 1)

// Turn waits for a conversion's turn, which done ends. A document is read
// (Prepare) before, so that one that takes long keeps no other waiting.
func Turn(ctx context.Context) (done func(), err error) {
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// folderOf begins the name of each run's folder.
const folderOf = "studio-office-"

// RemoveLeftovers removes the folders of this account's runs that a Studio
// which was ended left behind: none is older than an hour.
func RemoveLeftovers() {
	tmp := os.TempDir()
	list, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range list {
		if !strings.HasPrefix(e.Name(), folderOf) || !e.IsDir() {
			continue
		}
		st, err := e.Info()
		if err != nil || time.Since(st.ModTime()) < time.Hour || !ours(st) {
			continue
		}
		p := filepath.Join(tmp, e.Name())
		if err := os.RemoveAll(p); err != nil {
			slog.Warn("a folder left by a conversion could not be removed", "folder", p, "error", err)
		}
	}
}
