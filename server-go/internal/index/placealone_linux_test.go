package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A folder indexed alone, narrowed or widened, by itself and in a sync,
// stays closed until its database is placed over one a stopped write is
// beside, and a placing that fails says so and leaves it closed.
func TestAFolderAloneStaysClosedWhileItsDatabaseIsPlaced(t *testing.T) {
	t.Cleanup(func() { settleHook = nil })
	for _, c := range []struct {
		name     string
		from, to os.FileMode
		stuck    bool
	}{{"narrowed", 0o755, 0o700, false}, {"narrowed, cannot be placed", 0o755, 0o700, true}, {"widened", 0o700, 0o755, false}, {"widened, cannot be placed", 0o700, 0o755, true}} {
		for _, sweep := range []bool{false, true} {
			f := withAccess(t, map[string]os.FileMode{"": 0o755, "alpha": c.from, "alpha/secret": 0o700})
			live := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
			os.Chmod(filepath.Join(f.kb, "alpha"), c.to)
			write(t, filepath.Join(f.kb, "alpha", "new.md"), "new words\n")
			hot := func() {
				os.WriteFile(live+"-journal", append(append([]byte{}, journalMagic...), make([]byte, 600)...), 0o600)
			}
			hot()
			at := ""
			calls := 0
			settleHook = func(db string) error {
				if db == live {
					calls++
					at = access(t, filepath.Dir(live))
					if c.stuck && calls == 2 {
						os.Remove(live)
						os.MkdirAll(live+"/x", 0o755)
					}
				}
				return errors.New("disk I/O error")
			}
			var err error
			if sweep {
				f.ix.Sweep(context.Background(), func(s string) {
					if len(s) > 13 && s[:13] == "sweep: FAILED" {
						err = errors.New(s)
					}
				})
			} else {
				err = f.job(func(c *jobCtx) error { return c.indexAlone("alpha") })
			}
			settleHook = nil
			if err == nil || at != closed || (c.to == 0o700) && access(t, filepath.Dir(live)) != closed {
				t.Errorf("sweep %v, %s: open too early, or a failure not said: %d asked, at the last alpha was %q; after it %q; secret %q; error %v", sweep, c.name, calls, at, access(t, filepath.Dir(live)), access(t, filepath.Join(filepath.Dir(live), "secret")), err)
			}
		}
	}
}
