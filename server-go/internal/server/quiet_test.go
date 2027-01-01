package server

import (
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/maps"
)

// quietAtEnd has the test end as the server stops, before the test's
// folders are removed (a cleanup runs before those registered ahead of it,
// so it is called after t.TempDir): what the test's requests started in
// the background ends and writes nothing more in INDEX_BASE. The stop
// hooks run (app.Drain): the library builds and the writes in the common
// format are stopped and waited for by their own; the index's jobs are
// cancelled, and waited for here with the syncs; the library registry's
// probes and counts end; the meaning maps waiting are dropped and those
// being made waited for.
func quietAtEnd(t *testing.T, a *app.App) {
	t.Helper()
	t.Cleanup(func() {
		a.Drain("the test is over", 0)
		if !libraries.Of(a).Close(time.Minute) {
			t.Error("the library registry's probes and counts still ran a minute after the test ended")
		}
		if !index.Of(a).Quiet(time.Minute) {
			t.Error("the index's jobs still ran a minute after the test ended")
		}
		if !maps.Of(a).Quiet(time.Minute) {
			t.Error("a meaning map was still made a minute after the test ended")
		}
	})
}
