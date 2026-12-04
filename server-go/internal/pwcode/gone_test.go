package pwcode

import (
	"errors"
	"net/http"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

func TestFolderGone(t *testing.T) {
	for said, want := range map[string]string{
		`pw code daemon: this session's workspace "/home/ann/studio-chat" no longer exists; pick the session from /resume in pw code to continue it in another directory`: "/home/ann/studio-chat",
		`pw code daemon: workspace "/home/ann/x" does not exist`:  "/home/ann/x",
		`pw code daemon: directory "/home/ann/y" does not exist`:  "/home/ann/y",
		`pw code daemon: directory "/home/ann/y" is not readable`: "",
		`model is required`: "",
	} {
		if got := FolderGone(&DaemonError{Message: said, Status: 422}); got != want {
			t.Errorf("FolderGone(%q) = %q", said, got)
		}
	}
	if FolderGone(nil) != "" {
		t.Error("nil")
	}
	if !NotStored(&DaemonError{Status: http.StatusNotFound, Message: "session not found"}) {
		t.Error("a session the daemon does not have")
	}
	if NotStored(&DaemonError{Status: http.StatusNotFound, Unreached: true}) || NotStored(errors.New("x")) {
		t.Error("not reached is not gone")
	}
	if e := statusError(422, jsonv.NewObject("code", "workspace_invalid", "detail", "d"), nil).(*DaemonError); e.Code != "workspace_invalid" {
		t.Errorf("code = %q", e.Code)
	}
}
