package index

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/cli"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// ---- running the tools ----

const watchdog = 30 * time.Minute

var (
	alreadyExists = regexp.MustCompile(`Already exists!\s*$`)
	warnLine      = regexp.MustCompile(`\bfailed\b|^preextract: .*: |embed error`)
)

// tool is one program a job runs.
type tool struct {
	name     string // for the log
	cmd      string
	args     []string
	env      []string
	onDenied func(paths []string)
	onErr    func(line string)
}

// child is the command line of a helper this binary runs as a child:
// `<this binary> <sub>`, or the override for tests (a program taking the
// subcommand's flags itself).
func child(sub, override string) (string, []string, error) {
	if v := os.Getenv(override); v != "" {
		return v, nil, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	return exe, []string{sub}, nil
}

// runTool is indexing.ts's runTool: the program's @progress lines move the
// phase, every other line goes to the index log, and lines about a single
// file that failed are counted as the job's warnings. It runs in a process
// group of its own, so stopping the job stops its workers too.
func (c *jobCtx) runTool(ph *phaseH, t tool) ([]string, error) {
	out, _, err := c.runToolR(ph, t)
	return out, err
}

// runToolR is runTool, with the tool run, which says whether the server
// stopped it for the memory limit.
func (c *jobCtx) runToolR(ph *phaseH, t tool) ([]string, *running, error) {
	r, err := c.startTool(t, false)
	if err != nil {
		return nil, nil, err
	}
	out, err := c.waitTool(ph.progressFn(), t, r)
	return out, r, err
}

// progressFn is ph's progress, nil for none.
func (ph *phaseH) progressFn() func(done, total int, step *string) {
	if ph == nil {
		return nil
	}
	return ph.progress
}

// running is a tool started, its output not yet read.
type running struct {
	cmd            *exec.Cmd
	stdin          io.WriteCloser // nil unless asked for
	stdout, stderr io.ReadCloser
	mem            *memlimit.Handle
}

// memStopped is the stop of tool run r for the memory limit
// (memlimit.Govern), if the server stopped it.
func (r *running) memStopped() (memlimit.Stop, bool) {
	if r == nil {
		return memlimit.Stop{}, false
	}
	return r.mem.Stopped()
}

func (c *jobCtx) startTool(t tool, withStdin bool) (*running, error) {
	if c.aborted() {
		return nil, ErrCancelled
	}
	r := &running{cmd: exec.Command(t.cmd, t.args...)}
	cmd := r.cmd
	cmd.Env = t.env
	ownGroup(cmd)
	var err error
	if withStdin {
		if r.stdin, err = cmd.StdinPipe(); err != nil {
			return nil, err
		}
	}
	if r.stdout, err = cmd.StdoutPipe(); err != nil {
		return nil, err
	}
	if r.stderr, err = cmd.StderrPipe(); err != nil {
		return nil, err
	}
	// The extraction and embedding passes are run again with fewer
	// workers when stopped, so the server stops them first; GUFI's is
	// not.
	class := memlimit.Work
	if t.name == "extract" || t.name == "embed" {
		class = memlimit.Index
	}
	r.mem = memlimit.Track(class)
	memlimit.Prepare(cmd, class)
	// Marked as writing in this data folder's index, so one a server that
	// was killed left running is ended (memlimit.EndLeftIndexWriters).
	if base := c.ix.dataFolder(); base != "" {
		cmd.Env = append(cmd.Env, memlimit.IndexWriterEnv+"="+memlimit.IndexWriterMark(base))
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: %s", t.name, err.Error())
	}
	r.mem.Started(cmd.Process.Pid)
	return r, nil
}

// waitTool reads a started tool's output until it exits: runTool's second
// half. Its @progress lines go to progress.
func (c *jobCtx) waitTool(progress func(done, total int, step *string), t tool, r *running) ([]string, error) {
	cmd, stdout, stderr := r.cmd, r.stdout, r.stderr
	var mu sync.Mutex
	var out, errTail, denied []string
	last := time.Now()
	var timedOut bool
	stopped := make(chan struct{})
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-c.ctx.Done():
				killGroup(cmd, false)
				select {
				case <-stopped:
				case <-time.After(c.killGrace()):
					killGroup(cmd, true)
				}
				return
			case <-tick.C:
				mu.Lock()
				idle := time.Since(last) > watchdog
				if idle && !timedOut {
					timedOut = true
					errTail = append(errTail, fmt.Sprintf("no progress for %d minutes", int(watchdog.Minutes())))
				}
				mu.Unlock()
				if idle {
					c.log(fmt.Sprintf("%s: no progress for %d minutes; stopping it", t.name, int(watchdog.Minutes())))
					killGroup(cmd, false)
					go func() {
						select {
						case <-stopped:
						case <-time.After(5 * time.Second):
							killGroup(cmd, true)
						}
					}()
				}
			}
		}
	}()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			mu.Lock()
			last = time.Now()
			mu.Unlock()
			if strings.HasPrefix(line, "@progress ") {
				var p struct {
					Done  any     `json:"done"`
					Total any     `json:"total"`
					Step  *string `json:"step"`
				}
				if json.Unmarshal([]byte(line[10:]), &p) == nil && progress != nil {
					progress(jsInt(p.Done), jsInt(p.Total), p.Step)
				}
				continue
			}
			if strings.TrimSpace(line) == "" || alreadyExists.MatchString(line) {
				continue
			}
			mu.Lock()
			out = append(out, line)
			mu.Unlock()
			if c.kind() == "build" {
				c.log(t.name + ": " + truncRunes(strings.TrimSpace(line), 500))
			}
		}
		io.Copy(io.Discard, stdout)
	}()
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			tl := strings.TrimSpace(sc.Text())
			mu.Lock()
			last = time.Now()
			mu.Unlock()
			if tl == "" || alreadyExists.MatchString(tl) {
				continue
			}
			if t.onErr != nil {
				t.onErr(tl)
			}
			c.log(t.name + ": " + truncRunes(tl, 500))
			mu.Lock()
			if deniedLineRe.MatchString(tl) && len(denied) < 500 {
				denied = append(denied, tl)
			}
			errTail = append(errTail, tl)
			if len(errTail) > 20 {
				errTail = errTail[1:]
			}
			mu.Unlock()
			if warnLine.MatchString(tl) {
				c.with(func(j *IndexJob) {
					j.WarningCount++
					if len(j.Warnings) < 20 {
						j.Warnings = append(j.Warnings, truncRunes(strings.TrimLeft(tl, " \t"), 300))
					}
				})
			}
		}
		io.Copy(io.Discard, stderr)
	}()
	wg.Wait()
	werr := cmd.Wait()
	close(stopped)
	if c.aborted() {
		return nil, ErrCancelled
	}
	code := 0
	if werr != nil {
		var ee *exec.ExitError
		if errors.As(werr, &ee) {
			code = ee.ExitCode()
		} else {
			return nil, fmt.Errorf("%s: %s", t.name, werr.Error())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if code != 0 && t.onDenied != nil && len(denied) > 0 && OnlyDenied(strings.Join(errTail, "\n")) {
		t.onDenied(DeniedPaths(strings.Join(denied, "\n")))
		return out, nil
	}
	if code != 0 {
		tail := errTail
		if len(tail) > 3 {
			tail = tail[len(tail)-3:]
		}
		msg := strings.Join(tail, " ")
		if msg == "" {
			msg = fmt.Sprintf("exit %d", code)
			if code < 0 {
				msg = "exit null"
			}
		}
		return nil, fmt.Errorf("%s: %s", t.name, msg)
	}
	return out, nil
}

func jsInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return int(f)
		}
	}
	return 0
}

func (c *jobCtx) kind() string {
	c.ix.mu.Lock()
	defer c.ix.mu.Unlock()
	return c.rec.pub.Kind
}

func (ix *Indexer) gufiEnv(extra map[string]string, noLib bool) []string {
	return gufi.EnvFor(ix.P.GufiBin, os.Environ(), extra, gufi.EnvOptions{NoLibraries: noLib})
}

// surveyDirs counts the folders indexing enters, those skipNames does not
// name, and lists those whose owner may not write them.
func surveyDirs(root string, maxLevel0 bool, skipNames []string) (int, []Locked) {
	return surveyDirsProgress(root, maxLevel0, skipNames, nil)
}

// surveyDirsProgress is surveyDirs, calling progress about every half second
// with the number of folders entered so far: the count is not known until the
// walk is over, and a big tree on a slow file system takes a while to give it.
func surveyDirsProgress(root string, maxLevel0 bool, skipNames []string, progress func(done int)) (int, []Locked) {
	skip := skipfile.Set(skipNames)
	modes := lockingUser()
	var mu sync.Mutex
	n := 0
	var locked []Locked
	slots := make(sideBySide, scanWorkers())
	stop := make(chan struct{})
	if progress != nil {
		go func() {
			t := time.NewTicker(500 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					mu.Lock()
					done := n
					mu.Unlock()
					progress(done)
				}
			}
		}()
	}
	var wg sync.WaitGroup
	var walk func(dir, rel string, level int)
	walk = func(dir, rel string, level int) {
		if scanVisit != nil {
			scanVisit()
		}
		mu.Lock()
		n++
		mu.Unlock()
		deeper := !maxLevel0 || level < 0
		var entries []os.DirEntry
		if deeper {
			var err error
			if entries, err = os.ReadDir(dir); err != nil {
				return
			}
		}
		if modes {
			if st, err := os.Stat(dir); err == nil {
				if l := lockedEntry(dir, rel, st.Mode(), entries, skip); l != nil {
					mu.Lock()
					locked = append(locked, *l)
					mu.Unlock()
				}
			}
		}
		for _, e := range entries {
			if e.IsDir() && !skip[e.Name()] {
				r := e.Name()
				if rel != "" {
					r = rel + "/" + e.Name()
				}
				slots.run(&wg, func() { walk(filepath.Join(dir, e.Name()), r, level+1) })
			}
		}
	}
	walk(root, "", 0)
	wg.Wait()
	close(stop)
	if progress != nil {
		mu.Lock()
		done := n
		mu.Unlock()
		progress(done)
	}
	return n, locked
}

