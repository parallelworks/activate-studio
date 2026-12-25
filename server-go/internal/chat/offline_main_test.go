package chat

import (
	"os"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/offlinetest"
)

// The tests stay on this machine (offlinetest): the platform's address,
// which a bed that sets none would take from the default, is a closed
// local port.
func TestMain(m *testing.M) {
	os.Setenv("PW_GATEWAY_URL", "http://"+offlinetest.ClosedAddr()+"/api/openai/v1")
	offlinetest.Main(m)
}

// platformFromCLI takes the gateway setting away for the test, so the
// platform is the pw CLI's context's, as on a Studio that sets none.
func platformFromCLI(t *testing.T) {
	t.Helper()
	t.Setenv("PW_GATEWAY_URL", "")
	os.Unsetenv("PW_GATEWAY_URL")
}
