package server

import (
	"os"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/offlinetest"
)

// The tests stay on this machine (offlinetest); the every-route beds ask
// the model gateway's health, which goes to a closed local port.
func TestMain(m *testing.M) {
	os.Setenv("PW_GATEWAY_URL", "http://"+offlinetest.ClosedAddr()+"/api/openai/v1")
	offlinetest.Main(m)
}