// countDbs counts the db.db files written so far under a tree.
func countDbs(root string) int {
	n := 0
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.Name() == "db.db" {
				n++
			}
		}
		for _, e := range entries {
			if e.IsDir() {
				walk(filepath.Join(dir, e.Name()))
			}
		}
	}
	walk(root)
	return n
}

// ---- the phases ----

// pruneStaging takes the folders of files still arriving out of a tree just
// built, before anything reads it. gufi_dir2index passes over names it is
// given whole, and these end in something random.
func pruneStaging(built string) error {
	return filepath.WalkDir(built, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != built {
				return fs.SkipDir
			}
			return nil
		}
		if p == built || !d.IsDir() || !staging.Name(d.Name()) {
			return nil
		}
		if err := rmTree(p); err != nil {
			return err
		}
		return fs.SkipDir
	})
}

// names is gufi_dir2index into dest; it returns the tree it wrote.
func (c *jobCtx) names(src, dest string, maxLevel0 bool) (string, error) {
	ix := c.ix
	ph := c.phase("names")
	if err := ph.start(0); err != nil {
		return "", err
	}
	counting := "counting folders"
	total, locked := surveyDirsProgress(src, maxLevel0, ix.SkipDirs(), func(done int) {
		ph.progress(done, 0, &counting)
	})
	ph.progress(0, total, nil)
	if err := rmTree(dest); err != nil {
		return "", err
	}
	made := fs.FileMode(0o755)
	if c.mirror != nil || c.apart {
		// GUFI's own modes stay behind this one until the mirror's are set,
		// or the tree is put in use.
		made = 0o700
	}
	if err := os.MkdirAll(dest, made); err != nil {
		return "", err
	}
	built := filepath.Join(dest, filepath.Base(src))
	if err := prepareIndex(built, locked); err != nil {
		return "", err
	}
	c.denied = nil
	var unmade []string
	var umu sync.Mutex
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				ph.progress(min(countDbs(built), total), total, nil)
			}
		}
	}()
	args := []string{"-x", "-n", strconv.Itoa(c.threads)}
	if maxLevel0 {
		args = append(args, "--max-level", "0")
	}
	// GUFI built under Cygwin splits paths on "/" only: given C:\kb it
	// named the tree it wrote "C:\kb" instead of "kb".
	args = append(args, "--skip-file", ix.P.SkipFile, filepath.ToSlash(src), filepath.ToSlash(dest))
	gufi := tool{
		name: "gufi_dir2index", cmd: filepath.Join(ix.P.GufiBin, "gufi_dir2index"), args: args, env: ix.gufiEnv(nil, false),
		onDenied: func(paths []string) {
			paths = slices.DeleteFunc(paths, staging.In)
			if len(paths) == 0 {
				return
			}
			c.log(fmt.Sprintf("%d folder(s) could not be read and are left out: %s", len(paths), strings.Join(first(paths, 5), ", ")))
			if ix.deniedTo != nil {
				ix.deniedTo(paths)
				return
			}
		},
		onErr: func(line string) {
			// gufi_dir2index goes on past a folder it may not read, and
			// ends well: this line is all it says.
			if ix.deniedTo == nil && deniedLineRe.MatchString(line) {
				umu.Lock()
				for _, p := range DeniedPaths(line) {
					if st, err := os.Lstat(p); err == nil && st.IsDir() && !staging.In(p) {
						c.denied = append(c.denied, p)
					}
				}
				umu.Unlock()
			}
			for _, d := range unmadeIndexDirs(line) {
				if p := sourceOf(d, built, src); p != "" && !staging.In(p) {
					umu.Lock()
					unmade = append(unmade, p)
					umu.Unlock()
				}
			}
		},
	}
	// Stopped for the memory limit (memlimit.Govern), the walk starts
	// over once the memory is back, a few times: it keeps nothing.
	_, r, err := c.runToolR(nil, gufi)
	for try := 1; err != nil && try <= 3 && !c.aborted(); try++ {
		stop, stopped := r.memStopped()
		if !stopped {
			break
		}
		// Stopped for others' sake (work waiting to start, the computer):
		// it waits for the room, and that is not one of its tries.
		if stop.Cause != memlimit.CauseLimit {
			if err = c.waitForMemory(stop, try, "walking the folders", ph.say); err != nil {
				break
			}
			try--
			umu.Lock()
			unmade, c.denied = nil, nil
			umu.Unlock()
			_, r, err = c.runToolR(nil, gufi)
			continue
		}
		c.log(fmt.Sprintf("memory limit: the Studio held %s of %s while the folders were walked; walking them again in a moment", memlimit.Bytes(stop.Total), memlimit.Bytes(stop.Limit)))
		select {
		case <-c.ctx.Done():
			err = ErrCancelled
		case <-time.After(time.Duration(try) * 10 * time.Second):
			umu.Lock()
			unmade, c.denied = nil, nil
			umu.Unlock()
			_, r, err = c.runToolR(nil, gufi)
		}
	}
	close(done)
	if err != nil {
		return "", err
	}
	if ix.gufiDone != nil {
		ix.gufiDone()
	}
	openIndex(built, locked)
	if err := pruneStaging(built); err != nil {
		return "", err
	}
	checking := "checking folders that keep their own index"
	LeaveOutOwnProgress(built, src, c.log, func(done, all int) {
		ph.progress(done, all, &checking)
	})
	if err := leaveOutOutside(ix.P.KBRoot, built, src); err != nil {
		return "", err
	}
	if err := c.withholdAttributes(built, src); err != nil {
		return "", err
	}
	if len(unmade) > 0 {
		c.log(fmt.Sprintf("%d folder(s) could not be indexed and are left out: %s", len(unmade), strings.Join(first(unmade, 5), ", ")))
		if ix.deniedTo != nil {
			ix.deniedTo(unmade)
			ph.finish("")
			return built, nil
		}
		c.denied = append(c.denied, unmade...)
	}
	ph.finish("")
	return built, nil
}

func first(xs []string, n int) []string {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}

type scope struct {
	subdir    string
	noRecurse bool
}

// visionModel is the captioning model images are described with, or "":
// only where the depth reads images, AI features are on and descriptions
// are on, and, for a library built for one person, with a key of theirs.
func (c *jobCtx) visionModel() string {
	m, _ := c.vision()
	return m
}

// vision is visionModel and the key the extraction child describes images
// with: "" for the Studio's own (extract.GatewayKey), else the person's
// (LibraryWorkOptions.VisionKey).
func (c *jobCtx) vision() (model, key string) {
	if c.ix.App == nil || c.ix.App.Settings == nil {
		return "", ""
	}
	eff := c.ix.App.Settings.Effective()
	if !eff.AiEnabled || !c.settings.OCR || !c.settings.ImageDescriptions || eff.VisionModel == "" {
		return "", ""
	}
	if c.visionKey == nil {
		return eff.VisionModel, ""
	}
	k, why, ok := c.visionKey()
	if !ok || k == "" {
		if why != "" {
			c.log("images are not described: " + why)
		}
		return "", ""
	}
	return eff.VisionModel, k
}

// visionEnv is the extraction child's environment env with images
// described by model with key: the Studio's own key for "", never one the
// Studio's own environment names for a person's.
func visionEnv(env []string, model, key string) []string {
	env = without(without(env, "ADE_VISION_MODEL"), extract.VisionKeyEnv)
	if model == "" {
		return env
	}
	env = append(env, "ADE_VISION_MODEL="+model)
	if key != "" {
		env = append(env, extract.VisionKeyEnv+"="+key)
	}
	return env
}

func (ix *Indexer) extractorsFile() string { return filepath.Join(ix.P.IndexBase, "extractors.json") }

// documents is the extraction pass, `studio-server extract`, into the
// extract cache: documents, and in Go the images and the formats enrich.py
// read itself too. ahead is the pass when it began beside the names phase.
func (c *jobCtx) documents(s scope, ahead *docsAhead) error {
	ph := c.phase("documents")
	if !c.settings.Documents {
		ph.skip("the index depth is names")
		return nil
	}
	if err := ph.start(0); err != nil {
		return err
	}
	var note string
	var err error
	if ahead != nil {
		note, err = ahead.wait(ph)
	} else {
		note, err = c.extractDocuments(s, ph.progress)
	}
	if err != nil {
		return err
	}
	ph.finish(note)
	return nil
}

// docsAhead is a sync's extraction pass begun beside its names phase,
// which neither reads nor writes the extract cache. Its progress is held
// until its phase starts.
type docsAhead struct {
	cancel context.CancelFunc
	done   chan struct{}
	note   string
	err    error

	mu          sync.Mutex
	ph          *phaseH
	held        bool
	done0, all0 int
	step0       *string
}

// startDocuments begins s's extraction pass; nil where the depth reads no
// documents.
func (c *jobCtx) startDocuments(s scope) *docsAhead {
	if !c.settings.Documents {
		return nil
	}
	a := &docsAhead{done: make(chan struct{})}
	cc := *c
	cc.ctx, a.cancel = context.WithCancel(c.ctx)
	go func() {
		defer close(a.done)
		a.note, a.err = cc.extractDocuments(s, a.progress)
	}()
	return a
}

func (a *docsAhead) progress(done, total int, step *string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ph != nil {
		a.ph.progress(done, total, step)
		return
	}
	a.held, a.done0, a.all0 = true, done, total
	if step != nil {
		a.step0 = step
	}
}

// wait shows the pass in ph and waits for its note.
func (a *docsAhead) wait(ph *phaseH) (string, error) {
	a.mu.Lock()
	a.ph = ph
	if a.held {
		ph.progress(a.done0, a.all0, a.step0)
	}
	a.mu.Unlock()
	<-a.done
	return a.note, a.err
}

// stop ends a pass its sync no longer waits for, the child with it.
func (a *docsAhead) stop() {
	if a == nil {
		return
	}
	a.cancel()
	<-a.done
}

