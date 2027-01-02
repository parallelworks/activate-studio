package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// RestAnswer is what `extract --rest-of` prints: one batch's result, and
// the error that ended it, where one did (stale for a file that changed
// since its entry was written, noProgress for a batch from which nothing
// was learnt).
type RestAnswer struct {
	Result     extract.RestResult `json:"result"`
	Error      string             `json:"error,omitempty"`
	Stale      bool               `json:"stale,omitempty"`
	NoProgress bool               `json:"noProgress,omitempty"`
}

// restMain reads one batch of rel's remaining pages.
func restMain(ctx context.Context, x *extract.Extractor, kb, cache, rel string, failed bool, tried string, batch int, stdout, stderr io.Writer) int {
	o := extract.RestOptions{Failed: failed, Batch: batch}
	for _, f := range strings.Split(tried, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		p, err := strconv.Atoi(f)
		if err != nil || p < 1 {
			fmt.Fprintf(stderr, "extract: --rest-tried: %q is not a page\n", f)
			return 2
		}
		o.Tried = append(o.Tried, p)
	}
	extract.LowerPriority()
	if memlimit.Tool() > 0 {
		// Left running by a server that died, it stops.
		memlimit.Watch(ctx, os.Getppid(), os.Getppid, func() { os.Exit(3) })
	}
	res, err := x.ReadRest(ctx, filepath.Join(kb, filepath.FromSlash(rel)), rel, cache, o)
	a := RestAnswer{Result: res}
	if err != nil {
		a.Error, a.Stale, a.NoProgress = err.Error(), errors.Is(err, extract.ErrRestStale), errors.Is(err, extract.ErrRestNoProgress)
	}
	b, _ := json.Marshal(a)
	fmt.Fprintf(stdout, "%s\n", b)
	if err != nil && !a.Stale {
		return 1
	}
	return 0
}
