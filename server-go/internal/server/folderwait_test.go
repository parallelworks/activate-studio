package server

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// The gate's waits are app's, value for value.
func TestTheGatesWaitsAreTheApps(t *testing.T) {
	for a, g := range map[app.FolderWait]foldergate.Waits{
		app.WaitAdministrator: foldergate.WaitAdministrator,
		app.WaitChecking:      foldergate.WaitChecking,
		app.WaitNextSync:      foldergate.WaitNextSync,
		app.WaitSyncByHand:    foldergate.WaitSyncByHand,
	} {
		if foldergate.Waits(a) != g {
			t.Errorf("app %d, gate %d", a, g)
		}
	}
}