// extractDocuments runs the extraction pass where it has anything to read,
// and is the documents phase's note.
func (c *jobCtx) extractDocuments(s scope, progress func(done, total int, step *string)) (string, error) {
	ix := c.ix
	cmd, pre, err := child("extract", "STUDIO_EXTRACT_BIN")
	if err != nil {
		return "", err
	}
	skip, types := ix.SkipDirs(), ix.SkipTypes()
	args := append(pre, "--kb-root", ix.P.KBRoot, "--extract-cache", ix.P.ExtractCache, "--progress",
		"--pdf-reader", c.settings.PDFReader, "--skip-file", ix.P.SkipFile, "--leave-out", ix.leftOutFile())
	if len(types) > 0 {
		args = append(args, "--skip-types-file", ix.P.SkipTypesFile)
	}
	if s.subdir != "" {
		args = append(args, "--subdir", s.subdir)
	}
	if s.noRecurse {
		args = append(args, "--no-recurse")
	}
	if !c.settings.OCR {
		args = append(args, "--no-ocr")
	}
	if c.download {
		args = append(args, "--download")
	}
	if c.settings.LegacyOffice {
		if so := ix.Hooks.SofficeFound(); so != "" {
			args = append(args, "--soffice", so)
		}
	}
	extractors := ""
	if exists(ix.extractorsFile()) {
		extractors = ix.extractorsFile()
		args = append(args, "--extractors", extractors)
	}
	extra := map[string]string{"OMP_THREAD_LIMIT": "1"}
	if share := extractShare(); share > 0 {
		extra[memlimit.ToolEnv] = strconv.FormatUint(share, 10)
	}
	vm, vkey := c.vision()
	env := visionEnv(ix.gufiEnv(extra, true), vm, vkey)
	leftOut, _ := extract.ReadLeftOut(ix.leftOutFile(), extractShare())
	if reused, online, ok := extractionUnchanged(ix.P.KBRoot, ix.P.ExtractCache, s, extractors, env, c.settings.OCR, c.download, skip, types, leftOut); ok {
		if c.aborted() {
			return "", ErrCancelled
		}
		if c.read != nil {
			c.with(func(*IndexJob) { *c.read = DocumentsRead{OnlineOnly: online, Counted: true} })
		}
		return convertedNote(0, reused, 0), nil
	}
	if held := reach.Env(); held != "" {
		env = append(env, held)
	}
	out, err := c.extractWithinLimit(cmd, args, env, progress)
	if err != nil {
		return "", err
	}
	note := ""
	if len(out) > 0 {
		var s struct {
			Converted   int              `json:"converted"`
			Reused      int              `json:"reused"`
			OnlineOnly  int              `json:"onlineOnly"`
			UnreadCount int              `json:"unreadCount"`
			Unread      []extract.Unread `json:"unread"`
		}
		if json.Unmarshal([]byte(out[len(out)-1]), &s) == nil {
			note = convertedNote(s.Converted, s.Reused, s.UnreadCount)
			if c.read != nil {
				c.with(func(*IndexJob) { *c.read = DocumentsRead{OnlineOnly: s.OnlineOnly, Counted: true} })
			}
			c.addUnread(s.UnreadCount, s.Unread)
		}
	}
	return note, nil
}

// withFlag is args with flag's value set to v.
func withFlag(args []string, flag, v string) []string {
	args = slices.Clone(args)
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			args[i+1] = v
			return args
		}
	}
	return append(args, flag, v)
}

func (ix *Indexer) leftOutFile() string {
	return filepath.Join(ix.P.IndexBase, "left-out-for-memory.txt")
}

// extractShare is the part of the Studio's memory limit the extraction
// pass may hold, and embedShare the embedding pass's, which can run beside
// it (earlyEmbedder): the quarter left is the server's, for the pages it
// draws and the searches it runs while the index builds.
func extractShare() uint64 { return memlimit.Limit() / 8 * 5 }

func embedShare() uint64 { return memlimit.Limit() / 8 }

// extractWithinLimit runs the extraction pass with as many workers as the
// thread setting asks and the memory limit holds. Stopped by the server
// for the memory limit (memlimit.Govern), it runs again, keeping what it
// read: with half the workers, down to one. With one, a stop while the
// rest of the Studio or the computer held the memory is waited out, and a
// file the pass was reading alone at two stops in a row is left out:
// listed (Indexer.leftOutFile) and reported as not read until it changes
// or the limit is raised.
func (c *jobCtx) extractWithinLimit(cmd string, args, env []string, progress func(done, total int, step *string)) ([]string, error) {
	share := extractShare()
	jobs := memlimit.Jobs(c.threads, share, memlimit.PerExtractJob)
	if jobs < c.threads {
		c.log(fmt.Sprintf("memory limit %s: the documents are read %d at a time, not %d", memlimit.Describe(), jobs, c.threads))
	}
	flight, err := os.CreateTemp("", "studio-extract-in-flight-")
	if err != nil {
		return nil, err
	}
	flight.Close()
	defer os.Remove(flight.Name())
	done, lastDone, all := 0, 0, 0
	track := func(d, total int, step *string) {
		done, all = d, total
		if progress != nil {
			progress(d, total, step)
		}
	}
	show := func(step string) {
		if progress != nil {
			progress(done, all, &step)
		}
	}
	waits, suspect := 0, ""
	for {
		done = 0
		t := tool{name: "extract", cmd: cmd, args: append(slices.Clone(args), "--jobs", strconv.Itoa(jobs), "--in-flight", flight.Name()), env: env}
		r, err := c.startTool(t, false)
		if err != nil {
			return nil, err
		}
		out, err := c.waitTool(track, t, r)
		if err == nil {
			return out, nil
		}
		stop, stopped := r.memStopped()
		if !stopped || c.aborted() {
			return nil, err
		}
		// A run that got further than the last one is progress.
		if done > lastDone {
			waits = 0
		}
		lastDone = done
		// Only a stop for the pass's own size reads fewer at a time or
		// blames a file. One that made room for other work, or for the
		// computer, or that work of the moment (pages, terminals) took
		// over the line, is waited out, as is one where the rest of the
		// Studio held most of the memory.
		others := stop.Passing() || stop.RSS < share/2
		if jobs > 1 && !others {
			jobs = max(1, jobs/2)
			c.log(fmt.Sprintf("memory limit: the Studio held %s of %s; reading the documents %d at a time", memlimit.Bytes(stop.Total), memlimit.Bytes(stop.Limit), jobs))
			continue
		}
		rels := extract.ReadInFlight(flight.Name())
		if others || len(rels) == 0 {
			// The rest of the Studio (pages being drawn, searches) or of
			// the computer held the memory, not this pass's file: again
			// once that has passed.
			// It waits as long as that lasts, longer each time, never
			// failing the index for memory this pass does not hold.
			waits++
			if err := c.waitForMemory(stop, waits, "reading the documents", show); err != nil {
				return nil, err
			}
			continue
		}
		// Memory the pass kept from the files before is gone in a new
		// run: a file is to blame once it alone takes the pass over twice.
		if key := strings.Join(rels, "\n"); key != suspect {
			suspect = key
			c.log(fmt.Sprintf("memory limit: the documents pass held %s reading %s; reading it again on its own", memlimit.Bytes(stop.RSS), strings.Join(rels, ", ")))
			continue
		}
		suspect = ""
		if err := extract.AddLeftOut(c.ix.leftOutFile(), c.ix.P.KBRoot, rels, share); err != nil {
			return nil, err
		}
		c.log("memory limit: left out " + strings.Join(rels, ", ") + ": " + extract.ReasonMemory)
	}
}

// memoryWait is how long a pass waits for room the server and its
// services alone leave it before the index fails, and memoryPause the
// least it waits after a first stop (twice it after a second, and so on,
// up to a minute).
var (
	memoryWait  = 10 * time.Minute
	memoryPause = 5 * time.Second
	// What the Governor measures, as the tests give it.
	roomForIndex       = memlimit.RoomForIndex
	roomBesideServices = memlimit.RoomBesideServices
	memoryUsed         = memlimit.Used
)

const indexNeed = memlimit.IndexNeed

// waitForMemory waits, after stop, until the rest of the Studio leaves an
// indexing pass room under the stop line and the Studio need not give way
// to the computer, saying so in the log and the job's status. Work of the
// moment (pages, terminals, tool calls) ends, so while only that holds the
// room it waits as long as it takes. It fails the index only once the
// server and its long-lived services alone have left too little room for
// memoryWait together: then waiting would never end, and the limit is too
// small for this Studio.
func (c *jobCtx) waitForMemory(stop memlimit.Stop, waits int, what string, show func(step string)) error {
	why := fmt.Sprintf("the rest of the Studio held %s of %s", memlimit.Bytes(stop.Total-min(stop.RSS, stop.Total)), memlimit.Bytes(stop.Limit))
	switch stop.Cause {
	case memlimit.CauseComputer:
		why = "the computer was running out of memory"
	case memlimit.CauseRoom:
		why = "pages and other work waiting to start needed the room"
	}
	c.log(fmt.Sprintf("memory limit: %s; waiting for memory before %s again", why, what))
	show("waiting for memory: " + why)
	// At least a moment, longer each time, so a pass stopped for the
	// computer's sake does not start again into the same pressure.
	pause := min(time.Duration(max(waits, 1))*memoryPause, time.Minute)
	var short time.Time // since when the services alone leave too little
	for {
		select {
		case <-c.ctx.Done():
			return ErrCancelled
		case <-time.After(pause):
		}
		pause = min(time.Second, memoryPause)
		u := memoryUsed()
		if roomForIndex() >= indexNeed && !u.Yield {
			return nil
		}
		if roomBesideServices() >= indexNeed {
			short = time.Time{}
			continue
		}
		if short.IsZero() {
			short = time.Now()
		}
		if time.Since(short) > memoryWait {
			return fmt.Errorf("the index waited %s for memory: the server and its services hold %s of the Studio's limit, %s, and indexing needs %s more (STUDIO_MEMORY_LIMIT, or Settings, Indexing, Building)",
				memoryWait, memlimit.Bytes(u.Server+u.ByClass["service"]), memlimit.Describe(), memlimit.Bytes(indexNeed))
		}
	}
}

