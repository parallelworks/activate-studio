package transfers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// awayOf says whether err is a browse's answer that the location's own
// computer refused or did not answer (awayErr).
func awayOf(err error) bool {
	var e *apierr.Error
	return errors.As(err, &e) && e.Fields["away"] == true
}

// todoOf is what a browse's away answer says to do ("" for none).
func todoOf(err error) string {
	var e *apierr.Error
	if !errors.As(err, &e) {
		return ""
	}
	t, _ := e.Fields["todo"].(string)
	return t
}

// noEntryCases are folders of a location the account there may not open,
// and ones that lead outside it, which say so whatever else they are; the
// helper and SFTP say each the same (TestSFTPFS has them too). They are
// made in root, with outside beside it.
func noEntryCases(t *testing.T, root, outside string) map[string]string {
	t.Helper()
	for _, d := range []string{"locked", "xonly"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.MkdirAll(filepath.Join(outside, "sub"), 0o755)
	os.MkdirAll(filepath.Join(outside, "locked"), 0o755)
	os.Symlink(outside, filepath.Join(root, "out"))
	for d, m := range map[string]os.FileMode{filepath.Join(root, "locked"): 0, filepath.Join(root, "xonly"): 0o111, filepath.Join(outside, "locked"): 0} {
		os.Chmod(d, m)
		t.Cleanup(func() { os.Chmod(d, 0o755) })
	}
	return map[string]string{
		"locked":     "403 locked: the account there may not open this folder",
		"xonly":      "403 xonly: the account there may not open this folder",
		"out/sub":    "400 out/sub leads outside the location",
		"out/locked": "400 out/locked leads outside the location",
		// A path below one of them is said of as that folder is.
		"locked/x":       "403 locked: the account there may not open this folder",
		"out/locked/x":   "400 out/locked/x leads outside the location",
		"out/locked/x/y": "400 out/locked/x/y leads outside the location",
		// One that can be entered says what is not there, as before.
		"xonly/none": "404 xonly/none: no such folder",
	}
}

// statusSaid is err's status and its message after the location's name,
// as noEntryCases gives them.
func statusSaid(err error) string {
	msg := messageOf(err)
	if i := strings.Index(msg, ": "); i >= 0 {
		msg = msg[i+2:]
	}
	return itoa(statusOf(err)) + " " + msg
}
