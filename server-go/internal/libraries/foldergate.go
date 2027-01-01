package libraries

import (
	"context"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// Reachable is nil, or the refusal where ctx may not reach the shared
// library (internal/foldergate) and libs hold it: where a request's
// libraries become the shared one. on is whether the setting is on.
func Reachable(ctx context.Context, on bool, libs ...Library) error {
	for _, l := range libs {
		if l.Primary {
			return foldergate.Require(ctx, on)
		}
	}
	return nil
}