// convertedNote is the documents phase's note from the extraction pass's
// counts.
func convertedNote(converted, reused, failed int) string {
	parts := []string{fmt.Sprintf("%d converted", converted)}
	if reused > 0 {
		parts = append(parts, fmt.Sprintf("%d unchanged", reused))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d could not be read", failed))
	}
	return strings.Join(parts, ", ")
}

// extractionUnchanged reports whether the extraction child would read
// nothing: every file in scope it reads has an entry it would keep as it
// is (or there is none), so it need not start. reused is the count it
// would report. What this can't settle (the contributed extractors not
// read, a folder not listed, a root build, whose pass also makes the
// cache private) is left to the child, which reports it as before. ocr is
// the OCR setting: where tesseract can't run, a thin PDF entry still
// starts the child, which then keeps it. skip is the skip file's names,
// which the child passes over, and types the file types it does not read.
func extractionUnchanged(kbRoot, cacheRoot string, s scope, extractors string, env []string, ocr, download bool, skip, types []string, leftOut extract.LeftOut) (reused, online int, ok bool) {
	if posixaccess.FileLevel() {
		return 0, 0, false
	}
	getenv := envLookup(env)
	var ext []extract.External
	if path, required := cli.ExtractorsFile(extractors, getenv); path != "" {
		var err error
		if ext, err = extract.LoadExternal(path); err != nil {
			if required || !errors.Is(err, os.ErrNotExist) {
				return 0, 0, false
			}
			ext = nil
		}
	}
	logged := false
	x, err := extract.ForPlan(extract.Options{
		OCR:      ocr,
		Download: download,
		Vision:   extract.Vision{Model: getenv("ADE_VISION_MODEL")},
		External: ext,
		// A thin PDF's page count, as the child counts it.
		Tools: &extract.Tools{Pdfinfo: extract.LookPathIn("pdfinfo", getenv("PATH"))},
		Log:   func(string) { logged = true },
	})
	if err != nil {
		return 0, 0, false
	}
	reused, online, ok, err = x.UnchangedOnline(context.Background(), extract.PassOptions{KBRoot: kbRoot, CacheRoot: cacheRoot, Subdir: s.subdir, NoRecurse: s.noRecurse,
		Skip: skipfile.Set(skip), SkipTypes: types, LeftOut: leftOut})
	if err != nil || !ok || logged {
		return 0, 0, false
	}
	// The child makes the cache its builder's alone on every pass
	// (extract.Run); a pass that does not start it must too.
	if err := posixaccess.PrivateDir(cacheRoot); err != nil && posixaccess.FileLevel() {
		return 0, 0, false
	}
	return reused, online, true
}

// envLookup is os.Getenv for a child's environment: the last value of a
// key, as exec.Cmd passes it.
func envLookup(env []string) func(string) string {
	return func(key string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if v, ok := strings.CutPrefix(env[i], key+"="); ok {
				return v
			}
		}
		return ""
	}
}

