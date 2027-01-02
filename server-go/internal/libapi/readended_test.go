package libapi

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// TestAReadCutByTheFarSideSaysSoPlainly: an ssh session that ended under a
// read reads as the connection to the computer that ended, not as ssh's
// code; any other failure is as it was.
func TestAReadCutByTheFarSideSaysSoPlainly(t *testing.T) {
	for in, want := range map[string]string{
		"the account@labhost: the ssh session ended (255)": "the connection to labhost ended while the file was read",
		"labhost: the ssh session ended (-1)":              "the connection to labhost ended while the file was read",
		"labhost did not answer in 60 seconds":             "labhost did not answer in 60 seconds",
	} {
		if got := failReason(apierr.New(502, "%s", in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
