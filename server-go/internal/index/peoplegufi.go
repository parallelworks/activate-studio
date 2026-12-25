package index

import (
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// PeopleGufi is the folder of the GUFI programs that people's own accounts
// run on the shared library's index while it follows its folders'
// permissions: the Studio's own where every account may run it, else the
// copy beside the index in its place, once it is made and every account may
// run it. dir is "" where there is none, and why then says why, for the
// check before it is turned on and for the page.
func (ix *Indexer) PeopleGufi() (dir, why string) {
	sys := ix.P.GufiBin
	if sys == "" {
		return "", "this Studio has no GUFI"
	}
	whySys := posixaccess.RunnableByAll(sys)
	if whySys == "" {
		return sys, ""
	}
	if ix.inUse.State != config.IndexOn {
		return "", "the Studio's GUFI cannot be run by every account (" + whySys + "); a copy every account may run is made beside the index when it is built for the setting"
	}
	to := filepath.Join(filepath.Dir(ix.inUse.Tree), posixaccess.GufiCopyName)
	if w := posixaccess.GufiCopied(to); w != "" {
		return "", "the Studio's GUFI cannot be run by every account (" + whySys + "), and " + w
	}
	return filepath.Join(to, "bin"), ""
}