func without(env []string, key string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

type textScope struct {
	kbRoot, index, cache string
	subdir               string
	noRecurse            bool
	// previous is the live index a sync's tree replaces (WordsOptions).
	previous string
	// keepVectors: the meaning phase updates the vectors kept from
	// previous in place (WordsOptions.KeepVectors).
	keepVectors bool
	// ahead are previous's clones started after names (startClones).
	ahead *clonesAhead
}

// text writes the words tables (enrich.py's write step) over an index
// tree that mirrors kbRoot, from the files and the extract cache.
func (c *jobCtx) text(o textScope) error {
	ix := c.ix
	ph := c.phase("text")
	if c.settings.Depth == DepthNames {
		ph.skip("the index depth is names")
		return nil
	}
	if err := ph.start(0); err != nil {
		return err
	}
	c.holdForTests()
	var ext []string
	if b, err := os.ReadFile(ix.extractorsFile()); err == nil {
		var list []struct {
			Suffixes []string `json:"suffixes"`
		}
		if json.Unmarshal(b, &list) == nil {
			for _, e := range list {
				for _, s := range e.Suffixes {
					s = strings.ToLower(strings.TrimSpace(s))
					if s != "" && !strings.HasPrefix(s, ".") {
						s = "." + s
					}
					ext = append(ext, s)
				}
			}
		}
	}
	vm := c.visionModel()
	soffice := c.settings.LegacyOffice && ix.Hooks.SofficeFound() != ""
	res, err := WriteWords(c.ctx, WordsOptions{
		KBRoot: o.kbRoot, Root: ix.P.KBRoot, Index: o.index, Cache: o.cache, NoRecurse: o.noRecurse, Previous: o.previous, KeepVectors: o.keepVectors, ahead: o.ahead, Jobs: c.threads,
		Soffice: soffice, Download: c.download, VisionModel: vm != "", ImagesUseful: (c.settings.OCR && TesseractAvailable()) || vm != "", Extractors: ext,
		Skip:      skipfile.Set(ix.SkipDirs()),
		SkipTypes: ix.SkipTypes(),
		Mirror:    c.mirror,
		Progress:  func(done, total int) { ph.progress(done, total, nil) },
		Warn:      func(s string) { c.log("text: " + strings.TrimSpace(s)) },
		Unread: func(u extract.Unread) {
			c.log("text: cannot read " + u.Path + ": " + u.Reason)
			c.addUnread(1, []extract.Unread{u})
		},
	})
	if c.aborted() {
		return ErrCancelled
	}
	if err != nil {
		return fmt.Errorf("text: %w", err)
	}
	c.notIndexed(res.Missing, res.Absent)
	if res.NameOnly > 0 {
		c.log(fmt.Sprintf("text: %s files indexed by name only: their permissions are narrower than their folder's, and anyone who can enter a folder can read its index (%s)", enUS(res.NameOnly), posixaccess.Env))
	}
	ph.finish(fmt.Sprintf("%s files with text", enUS(res.Files)))
	return nil
}

// notIndexed records documents that were read but whose text is not in
// the index: each named in the log with why, and counted on the job and
// the documents pass's DocumentsRead, for the card's one line.
func (c *jobCtx) notIndexed(count int, list []extract.Unread) {
	if count == 0 {
		return
	}
	for _, u := range list {
		c.log("text: not in the index: " + u.Path + ": " + u.Reason)
	}
	if count > len(list) {
		c.log(fmt.Sprintf("text: and %s more documents read are not in the index", enUS(count-len(list))))
	}
	c.with(func(j *IndexJob) {
		j.NotIndexed += count
		if c.read != nil {
			c.read.NotIndexed += count
		}
	})
}

// startClones starts the text phase's clones of previous, the live index
// that index replaces, while the documents pass runs; nil where that phase
// writes no words.
func (c *jobCtx) startClones(index, previous string, noRecurse bool) *clonesAhead {
	if c.settings.Depth == DepthNames {
		return nil
	}
	return startClonesAhead(index, previous, noRecurse, c.threads)
}

// holdForTests holds a job at the start of its text phase while the file
// STUDIO_INDEX_HOLD_FILE names exists, so a test can stop a running job.
func (c *jobCtx) holdForTests() {
	if c.ix.holdFile == "" {
		return
	}
	for exists(c.ix.holdFile) && !c.aborted() {
		time.Sleep(50 * time.Millisecond)
	}
}

// enUS is toLocaleString('en-US') for a whole number.
func enUS(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

var (
	chunkedRe     = regexp.MustCompile(`chunked: (\d+) chunks .*?, (\d+) to embed`)
	embeddedRe    = regexp.MustCompile(`embedded: (\d+) new chunks`)
	notEmbeddedRe = regexp.MustCompile(`not embedded: (\d+) chunks: (.*)`)
)

type meaningScope struct {
	index     string
	noRecurse bool
	prune     bool
	// previous: the text phase kept the previous index's vector tables
	// (textScope.keepVectors), which the embedder updates in place.
	previous bool
}

// meaningRuns reports whether o's meaning phase will run.
func (c *jobCtx) meaningRuns(o meaningScope) bool {
	_, skip, err := c.meaningTool(o)
	return skip == "" && err == nil
}

// meaningTool is the embedder, `studio-server embed`, over o's index tree
// with the embedding cache, or why the meaning phase is skipped.
// meaningSkip is why the meaning phase will not run, known before the job
// starts, or "": the depth, the model and gufi_sqlite3.
func (c *jobCtx) meaningSkip() string { return c.ix.meaningWhy(c.settings) }

// meaningWhy is why a job at settings s does not embed, "" where it does.
func (ix *Indexer) meaningWhy(s Settings) string {
	if MeaningArgs(s.Meaning, s.MeaningSpeed) == nil {
		return "the index depth stops before search by meaning"
	}
	if !exists(ix.P.EmbedModel) && !embed.ModelPresent(embed.ModelDir(ix.P.IndexBase)) {
		return "no embedding model"
	}
	if !config.HasTool(ix.P.GufiBin, "gufi_sqlite3") {
		return "no gufi_sqlite3"
	}
	return ""
}

func (c *jobCtx) meaningTool(o meaningScope) (t tool, skip string, err error) {
	ix := c.ix
	if why := c.meaningSkip(); why != "" {
		return t, why, nil
	}
	level := MeaningArgs(c.settings.Meaning, c.settings.MeaningSpeed)
	sqlite3 := filepath.Join(ix.P.GufiBin, "gufi_sqlite3")
	cmd, pre, err := child("embed", "STUDIO_EMBED_BIN")
	if err != nil {
		return t, "", err
	}
	if posixaccess.OwnClosed() {
		// Its database made closed first: the child opens it as it is.
		if err := posixaccess.OwnEmpty(ix.P.EmbedCache); err != nil {
			return t, "", err
		}
	}
	args := append(pre, "--index", o.index, "--model", ix.P.EmbedModel, "--gufi-sqlite3", sqlite3, "--jobs", strconv.Itoa(c.threads),
		"--cache", ix.P.EmbedCache, "--progress")
	// The library's endpoint model, embedded beside the offline one: the
	// pass writes its vectors into each folder's studio_vectors table. The
	// endpoint, key and model list reach the child in its environment
	// (STUDIO_EMBED_ENDPOINT, STUDIO_EMBED_API_KEY, STUDIO_EMBED_MODELS),
	// which gufiEnv inherits; the child reports a model not in the list.
	// An endpoint set up in Settings replaces the deployment's variables.
	extra := map[string]string{"STUDIO_TMP": ix.P.IndexDir, "STUDIO_EMBED_TILE": ""}
	if embed.Tiling() {
		// Passages tile the text only under the preview (embed.Tiling).
		extra["STUDIO_EMBED_TILE"] = "1"
	}
	if !embedendpoint.Enabled() {
		// The preview is off: the child inherits this server's
		// environment, so blank the deployment's endpoint there too.
		for _, k := range []string{"STUDIO_EMBED_ENDPOINT", "STUDIO_EMBED_API_KEY", "STUDIO_EMBED_MODELS", "STUDIO_EMBED_CHARS"} {
			extra[k] = ""
		}
	}
	if e := embedendpoint.Of(ix.P.IndexBase).Resolve(); e.BaseURL != "" {
		extra["STUDIO_EMBED_ENDPOINT"] = e.BaseURL
		extra["STUDIO_EMBED_API_KEY"] = e.Key
		extra["STUDIO_EMBED_MODELS"] = strings.Join(e.Models, ",")
		if e.MaxChars > 0 {
			extra["STUDIO_EMBED_CHARS"] = strconv.Itoa(e.MaxChars)
		}
	}
	// The input window a pass resolves or learns for the endpoint model is
	// kept beside the settings: the next pass starts at it, and the depth
	// record names it so a change re-embeds the library.
	extra["STUDIO_EMBED_WINDOW"] = filepath.Join(ix.P.IndexBase, embed.WindowFile)
	if share := embedShare(); share > 0 {
		extra[memlimit.ToolEnv] = strconv.FormatUint(share, 10)
	}
	if c.settings.EmbedModel != "" && embedendpoint.Enabled() {
		args = append(args, "--embed-model", c.settings.EmbedModel)
	}
	args = append(args, level...)
	if o.noRecurse {
		args = append(args, "--no-recurse")
	}
	if o.prune {
		args = append(args, "--prune")
	}
	if o.previous {
		args = append(args, "--previous-vectors")
	}
	return tool{name: "embed", cmd: cmd, args: args, env: ix.gufiEnv(extra, true)}, "", nil
}

// earlyEmbedder is a sync's embedder started while its documents and text
// phases run, so the process's start and the loading of ONNX Runtime are
// off the job's path: it waits on its input for go before reading the
// index.
type earlyEmbedder struct {
	t    tool
	r    *running
	used bool
	c    *jobCtx
}

// startMeaningEarly starts o's embedder ahead of its phase; nil when the
// phase will be skipped or the start failed, and the phase then starts it
// as it would have.
func (c *jobCtx) startMeaningEarly(o meaningScope) *earlyEmbedder {
	t, skip, err := c.meaningTool(o)
	if skip != "" || err != nil {
		return nil
	}
	t.args = append(t.args, "--wait-for-go")
	r, err := c.startTool(t, true)
	if err != nil {
		return nil
	}
	return &earlyEmbedder{t: t, r: r, c: c}
}

// release ends an embedder never told to go: its input closes, so it exits
// having read nothing.
func (e *earlyEmbedder) release() {
	if e == nil || e.used {
		return
	}
	e.used = true
	e.r.stdin.Close()
	exited := make(chan struct{})
	go func() {
		e.r.cmd.Wait()
		close(exited)
	}()
	select {
	case <-exited:
	case <-time.After(e.c.killGrace()):
		killGroup(e.r.cmd, true)
		<-exited
	}
}

// killGrace is the time a program of the job has between TERM (or its
// input closed) and KILL: less where the Studio's stop cut the job off
// (stopKillGrace).
func (c *jobCtx) killGrace() time.Duration {
	if c.ix.App != nil && c.ix.App.Stopping() {
		return stopKillGrace
	}
	return 5 * time.Second
}

// meaning is the embedder over an index tree, early's when it was started
// ahead.
func (c *jobCtx) meaning(o meaningScope, early *earlyEmbedder) error {
	defer early.release()
	ix := c.ix
	ph := c.phase("meaning")
	t, skip, err := c.meaningTool(o)
	if skip != "" {
		// The text phase kept vectors for a phase that now does not run:
		// none of them may stay beside the new passages' words.
		if o.previous {
			if err := dropVectorTables(o.index, o.noRecurse); err != nil {
				return err
			}
		}
		ph.skip(skip)
		return nil
	}
	if err := ph.start(0); err != nil {
		return err
	}
	if err != nil {
		return err
	}
	var out []string
	var r *running
	if early != nil {
		if c.aborted() {
			return ErrCancelled
		}
		early.used = true
		io.WriteString(early.r.stdin, "go\n")
		early.r.stdin.Close()
		r = early.r
		out, err = c.waitTool(ph.progressFn(), early.t, early.r)
	} else {
		out, r, err = c.runToolR(ph, t)
	}
	// Stopped for the memory limit (memlimit.Govern): again with half the
	// workers, the passages embedded so far kept in the cache.
	// With one worker, a stop while the rest of the Studio or of the
	// computer held the memory is waited out, longer each time; only a pass
	// that alone takes the Studio over its limit fails.
	for jobs, waits := c.threads, 0; err != nil && !c.aborted(); {
		stop, stopped := r.memStopped()
		if !stopped {
			break
		}
		// As for reading the documents: only a stop for the pass's own
		// size halves its workers, or at one worker fails it.
		own := !stop.Passing() && stop.Total-min(stop.RSS, stop.Total) < stop.Limit/2
		if jobs > 1 && own {
			jobs = max(1, jobs/2)
			c.log(fmt.Sprintf("memory limit: search by meaning held more than its share of %s; embedding with %d workers", memlimit.Describe(), jobs))
		} else {
			if own {
				return fmt.Errorf("search by meaning needed more memory than the Studio's limit, %s (STUDIO_MEMORY_LIMIT)", memlimit.Describe())
			}
			waits++
			if err := c.waitForMemory(stop, waits, "embedding", ph.say); err != nil {
				return err
			}
		}
		t.args = withFlag(t.args, "--jobs", strconv.Itoa(jobs))
		out, r, err = c.runToolR(ph, t)
	}
	if err != nil {
		return err
	}
	note, embedded := meaningNote(strings.Join(out, "\n"))
	ph.finish(note)
	if o.prune || embedded > 0 {
		d := 10 * time.Minute
		if c.kind() == "build" || o.prune {
			d = 5 * time.Second
		}
		ix.Hooks.ScheduleMapRebuild(d)
	}
	return nil
}

// meaningNote is the meaning phase's note from the embedder's output: its
// passages and how many got a new vector, and of those it had to embed,
// how many did not and why.
func meaningNote(out string) (note string, embedded int) {
	m := chunkedRe.FindStringSubmatch(out)
	if m == nil {
		return "", 0
	}
	a, _ := strconv.Atoi(m[1])
	if e := embeddedRe.FindStringSubmatch(out); e != nil {
		embedded, _ = strconv.Atoi(e[1])
	}
	note = fmt.Sprintf("%s passages, %s new", enUS(a), enUS(embedded))
	if n := notEmbeddedRe.FindStringSubmatch(out); n != nil {
		k, _ := strconv.Atoi(n[1])
		note += fmt.Sprintf("; %s not embedded: %s", enUS(k), n[2])
	}
	return note, embedded
}

// swapIn puts a built tree at dest, the old one out of the way first.
func swapIn(built, dest string) error { return swapInUnder(built, dest, 0o755) }

// swapInUnder is swapIn, the folders above dest that are not there made
// with mode made.
func swapInUnder(built, dest string, made fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), made); err != nil {
		return err
	}
	old := fmt.Sprintf("%s.old-%d-%d", dest, os.Getpid(), time.Now().UnixMilli())
	openDir(dest)
	moved := os.Rename(dest, old) == nil
	if err := os.Rename(built, dest); err != nil {
		return err
	}
	if moved {
		return rmTree(old)
	}
	return nil
}

// ---- one folder, and the files at the top ----

func (c *jobCtx) setCurrent(s string) {
	c.with(func(j *IndexJob) {
		if j.Progress != nil {
			j.Progress.Current = &s
		}
	})
}

func (c *jobCtx) searchable() {
	c.with(func(j *IndexJob) { s := isoNow(); j.SearchableAt = &s })
}

func (c *jobCtx) indexSubtree(cleaned string) error {
	ix := c.ix
	src := filepath.Join(ix.P.KBRoot, cleaned)
	if st, err := reach.Stat(ix.P.KBRoot, src); err != nil || !st.IsDir() {
		return fmt.Errorf("not a directory: %s", cleaned)
	}
	c.setCurrent(cleaned)
	staging := c.stagingAt(ix.P.GufiIndex, fmt.Sprintf("inc-%d-%d", c.rec.pub.ID, randomInt(1_000_000)))
	defer c.dropStaging(staging)
	ahead := c.startDocuments(scope{subdir: cleaned})
	defer ahead.stop()
	built, err := c.names(src, staging, false)
	if err != nil {
		return err
	}
	previous := filepath.Join(ix.P.GufiIndex, cleaned)
	clones := c.startClones(built, previous, false)
	defer clones.discard()
	ms := meaningScope{index: built}
	ms.previous = c.meaningRuns(ms)
	early := c.startMeaningEarly(ms)
	defer early.release()
	if err := c.documents(scope{subdir: cleaned}, ahead); err != nil {
		return err
	}
	if err := c.text(textScope{kbRoot: src, index: built, cache: filepath.Join(ix.P.ExtractCache, cleaned), previous: previous, keepVectors: ms.previous, ahead: clones}); err != nil {
		return err
	}
	if err := c.meaning(ms, early); err != nil {
		return err
	}
	if err := c.placing(func() error {
		if _, err := c.mirrorTo(cleaned, built, false, true); err != nil {
			return err
		}
		c.closeOld(filepath.Join(ix.P.GufiIndex, cleaned))
		return swapInUnder(built, filepath.Join(ix.P.GufiIndex, cleaned), c.made())
	}); err != nil {
		return err
	}
	c.placedDenied(cleaned, false)
	c.searchable()
	ix.afterChange(cleaned)
	return nil
}

