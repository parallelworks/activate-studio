package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A folder pass, the one an upload or a saved text asks for, cut off by a
// stop or a kill: the next start does not begin it again (its job is gone
// with the Studio that ran it), and one sync takes it up, since the cut
// pass wrote no sync record. The page tells the person so on that word.
func TestACutFolderPassIsTakenUpByOneSync(t *testing.T) {
	for _, ph := range []string{"names", "text", "meaning"} {
		for _, how := range []string{"kill", "stop"} {
			t.Run(ph+"/"+how, func(t *testing.T) {
				f := cutFixture(t)
				if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
					t.Fatalf("the first build: %s", j.State)
				}
				// A file put in a folder, then its folder's pass, as an upload does.
				write(t, filepath.Join(f.kb, "alpha", "late.txt"), cutLater["alpha/late.txt"])
				time.Sleep(1100 * time.Millisecond)
				if !f.cutAt("folder", ph, 1, how) {
					t.Fatalf("the folder pass never reached %s", ph)
				}
				g := f.startOn("")
				ctx := context.Background()
				g.ix.atStart(ctx)
				g.ix.earlier.Wait()
				g.ix.unreadWaits()
				g.ix.syncing(ctx, g.ix.openAtStart)
				g.settledJobs()
				afterStart := treeContents(t, g)
				g.ix.Sweep(ctx, func(string) {})
				g.settledJobs()
				afterSync := treeContents(t, g)
				want := wholeAgain(t, f)
				if afterStart == want {
					t.Fatalf("the start alone holds the file: this no longer shows what the sync does")
				}
				if afterSync != want {
					t.Errorf("after one sync:\n%s\nwant, as a whole build:\n%s", afterSync, want)
				}
			})
		}
	}
}
