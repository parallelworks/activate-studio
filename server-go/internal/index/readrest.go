package index

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/cli"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// ErrOCROff is ReadRest's error for a library whose index depth reads no
// scanned pages.
var ErrOCROff = errors.New("reading scanned pages (OCR) is off for this library")

// ErrRestNoAnswer is ReadRest's error where the child ended without
// saying what it did: stopped for the memory limit, or killed. Its
// entry is the last whole one; the batch is read again later.
var ErrRestNoAnswer = errors.New("the reading of the remaining pages stopped before it answered")

// ReadRest reads one batch of the remaining pages of rel, a scanned
// document of the main library read in part, in the extraction child:
// with the library's settings, tools and memory share, at the lowest
// priority, stopped with ctx.
func (ix *Indexer) ReadRest(ctx context.Context, rel string, o extract.RestOptions) (extract.RestResult, error) {
	return readRest(ctx, ix, ix.Settings.Get("kb"), rel, o)
}

// ReadRest is Indexer.ReadRest for the library w builds, stopped with ctx.
func (w *LibraryWork) ReadRest(ctx context.Context, rel string, o extract.RestOptions) (extract.RestResult, error) {
	return readRest(ctx, w.c.ix, w.c.settings, rel, o)
}

func readRest(ctx context.Context, ix *Indexer, s Settings, rel string, o extract.RestOptions) (extract.RestResult, error) {
	rec := &jobRec{pub: &IndexJob{Kind: "pages", Phases: []*Phase{}}, ctx: ctx}
	c := &jobCtx{ix: ix, rec: rec, ctx: ctx, threads: 1, settings: s}
	return c.readRest(rel, o)
}

func (c *jobCtx) readRest(rel string, o extract.RestOptions) (extract.RestResult, error) {
	ix := c.ix
	if !c.settings.OCR {
		return extract.RestResult{}, ErrOCROff
	}
	cmd, pre, err := child("extract", "STUDIO_EXTRACT_BIN")
	if err != nil {
		return extract.RestResult{}, err
	}
	args := append(pre, "--kb-root", ix.P.KBRoot, "--extract-cache", ix.P.ExtractCache,
		"--pdf-reader", c.settings.PDFReader, "--jobs", "1", "--rest-of", rel)
	if o.Failed {
		args = append(args, "--rest-failed")
		if len(o.Tried) > 0 {
			tried := make([]string, len(o.Tried))
			for i, p := range o.Tried {
				tried[i] = strconv.Itoa(p)
			}
			args = append(args, "--rest-tried", strings.Join(tried, ","))
		}
	}
	if o.Batch > 0 {
		args = append(args, "--rest-batch", strconv.Itoa(o.Batch))
	}
	extra := map[string]string{"OMP_THREAD_LIMIT": "1"}
	if share := extractShare(); share > 0 {
		extra[memlimit.ToolEnv] = strconv.FormatUint(share, 10)
	}
	t := tool{name: "extract", cmd: cmd, args: args, env: ix.gufiEnv(extra, true)}
	r, err := c.startTool(t, false)
	if err != nil {
		return extract.RestResult{}, err
	}
	out, werr := c.waitTool(func(int, int, *string) {}, t, r)
	if err := c.ctx.Err(); err != nil {
		return extract.RestResult{}, err
	}
	for i := len(out) - 1; i >= 0; i-- {
		var a cli.RestAnswer
		if json.Unmarshal([]byte(out[i]), &a) != nil {
			continue
		}
		switch {
		case a.Stale:
			return a.Result, extract.ErrRestStale
		case a.NoProgress:
			return a.Result, extract.ErrRestNoProgress
		case a.Error != "":
			return a.Result, errors.New(a.Error)
		}
		return a.Result, nil
	}
	if werr != nil {
		return extract.RestResult{}, errors.Join(ErrRestNoAnswer, werr)
	}
	return extract.RestResult{}, ErrRestNoAnswer
}