func (c *jobCtx) indexRootFiles() error { return c.indexAlone("") }

// indexAlone indexes a folder's own files again, "" for the top: its db.db
// alone, swapped in when built; the folders in it keep their indexes.
func (c *jobCtx) indexAlone(rel string) error {
	ix := c.ix
	src := filepath.Join(ix.P.KBRoot, rel)
	if rel == "" {
		c.setCurrent("(files at the top)")
	} else {
		if st, err := reach.Stat(ix.P.KBRoot, src); err != nil || !st.IsDir() {
			return fmt.Errorf("not a directory: %s", rel)
		}
		c.setCurrent(rel)
	}
	staging := c.stagingAt(ix.P.GufiIndex, fmt.Sprintf("inc-alone-%d-%d", c.rec.pub.ID, randomInt(1_000_000)))
	defer c.dropStaging(staging)
	ahead := c.startDocuments(scope{subdir: rel, noRecurse: true})
	defer ahead.stop()
	built, err := c.names(src, staging, true)
	if err != nil {
		return err
	}
	previous := filepath.Join(ix.P.GufiIndex, rel)
	var clones *clonesAhead
	if c.whole {
		previous = ""
	} else {
		// A write a stop left in the middle of the folder's database is
		// finished first, so that what it keeps is copied whole; where it
		// cannot be, the copy is refused and the folder read again.
		settleJournal(filepath.Join(previous, "db.db"))
		clones = c.startClones(built, previous, true)
	}
	defer clones.discard()
	ms := meaningScope{index: built, noRecurse: true}
	ms.previous = !c.whole && c.meaningRuns(ms)
	early := c.startMeaningEarly(ms)
	defer early.release()
	if err := c.documents(scope{subdir: rel, noRecurse: true}, ahead); err != nil {
		return err
	}
	if err := c.text(textScope{kbRoot: src, index: built, cache: filepath.Join(ix.P.ExtractCache, rel), noRecurse: true, previous: previous, keepVectors: ms.previous, ahead: clones}); err != nil {
		return err
	}
	if err := c.meaning(ms, early); err != nil {
		return err
	}
	// placed: the database is in place, but the write a stop left in the
	// one it replaced could not be finished (placeDatabase); the folder is
	// searchable, and the error says it is read again.
	var placed error
	if err := c.placing(func() error {
		var err error
		placed, err = c.placeAlone(rel, built)
		return err
	}); err != nil {
		return err
	}
	c.placedDenied(rel, true)
	c.searchable()
	ix.afterChange(rel)
	return placed
}

// made is the mode of an index folder this job makes where none was: with
// the source's permissions, closed until a pass gives it its folder's.
func (c *jobCtx) made() fs.FileMode {
	if c.mirror != nil {
		return 0o700
	}
	return 0o755
}

// placeAlone puts the database built of the folder rel alone in the index.
// placed is placeDatabase's error where the database went in all the same;
// err is a failure, with nothing placed or the folder not opened.
func (c *jobCtx) placeAlone(rel, built string) (placed, err error) {
	dest := filepath.Join(c.ix.P.GufiIndex, rel)
	if err := os.MkdirAll(dest, c.made()); err != nil {
		return nil, err
	}
	// The folder first, so one made narrower is closed before its new
	// database is in it.
	held, err := c.mirrorTo(rel, dest, true, false)
	if err != nil {
		return nil, err
	}
	if _, err := c.mirrorTo(rel, built, true, true); err != nil {
		return nil, err
	}
	placed = placeDatabase(filepath.Join(built, "db.db"), filepath.Join(dest, "db.db"))
	if placed != nil && exists(filepath.Join(built, "db.db")) {
		return nil, placed
	}
	if held && !c.ix.accessFailed() {
		// Its source lets in more than it does: it opens once the folders in
		// it have their own permissions.
		_, err = c.mirrorTo(rel, dest, false, false)
	}
	return placed, err
}

// cleanRel is a path below the main folder, its slashes trimmed; an error
// for one that escapes it.
func (ix *Indexer) cleanRel(rel string) (string, error) {
	cleaned := strings.Trim(rel, "/")
	src := filepath.Join(ix.P.KBRoot, cleaned)
	abs, _ := filepath.Abs(src)
	if !strings.HasPrefix(abs, ix.P.KBRoot+string(filepath.Separator)) {
		return "", errors.New("path escapes the knowledge base")
	}
	return cleaned, nil
}

// folderJob indexes the main folder's top folder top again, or the files at
// its top (""), as a write's follow does; one whose folder is held when it
// runs does nothing (holdOnFollow).
func (ix *Indexer) folderJob(top string) (*jobRec, error) {
	if top == "" {
		return ix.enqueue("folder", "", "Updating the files at the top", func(c *jobCtx) error {
			if ix.holdOnFollow("") {
				return nil
			}
			return c.indexRootFiles()
		}, "folder:")
	}
	return ix.enqueue("folder", top, "Updating "+top, func(c *jobCtx) error {
		cl, err := ix.cleanRel(top)
		if err != nil {
			return err
		}
		if ix.holdOnFollow(cl) {
			return nil
		}
		return c.indexSubtree(cl)
	}, "folder:"+top)
}

// IndexDir is incrementalIndexDir: the subtree rel, waited on.
func (ix *Indexer) IndexDir(ctx context.Context, rel string) (int64, error) {
	cleaned, err := ix.cleanRel(rel)
	if err != nil {
		return 0, err
	}
	if cleaned == "" {
		return 0, errors.New("use a full rebuild for the root")
	}
	rec, err := ix.enqueue("folder", cleaned, "Updating "+cleaned, func(c *jobCtx) error {
		if ix.holdOnFollow(cleaned) {
			return nil
		}
		return c.indexSubtree(cleaned)
	}, "folder:"+cleaned)
	if err != nil {
		return 0, err
	}
	return rec.wait(ctx)
}

// IndexFolderAlone indexes again the own files of the folder rel ("" for
// the top), the folders in it keeping their indexes, waited on: what the
// reading of a scanned document's remaining pages asks after a batch.
func (ix *Indexer) IndexFolderAlone(ctx context.Context, rel string) (int64, error) {
	cleaned, err := ix.cleanRel(rel)
	if err != nil {
		return 0, err
	}
	label := "Updating " + cleaned
	if cleaned == "" {
		label = "Updating the files at the top"
	}
	rec, err := ix.enqueue("folder", cleaned, label, func(c *jobCtx) error {
		if ix.holdOnFollow(cleaned) {
			return nil
		}
		return c.indexAlone(cleaned)
	}, "alone:"+cleaned)
	if err != nil {
		return 0, err
	}
	return rec.wait(ctx)
}

// IndexRootDb is indexRootDb, waited on.
func (ix *Indexer) IndexRootDb(ctx context.Context) (int64, error) {
	rec, err := ix.folderJob("")
	if err != nil {
		return 0, err
	}
	return rec.wait(ctx)
}

// ReindexForFile is reindexForFile: the file's top-level subtree, or the
// root db for a file directly under the root.
func (ix *Indexer) ReindexForFile(ctx context.Context, rel string) (int64, error) {
	cleaned := strings.Trim(rel, "/")
	if strings.Contains(cleaned, "/") {
		return ix.IndexDir(ctx, strings.Split(cleaned, "/")[0])
	}
	return ix.IndexRootDb(ctx)
}

// ReindexForDir is reindexForDir.
func (ix *Indexer) ReindexForDir(ctx context.Context, rel string) (int64, error) {
	cleaned := strings.Trim(rel, "/")
	if cleaned != "" {
		return ix.IndexDir(ctx, strings.Split(cleaned, "/")[0])
	}
	return ix.IndexRootDb(ctx)
}

