package transfers

import (
	"context"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// A transfer no request is behind (one resumed after a restart) does not
// reach the shared library while it follows its folders' permissions; one
// a request the route table let through is behind does, and with the
// setting off every one does, as before. Other locations are unaffected.
func TestWorkNoRequestIsBehindWithFolderPermissions(t *testing.T) {
	r := newRig(t)
	on := false
	r.s.FoldersOn = func() bool { return on }
	bg := context.Background()
	if _, err := r.s.resolve(bg, single, "library:kb"); err != nil {
		t.Fatalf("setting off: %v", err)
	}
	on = true
	_, err := r.s.resolve(bg, single, "library:kb")
	if err == nil || !strings.Contains(err.Error(), "Start it again") {
		t.Errorf("setting on, no request behind it: %v", err)
	}
	if _, err := r.s.resolve(foldergate.Open(bg), single, "library:kb"); err != nil {
		t.Errorf("setting on, a request let through: %v", err)
	}
	closed := foldergate.Close(foldergate.Open(bg), &foldergate.Refusal{Status: 403, Reason: "closed here"})
	if _, err := r.s.resolve(closed, single, "library:kb"); err == nil {
		t.Errorf("setting on, a request marked closed reached the shared library")
	}
	if _, err := r.s.resolve(bg, single, "computer:Downloads"); err != nil {
		t.Errorf("setting on, another location: %v", err)
	}
}
