// Package cli is the command line of the extraction pass, the stand-in for
// `node server/dist/preextract.js` followed by the extraction step of
// `indexer/enrich.py`:
//
//	studio-server extract --kb-root DIR --extract-cache DIR [--subdir REL] [--no-recurse]
//	  [--jobs N] [--progress] [--no-ocr] [--no-documents] [--pdf-reader auto|pdftotext|pypdf]
//	  [--soffice PATH] [--extractors FILE] [--report FILE] [--download] [--stage auto|on|off]
//
// It fills the extract cache and prints the pass's summary as one JSON
// line on stdout, after `@progress {...}` lines with --progress. Problems
// with single files go to stderr, one line each, and do not fail the
// pass. Contributed extractors (extract.External) are read from
// --extractors, else from the file STUDIO_EXTRACTORS names, else from
// INDEX_BASE/extractors.json when it exists. Images are described by a vision model when ADE_VISION_MODEL and
// a gateway key are set, as for enrich.py.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/mounts"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// Main runs the command with args (without the program name) and returns
// its exit status: 0, 1 when the pass failed, 2 for a bad command line.
func Main(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	fs.SetOutput(stderr)
	kb := fs.String("kb-root", "", "the knowledge base")
	cache := fs.String("extract-cache", "", "the extract cache")
	subdir := fs.String("subdir", "", "restrict to this KB-relative folder")
	noRecurse := fs.Bool("no-recurse", false, "read only the subdir itself, not the folders in it")
	skipFile := fs.String("skip-file", "", "the folder names to pass over, one a line: the index's skip file (default: the built-in list)")
	skipTypes := fs.String("skip-types-file", "", "the file types whose files are not read, one a line (\".iso\")")
	ef := AddExtractorFlags(fs)
	progress := fs.Bool("progress", false, "print @progress lines on stdout")
	report := fs.String("report", "", "also write the summary to this JSON file")
	download := fs.Bool("download", false, "read files that are online only (cloud storage placeholders), which downloads them")
	stage := fs.String("stage", "auto", "copy each document here before reading it: auto (where the knowledge base is on a network share), on, or off")
	inFlight := fs.String("in-flight", "", "keep this file naming the files being read, one a line")
	leaveOut := fs.String("leave-out", "", "a list of files not to read for the memory limit, as AddLeftOut writes it")
	restOf := fs.String("rest-of", "", "read the next pages of this KB-relative scanned document its entry names as not read, and print what was done as JSON (extract.ReadRest)")
	restFailed := fs.Bool("rest-failed", false, "with --rest-of, read again the pages that failed: a person's press")
	restTried := fs.String("rest-tried", "", "with --rest-failed, the pages this press read already that failed, comma-separated")
	restBatch := fs.Int("rest-batch", 0, "with --rest-of, how many pages (default 8)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch *stage {
	case "auto", "on", "off":
	default:
		fmt.Fprintln(stderr, "extract: --stage must be auto, on or off")
		return 2
	}
	if *kb == "" || *cache == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: studio-server extract --kb-root DIR --extract-cache DIR [--subdir REL] [--no-recurse] [--skip-file FILE] [--skip-types-file FILE] [--jobs N] [--progress] [--no-ocr] [--no-documents] [--pdf-reader auto|pdftotext|pypdf] [--soffice PATH] [--extractors FILE] [--report FILE] [--download] [--stage auto|on|off] [--in-flight FILE] [--leave-out FILE]")
		return 2
	}
	var skip map[string]bool
	if *skipFile != "" {
		names, err := skipfile.Read(*skipFile)
		if err != nil {
			fmt.Fprintf(stderr, "extract: %v\n", err)
			return 2
		}
		skip = skipfile.Set(names)
	}
	var types []string
	if *skipTypes != "" {
		names, err := skipfile.Read(*skipTypes)
		if err != nil {
			fmt.Fprintf(stderr, "extract: %v\n", err)
			return 2
		}
		types = skipfile.CleanTypes(names)
	}
	if err := reach.FromEnv(); err != nil {
		fmt.Fprintf(stderr, "extract: %v\n", err)
		return 2
	}
	x, rc := ef.Extractor(stderr)
	if x == nil {
		return rc
	}
	x.SetDownload(*download)
	switch net := mounts.Network(*kb); {
	case *stage == "on", *stage == "auto" && net != "":
		x.SetStage(true)
		if net != "" {
			fmt.Fprintf(stderr, "%s is on a network share (%s): each document is copied here, read once from start to end, before it is read\n", *kb, net)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *restOf != "" {
		return restMain(ctx, x, *kb, *cache, *restOf, *restFailed, *restTried, *restBatch, stdout, stderr)
	}
	var outMu sync.Mutex
	var last time.Time
	opts := extract.PassOptions{KBRoot: *kb, CacheRoot: *cache, Subdir: *subdir, NoRecurse: *noRecurse, Skip: skip, SkipTypes: types, InFlight: *inFlight}
	// The share of the Studio's memory limit the server gave this pass.
	if l := memlimit.Tool(); l > 0 {
		// A pass left running by a server that died is outside any
		// Studio's limit, and the server started again runs its own.
		studio := memlimit.Watch(ctx, os.Getppid(), os.Getppid, func() {
			fmt.Fprintln(stderr, "extract: the server that started this pass is gone; stopping")
			os.Exit(3)
		})
		// The pass's own memory with its helpers' (pdftotext, soffice,
		// tesseract), which hold most of it while they read.
		self := os.Getpid()
		opts.Budget = &memlimit.Budget{Limit: l, Whole: memlimit.StopLine(memlimit.Limit()), Studio: studio, RSS: func() uint64 {
			t, _ := memlimit.Tree(self)
			return t
		}}
		extract.CleanStages()
	}
	if *leaveOut != "" {
		l, err := extract.ReadLeftOut(*leaveOut, memlimit.Tool())
		if err != nil {
			fmt.Fprintf(stderr, "extract: %v\n", err)
			return 2
		}
		opts.LeftOut = l
	}
	if *progress {
		// At most a few lines a second, and always the first and last.
		opts.Progress = func(done, total int) {
			now := time.Now()
			if done != 0 && done != total && now.Sub(last) < 250*time.Millisecond {
				return
			}
			last = now
			b, _ := json.Marshal(map[string]any{"phase": "documents", "done": done, "total": total})
			outMu.Lock()
			fmt.Fprintf(stdout, "@progress %s\n", b)
			outMu.Unlock()
		}
	}
	s, err := x.Run(ctx, opts)
	if err != nil {
		fmt.Fprintf(stderr, "extract: %v\n", err)
		return 1
	}
	b, _ := json.Marshal(s)
	fmt.Fprintf(stdout, "%s\n", b)
	if *report != "" {
		if err := os.WriteFile(*report, b, 0o644); err != nil {
			fmt.Fprintf(stderr, "extract: %v\n", err)
			return 1
		}
	}
	return 0
}

// ExtractorFlags are the command line options that configure the
// extractor, shared by every command that reads files with it.
type ExtractorFlags struct {
	jobs                           *int
	noOCR, noDocs                  *bool
	pdfReader, soffice, extractors *string
}

// AddExtractorFlags defines the extractor's options on fs.
func AddExtractorFlags(fs *flag.FlagSet) *ExtractorFlags {
	return &ExtractorFlags{
		jobs:       fs.Int("jobs", 0, "documents read side by side, and the most OCR processes at once (default: the CPU count)"),
		noOCR:      fs.Bool("no-ocr", false, "do not run tesseract on images or scanned PDFs"),
		noDocs:     fs.Bool("no-documents", false, "leave PDFs and Office documents unread (indexed by name)"),
		pdfReader:  fs.String("pdf-reader", "auto", "how a PDF downmark did not convert is read: auto, pdftotext, or pypdf (the built-in reader)"),
		soffice:    fs.String("soffice", "", "LibreOffice's soffice, for a legacy file the readers here get nothing from"),
		extractors: fs.String("extractors", "", "a JSON file of contributed extractors (default: $STUDIO_EXTRACTORS, else INDEX_BASE/extractors.json if present)"),
	}
}

// Jobs is the --jobs value.
func (f *ExtractorFlags) Jobs() int { return *f.jobs }

// Extractor is the extractor the parsed options describe, logging each
// problem with a single file to stderr as one line. It is nil, with the
// exit status to return, when the options are wrong.
func (f *ExtractorFlags) Extractor(stderr io.Writer) (*extract.Extractor, int) {
	switch *f.pdfReader {
	case "auto", "pdftotext", "pypdf":
	default:
		fmt.Fprintf(stderr, "extract: --pdf-reader must be auto, pdftotext or pypdf\n")
		return nil, 2
	}
	var ext []extract.External
	if path, required := ExtractorsFile(*f.extractors, os.Getenv); path != "" {
		var err error
		ext, err = extract.LoadExternal(path)
		switch {
		case err == nil:
		case required:
			fmt.Fprintln(stderr, err)
			return nil, 2
		case !errors.Is(err, iofs.ErrNotExist):
			// A mistake in the default file leaves the contributed
			// extractors out; it does not stop the pass.
			fmt.Fprintf(stderr, "%v (contributed extractors not used)\n", err)
			ext = nil
		}
	}
	var logMu sync.Mutex
	logf := func(s string) {
		logMu.Lock()
		fmt.Fprintln(stderr, s)
		logMu.Unlock()
	}
	// downmark runs tesseract itself, with this process's environment:
	// one thread each, as the server sets it for preextract.ts.
	os.Setenv("OMP_THREAD_LIMIT", "1")
	x, err := extract.New(extract.Options{
		OCR:         !*f.noOCR,
		NoDocuments: *f.noDocs,
		PDFReader:   *f.pdfReader,
		Soffice:     *f.soffice,
		Jobs:        *f.jobs,
		Vision:      extract.VisionFromEnv(),
		External:    ext,
		Log:         logf,
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return nil, 2
	}
	return x, 0
}

// ExtractorsFile is where the contributed extractors are configured: the
// flag's value, else STUDIO_EXTRACTORS, else extractors.json in INDEX_BASE
// (the Studio's state folder, as the server resolves it). required is
// false for the last, which need not exist.
func ExtractorsFile(flagValue string, getenv func(string) string) (path string, required bool) {
	if flagValue != "" {
		return flagValue, true
	}
	if p := getenv("STUDIO_EXTRACTORS"); p != "" {
		return p, true
	}
	cfg, err := config.Load(getenv)
	if err != nil || cfg.IndexBase == "" {
		return "", false
	}
	return filepath.Join(cfg.IndexBase, "extractors.json"), false
}