// Enqueue is startIndexJob(rel): the folder covering rel, returned at once.
func (ix *Indexer) Enqueue(rel string) (IndexJob, error) {
	cleaned := strings.Trim(rel, "/")
	rec, err := ix.folderJob(strings.Split(cleaned, "/")[0])
	if err != nil {
		return IndexJob{}, err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return rec.pub.clone(), nil
}

// OwnWork is a job of a caller's own (a library built from another
// folder): it runs at once, beside the main folder's queue.
type OwnWork func(job *OwnJob) (int64, error)

// OwnJob is the job OwnWork runs as; Set changes it under the lock.
type OwnJob struct {
	ix  *Indexer
	pub *IndexJob
}

// Set runs fn on the job under the indexer's lock.
func (o *OwnJob) Set(fn func(j *IndexJob)) {
	o.ix.mu.Lock()
	fn(o.pub)
	o.ix.mu.Unlock()
}

// StartOwnJob is startIndexJob(rel, work).
func (ix *Indexer) StartOwnJob(rel string, work OwnWork) (IndexJob, error) {
	if err := ix.requireIndexWork(); err != nil {
		return IndexJob{}, err
	}
	ix.mu.Lock()
	ix.seq++
	now := isoNow()
	job := &IndexJob{ID: ix.seq, Kind: "folder", Dir: rel, Label: "Indexing " + rel, State: "running", StartedAt: now, RunningAt: &now,
		Threads: ix.Settings.Threads("kb"), Phases: []*Phase{}, Warnings: []string{}}
	rec := &jobRec{pub: job, done: make(chan struct{}), ctx: context.Background(), cancel: func() {}}
	ix.recs[job.ID] = rec
	ix.order = append(ix.order, job.ID)
	snap := job.clone()
	ix.mu.Unlock()
	t0 := time.Now()
	go func() {
		var ms int64
		err := safeErr(func() (err error) { ms, err = work(&OwnJob{ix: ix, pub: job}); return err })
		ix.mu.Lock()
		if err != nil {
			e := truncRunes(err.Error(), 400)
			job.Error, job.State = &e, "error"
		} else {
			job.MS, job.State = &ms, "done"
		}
		f := isoNow()
		job.FinishedAt = &f
		if job.MS == nil {
			d := time.Since(t0).Milliseconds()
			job.MS = &d
		}
		ix.mu.Unlock()
	}()
	return snap, nil
}

// ---- the whole folder ----

func (ix *Indexer) stashDir(root string) string { return config.StashOf(ix.P.Stash, root) }

func moveTree(from, to string) (bool, error) {
	if _, err := os.Lstat(from); err != nil {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, err
	}
	if err := rmTree(to); err != nil {
		return false, err
	}
	openDir(from)
	if err := os.Rename(from, to); err != nil {
		if !isCrossDevice(err) {
			return false, err
		}
		if err := os.CopyFS(to, os.DirFS(from)); err != nil {
			return false, err
		}
		if err := rmTree(from); err != nil {
			return false, err
		}
	}
	return true, nil
}

func isCrossDevice(err error) bool {
	var le *os.LinkError
	return errors.As(err, &le) && strings.Contains(le.Err.Error(), "cross-device")
}

func sameFolder(a, b string) bool { return config.SameFolder(a, b) }

// ReconcileFolder is reconcileFolder: the index of the folder used before
// put aside, and one put aside for this folder brought back. One at a time.
func (ix *Indexer) ReconcileFolder(log func(string)) error {
	ix.reconcileMu.Lock()
	defer ix.reconcileMu.Unlock()
	if log == nil {
		log = ix.Log.Write
	}
	p := ix.P
	// Which tree is in use is config.ResolveIndex's to say. Not known,
	// nothing is moved; with the folders' permissions, the tree in use is
	// never moved or removed here, and only what goes with it is.
	switch ix.inUse.State {
	case config.IndexNotKnown:
		return nil
	case config.IndexOn:
		return ix.reconcileProtected(log)
	}
	// A mark that cannot be read moves and writes nothing: the index in
	// place may be another folder's (unread.go).
	was, err := ix.readMark()
	if err != nil {
		return err
	}
	if was != "" && sameFolder(was, p.KBRoot) {
		if was != p.KBRoot {
			return os.WriteFile(p.RootMark, []byte(p.KBRoot+"\n"), 0o644)
		}
		return nil
	}
	if was != "" {
		to := ix.stashDir(was)
		if err := os.MkdirAll(to, posixaccess.OwnDir(0o755)); err != nil {
			return err
		}
		any := false
		for _, m := range [][2]string{
			{filepath.Join(p.IndexDir, "gufi", filepath.Base(was)), filepath.Join(to, "gufi")},
			{p.ExtractCache, filepath.Join(to, "extract")},
			{p.EmbedCache, filepath.Join(to, "embed-cache.db")},
			{p.SweepState, filepath.Join(to, "sweep-state.json")},
			{CtimePath(p.SweepState), filepath.Join(to, "sweep-state-ctime.json")},
			{InoPath(p.SweepState), filepath.Join(to, "sweep-state-ino.json")},
			{p.DepthState, filepath.Join(to, "index-depth.json")},
			{ix.buildMarkFile(), filepath.Join(to, "index-build.json")},
			{filepath.Join(p.IndexBase, config.IndexSealName), filepath.Join(to, config.IndexSealName)},
		} {
			moved, err := moveTree(m[0], m[1])
			if err != nil {
				return err
			}
			any = any || moved
		}
		if err := os.WriteFile(filepath.Join(to, "root"), []byte(was+"\n"), posixaccess.OwnFile(0o644)); err != nil {
			return err
		}
		if any {
			log(fmt.Sprintf("folder: put the index of %s aside in %s", was, to))
		}
		os.RemoveAll(kb.Roots{IndexBase: p.IndexBase}.Renderings(""))
		os.RemoveAll(p.SemanticMapDir)
		entries, _ := os.ReadDir(p.Stash)
		type dated struct {
			d string
			t int64
		}
		var ds []dated
		for _, e := range entries {
			d := filepath.Join(p.Stash, e.Name())
			var t int64
			if st, err := os.Stat(d); err == nil {
				t = st.ModTime().UnixNano()
			}
			ds = append(ds, dated{d, t})
		}
		sort.SliceStable(ds, func(i, j int) bool { return ds[i].t > ds[j].t })
		for i, d := range ds {
			if i >= 3 {
				rmTree(d.d)
			}
		}
		if err := rmTree(p.GufiIndex); err != nil {
			return err
		}
	}
	mine := ix.stashDir(p.KBRoot)
	if exists(filepath.Join(mine, "root")) && !exists(filepath.Join(p.GufiIndex, "db.db")) {
		for _, m := range [][2]string{
			{filepath.Join(mine, "gufi"), p.GufiIndex},
			{filepath.Join(mine, "extract"), p.ExtractCache},
			{filepath.Join(mine, "embed-cache.db"), p.EmbedCache},
			{filepath.Join(mine, "sweep-state.json"), p.SweepState},
			{filepath.Join(mine, "sweep-state-ctime.json"), CtimePath(p.SweepState)},
			{filepath.Join(mine, "sweep-state-ino.json"), InoPath(p.SweepState)},
			{filepath.Join(mine, "index-depth.json"), p.DepthState},
			{filepath.Join(mine, "index-build.json"), ix.buildMarkFile()},
			{filepath.Join(mine, config.IndexSealName), filepath.Join(p.IndexBase, config.IndexSealName)},
		} {
			if _, err := moveTree(m[0], m[1]); err != nil {
				return err
			}
		}
		rmTree(mine)
		if ix.inUse.Chosen {
			// Closed while another folder's index followed its folders'
			// permissions (removeLeftover): as GUFI makes it again.
			if st, err := os.Stat(p.KBRoot); err == nil && exists(p.GufiIndex) {
				os.Chmod(p.GufiIndex, st.Mode().Perm())
			}
		}
		log(fmt.Sprintf("folder: brought back the earlier index of %s; the next build updates it", p.KBRoot))
	}
	if err := os.MkdirAll(p.IndexDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p.RootMark, []byte(p.KBRoot+"\n"), 0o644); err != nil {
		return err
	}
	if p.OldRootMark != p.RootMark {
		os.Remove(p.OldRootMark)
	}
	return nil
}

// reconcileProtected is ReconcileFolder where the tree in use is the one
// built with the folders' permissions, at a place of its own: the folder
// used before has its plain tree and caches put aside, this folder's
// caches put aside come back, and a plain tree put aside for it is removed,
// closed first, since its text was not chosen by the folders' permissions.
func (ix *Indexer) reconcileProtected(log func(string)) error {
	p := ix.P
	was, err := ix.readMark()
	if err != nil {
		return err
	}
	if was != "" && !sameFolder(was, p.KBRoot) {
		to := ix.stashDir(was)
		if err := os.MkdirAll(to, posixaccess.OwnDir(0o755)); err != nil {
			return err
		}
		for _, m := range ix.stashed(was, to) {
			if m[0] == p.GufiIndex {
				continue
			}
			if _, err := moveTree(m[0], m[1]); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(to, "root"), []byte(was+"\n"), posixaccess.OwnFile(0o644)); err != nil {
			return err
		}
		log(fmt.Sprintf("folder: put the index of %s aside in %s", was, to))
		os.RemoveAll(kb.Roots{IndexBase: p.IndexBase}.Renderings(""))
		os.RemoveAll(p.SemanticMapDir)
	}
	mine := ix.stashDir(p.KBRoot)
	if exists(filepath.Join(mine, "root")) {
		for _, m := range ix.stashed(p.KBRoot, mine) {
			if m[1] == filepath.Join(mine, "gufi") {
				ix.removeTree(m[1], "a plain index put aside")
				continue
			}
			if _, err := moveTree(m[1], m[0]); err != nil {
				return err
			}
		}
		rmTree(mine)
		log(fmt.Sprintf("folder: brought back what goes with the index of %s", p.KBRoot))
	}
	if err := os.MkdirAll(p.IndexDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(p.RootMark, []byte(p.KBRoot+"\n"), 0o644)
}

// stashed is what ReconcileFolder puts aside for root in to, each with
// where it is in use.
func (ix *Indexer) stashed(root, to string) [][2]string {
	p := ix.P
	return [][2]string{
		{filepath.Join(p.IndexDir, "gufi", filepath.Base(root)), filepath.Join(to, "gufi")},
		{p.ExtractCache, filepath.Join(to, "extract")},
		{p.EmbedCache, filepath.Join(to, "embed-cache.db")},
		{p.SweepState, filepath.Join(to, "sweep-state.json")},
		{CtimePath(p.SweepState), filepath.Join(to, "sweep-state-ctime.json")},
		{InoPath(p.SweepState), filepath.Join(to, "sweep-state-ino.json")},
		{p.DepthState, filepath.Join(to, "index-depth.json")},
		{ix.buildMarkFile(), filepath.Join(to, "index-build.json")},
		{filepath.Join(p.IndexBase, config.IndexSealName), filepath.Join(to, config.IndexSealName)},
	}
}

// EarlierIndexOf is earlierIndexOf: an index of root from before, put
// aside when another folder was in use; nil for none.
func (ix *Indexer) EarlierIndexOf(root string) map[string]any {
	d := ix.stashDir(root)
	if !exists(filepath.Join(d, "root")) {
		return nil
	}
	var builtAt any = nil
	if st, err := os.Stat(filepath.Join(d, "gufi", "db.db")); err == nil {
		builtAt = isoAt(st.ModTime())
	}
	return map[string]any{"builtAt": builtAt}
}

// verifyTree checks that GUFI reads a tree it just wrote.
func (ix *Indexer) verifyTree(ctx context.Context, tree string) error {
	if !config.HasTool(ix.P.GufiBin, "gufi_query") || ix.App == nil || ix.App.Gufi == nil {
		return nil
	}
	threads := min(max(CPUCount(), 1), 16)
	res, err := ix.App.Gufi.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Args: []string{"-n", strconv.Itoa(threads), "-d", gufi.Delim, "-a", "1",
		"-I", "CREATE TABLE t (d INT64);", "-K", "CREATE TABLE agg (d INT64);",
		"-E", "INSERT INTO t SELECT count(*) FROM vrsummary;", "-J", "INSERT INTO agg SELECT sum(d) FROM t;",
		"-G", "SELECT sum(d) FROM agg;", tree}})
	if err != nil {
		return err
	}
	rows := gufi.ParseRows(string(res.Stdout), 1)
	n := 0.0
	if len(rows) > 0 {
		n, err = strconv.ParseFloat(strings.TrimSpace(rows[0][0]), 64)
	}
	if len(rows) == 0 || err != nil || n < 1 {
		return fmt.Errorf("GUFI could not read the index it wrote at %s", tree)
	}
	return nil
}

