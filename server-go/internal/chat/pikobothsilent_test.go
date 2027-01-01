//go:build !windows

package chat

import (
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A Studio of one signed in to ACTIVATE, whose account's daemon and
// endpoint daemon both take each request and answer none (as SIGSTOP
// leaves them): a new chat's machines say piko is not offered, that the
// reason is piko not answering yet (stalled), in words that do not send
// the person to restart the computer. Once both answer again, a read that
// asks afresh (check=1, as a Send does) finds piko there.
func TestANewChatsMachinesSayPikoIsNotAnsweringYetWithBothDaemonsSilent(t *testing.T) {
	t.Cleanup(pwcode.TestWaits(1500*time.Millisecond, 3*time.Second))
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: labModel}
	_, base, _ := activateDownBed(t, f, e, nil)
	thawF, thawE := freeze(t, f, ""), freeze(t, e, "")
	defer thawF()
	defer thawE()
	out := get(t, base+"/api/chat/pwcode/start?machines=own")
	if out["available"] != false || out["stalled"] != true {
		t.Fatalf("both silent: %v", out)
	}
	why, _ := out["reason"].(string)
	if !strings.Contains(why, "not answering") || strings.Contains(why, "restart the computer") {
		t.Errorf("the reason: %q", why)
	}
	thawF()
	thawE()
	until(t, "a read that asks afresh to find piko answering", func() bool {
		return get(t, base+"/api/chat/pwcode/start?machines=own&check=1")["available"] == true
	})
}
