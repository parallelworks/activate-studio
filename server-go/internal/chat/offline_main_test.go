package chat

import (
	"os"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/offlinetest"
)

// The tests stay on this machine (offlinetest): the platform's address,
// which a bed that sets none would take from the default, is a closed
// local port. A run that asks for the real pw (PIKO_REAL_PW=fetch, in CI)
// downloads it from the platform it names, so that run is not kept here;
// the test then runs that pw in a network of its own.
func TestMain(m *testing.M) {
	os.Setenv("PW_GATEWAY_URL", "http://"+offlinetest.ClosedAddr()+"/api/openai/v1")
	var code int
	if os.Getenv("PIKO_REAL_PW") == "fetch" {
		code = m.Run()
	} else {
		code = offlinetest.Run(m)
	}
	removeStartsPW()
	os.Exit(code)
}

// platformFromCLI takes the gateway setting away for the test, so the
// platform is the pw CLI's context's, as on a Studio that sets none.
func platformFromCLI(t *testing.T) {
	t.Helper()
	t.Setenv("PW_GATEWAY_URL", "")
	os.Unsetenv("PW_GATEWAY_URL")
}