func (c *jobCtx) buildWholeFolder() error { return c.buildAt(c.ix.P.GufiIndex, nil) }

// buildAt builds the whole main folder's index at dest: where it is, or
// the place an administrator gives it. placed, when set, is called with the
// tree whole and in place, before the next sync is told what it covers.
func (c *jobCtx) buildAt(dest string, placed func() error) error {
	ix := c.ix
	if err := ix.ReconcileFolder(c.log); err != nil {
		return err
	}
	if ix.library == "" {
		// Built of the folder as it is: an empty one makes an empty index,
		// which is no folder found empty (FolderEmpty).
		ix.mu.Lock()
		ix.folderEmpty, ix.folderOther, ix.heldFolders = false, false, nil
		ix.mu.Unlock()
	}
	snapshot, snapScan := ix.sweepSnapshot()
	live := exists(filepath.Join(dest, "db.db"))
	// An index that takes its source's permissions is put in place once it
	// has them, so its names do not answer before.
	early := !live && c.mirror == nil && !c.apart
	if c.wholeMain && !c.apart && ix.library == "" {
		c.mark = ix.beginBuildMark(early)
		// Built in place, its folders answer before its words and vectors
		// are written: no sync state may say they are synced till then.
		// Any other is swapped in whole, and its sync state with it.
		if early && c.mark != nil {
			if err := ix.clearSyncStateForBuild(); err != nil {
				return err
			}
		}
	}
	c.with(func(j *IndexJob) {
		// One the start began again is the build it was.
		if live && (c.mark == nil || !c.mark.m.First) {
			j.Label = "Updating the index"
		} else {
			j.Label = "Building the index"
		}
	})
	staging := c.stagingAt(dest, fmt.Sprintf("gufi.staging-%d", c.rec.pub.ID))
	defer c.dropStaging(staging)
	built, err := c.names(ix.P.KBRoot, staging, false)
	if err != nil {
		return err
	}
	if err := ix.verifyTree(c.ctx, built); err != nil {
		if inside := ix.inLibrary(c.denied); slices.Contains(inside, "") {
			// The library's own folder: the index stays as it was.
			was, more := ix.deniedNow()
			ix.setDenied(append(was, inside...), more)
		}
		return err
	}
	target := built
	if early {
		if err := swapIn(built, dest); err != nil {
			return err
		}
		c.placedDenied("", false)
		target = dest
		c.searchable()
		c.log("names are searchable")
	}
	if err := c.documents(scope{}, nil); err != nil {
		return err
	}
	if err := c.text(textScope{kbRoot: ix.P.KBRoot, index: target, cache: ix.P.ExtractCache}); err != nil {
		return err
	}
	if err := MarkTextClean(target); err != nil {
		return err
	}
	if early {
		ix.Hooks.InvalidateContext()
	}
	if err := c.meaning(meaningScope{index: target, prune: true}, nil); err != nil {
		return err
	}
	// The number the tree's mark and the seal of its sync state carry
	// (config.IndexSeal): never one an earlier copy of it had.
	var gen int64
	if c.mirror != nil {
		was, _ := config.ReadIndexMark(dest)
		gen = config.NextGen(was.Gen)
	}
	if c.apart {
		// Its sync state is its own, put in place by the start that puts
		// it in use (Indexer.settleNextSync); the one in use keeps its own.
		w := sweepWrite(snapshot, Ctimes{}, snapScan, nil).with(depthWrite(DepthRecordOf(c.settings, ix.P.IndexBase).With(ix.SkipDirs(), ix.SkipTypes())))
		if err := ix.saveNextSync(dest, gen, w); err != nil {
			return err
		}
	}
	if err := c.placing(func() error {
		if !early {
			if _, err := c.mirrorTo("", built, false, true); err != nil {
				return err
			}
			if c.mirror != nil {
				// What config.ResolveIndex asks of a tree before it is
				// used as one with its folders' permissions.
				if err := config.WriteIndexMark(built, dest, ix.P.KBRoot, gen); err != nil {
					return err
				}
			}
			if c.apart {
				// Opened by the start that puts it in use.
				if err := os.Chmod(built, 0o700); err != nil {
					return err
				}
			}
			c.closeOld(dest)
			if err := swapIn(built, dest); err != nil {
				return err
			}
			if c.mirror != nil {
				// Written whole by the Studio: noted, so the start that puts
				// it in use need not look in every database.
				ix.noteBuilt(dest)
			}
			c.placedDenied("", false)
			c.searchable()
		}
		if placed != nil {
			return placed()
		}
		return nil
	}); err != nil {
		return err
	}
	ix.afterChange("")
	if c.apart {
		return nil
	}
	w := sweepWrite(snapshot, LoadCtimes(ix.P.SweepState), snapScan, nil).with(depthWrite(DepthRecordOf(c.settings, ix.P.IndexBase).With(ix.SkipDirs(), ix.SkipTypes())))
	if c.mirror != nil && ix.library == "" {
		// Sealed at gen, which the tree's mark carries already.
		return ix.sealedWrite(ix.P.IndexBase, dest, gen, w)
	}
	return w.writePlain(ix.P.SweepState, ix.P.DepthState)
}

// StartBuild is startBuild: the whole main folder, as one job; a second
// request while one is queued or running gets that one.
func (ix *Indexer) StartBuild() (IndexJob, error) {
	ix.mu.Lock()
	for _, r := range append([]*jobRec{ix.current}, ix.queue...) {
		if r != nil && r.pub.Kind == "build" {
			c := r.pub.clone()
			ix.mu.Unlock()
			return c, nil
		}
	}
	ix.mu.Unlock()
	rec, err := ix.enqueue("build", "", "Building the index", func(c *jobCtx) error {
		c.wholeMain = true
		// A panic is the build's failure here too, so its record says so.
		err := safeErr(c.buildWholeFolder)
		if err == nil {
			// Its sync state is written: the tree is whole.
			if c.mark != nil {
				c.mark.whole()
			} else {
				ix.setBuildMark(markWhole)
			}
		}
		c.mark.end(err)
		return err
	}, "build")
	if err != nil {
		return IndexJob{}, err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return rec.pub.clone(), nil
}

// CurrentBuild is currentBuild: the running or queued whole-folder build.
func (ix *Indexer) CurrentBuild() *IndexJob {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, r := range append([]*jobRec{ix.current}, ix.queue...) {
		if r != nil && r.pub.Kind == "build" {
			c := r.pub.clone()
			return &c
		}
	}
	return nil
}

// StartDelete is startDelete: the main folder's index and its caches
// deleted, never its files, after everything running is stopped.
func (ix *Indexer) StartDelete() (IndexJob, error) {
	ix.CancelAll()
	rec, err := ix.enqueue("delete", "", "Deleting the index", func(c *jobCtx) error {
		p := ix.P
		for _, d := range []string{p.GufiIndex, p.ExtractCache, p.EmbedCache, p.SweepState, CtimePath(p.SweepState), InoPath(p.SweepState), p.DepthState, ix.buildMarkFile(), p.RootMark, p.SemanticMapDir, kb.Roots{IndexBase: p.IndexBase}.Renderings("")} {
			if err := rmTree(d); err != nil {
				return err
			}
		}
		c.log(fmt.Sprintf("deleted the index of %s (the folder's files are untouched)", p.KBRoot))
		ix.mu.Lock()
		ix.status.LastChanges = []string{}
		ix.mu.Unlock()
		ix.afterChange("")
		return nil
	}, "")
	if err != nil {
		return IndexJob{}, err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return rec.pub.clone(), nil
}

// StartOtherJob is startOtherJob: work that is not an index pass, in turn
// with the rest.
// KindExtdb is the job that writes the main library's external databases
// in GUFI's common schema (docs/EXTDB-PREVIEW.md).
const KindExtdb = "extdb"

// RunOtherJob runs work as a job of the folder's index, in turn with its
// other jobs, so no sync swaps a folder of its tree while work runs, and
// waits for it: its error, ErrCancelled, or ctx's. When ctx ends first, the
// job is stopped and waited for, so nothing of it is left running.
func (ix *Indexer) RunOtherJob(ctx context.Context, kind, label string, work func(log func(string)) error) error {
	rec, err := ix.enqueue(kind, "", label, func(c *jobCtx) error { return work(c.log) }, "")
	if err != nil {
		return err
	}
	_, err = rec.wait(ctx)
	if ctx.Err() != nil {
		ix.Cancel(rec.pub.ID)
		<-rec.done
	}
	return err
}

func (ix *Indexer) StartOtherJob(kind, label string, work func(log func(string)) error) (IndexJob, error) {
	rec, err := ix.enqueue(kind, "", label, func(c *jobCtx) error { return work(c.log) }, "")
	if err != nil {
		return IndexJob{}, err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return rec.pub.clone(), nil
}
