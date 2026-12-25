package gettingstarted

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/offlinetest"
)

// The tests stay on this machine (offlinetest).
func TestMain(m *testing.M) { offlinetest.Main(m) }
