package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// cutFiles are the library the cut jobs build: folders a few deep, and
// texts long enough to have passages.
var cutFiles = map[string]string{
	"README.md":            "# top\nthe quokkafish lives here\n",
	"alpha/p0.txt":         paperOn("bilby"),
	"alpha/p1.txt":         paperOn("bandicoot"),
	"beta/note.md":         "notes in beta about a wombatfish\n",
	"beta/inner/p2.txt":    paperOn("numbat"),
	"gamma/deep/er/p3.txt": paperOn("quoll"),
}

// cutLater are files added after a whole build, for the syncs and
// rebuilds that are cut off.
var cutLater = map[string]string{
	"alpha/late.txt": paperOn("dunnart"),
	"delta/late.txt": paperOn("potoroo"),
}

var (
	cutCacheOnce sync.Once
	cutCache     string
)

// cutEmbedCache is an embedding cache that holds a vector for every
// passage of cutFiles and cutLater, as the fixtures' model embeds none.
func cutEmbedCache(t *testing.T) string {
	t.Helper()
	cutCacheOnce.Do(func() {
		f, _ := embedderFixture(t)
		for _, m := range []map[string]string{cutFiles, cutLater} {
			for rel, text := range m {
				write(t, filepath.Join(f.kb, rel), text)
			}
		}
		if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
			t.Fatalf("reference build: %s", j.State)
		}
		fillCache(t, f)
		dir, err := os.MkdirTemp("", "cut-cache-")
		if err != nil {
			t.Fatal(err)
		}
		cutCache = filepath.Join(dir, "embed-cache.db")
		copyTestFile(t, f.ix.P.EmbedCache, cutCache)
	})
	if cutCache == "" {
		t.Fatal("no embedding cache")
	}
	return cutCache
}

func copyTestFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// cutFixture is a library of cutFiles at depth meaning-documents, its
// embedding cache filled.
func cutFixture(t *testing.T) *fixture {
	t.Helper()
	cache := cutEmbedCache(t)
	f, _ := embedderFixture(t)
	os.Remove(filepath.Join(f.kb, "README.md"))
	for _, d := range []string{"alpha", "beta", "node_modules"} {
		os.RemoveAll(filepath.Join(f.kb, d))
	}
	for rel, text := range cutFiles {
		write(t, filepath.Join(f.kb, rel), text)
	}
	copyTestFile(t, cache, f.ix.P.EmbedCache)
	return f
}

// treeContents is each folder of the index in use, with its entries,
// the files its words hold, its passages and its vectors.
func treeContents(t *testing.T, f *fixture) string {
	t.Helper()
	var lines []string
	filepath.WalkDir(f.ix.P.GufiIndex, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.Name() != "db.db" {
			return nil
		}
		rel, _ := filepath.Rel(f.ix.P.GufiIndex, filepath.Dir(p))
		n := func(q string) string {
			s := strings.TrimSpace(readOnly(t, p, q))
			if strings.HasPrefix(s, "error: ") {
				return "-"
			}
			return strings.TrimSuffix(strings.TrimPrefix(s, "[]interface {}{"), "}")
		}
		lines = append(lines, fmt.Sprintf("%s: entries %s, words %s, passages %s, vectors %s", rel,
			n("SELECT count(*) FROM entries"), n("SELECT count(DISTINCT fname) FROM words"),
			n("SELECT count(*) FROM gchunks"), n("SELECT count(*) FROM gvec_rowids")))
		return nil
	})
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// startedAsTheServer is the Studio started again on f's folders, as the
// server's start runs it (Indexer.Start), with no sync on a timer: the
// start, then what the start asks for, then one sync, each waited for.
func (f *fixture) startedAsTheServer() *fixture {
	f.t.Helper()
	g := f.startOn("")
	ctx := context.Background()
	g.ix.atStart(ctx)
	g.ix.earlier.Wait()
	g.ix.unreadWaits()
	g.ix.syncing(ctx, g.ix.openAtStart)
	g.settledJobs()
	g.ix.Sweep(ctx, func(string) {})
	g.settledJobs()
	return g
}

// settledJobs waits for every job queued or running to end.
func (f *fixture) settledJobs() {
	f.t.Helper()
	end := time.Now().Add(120 * time.Second)
	for time.Now().Before(end) {
		f.ix.mu.Lock()
		busy := f.ix.current != nil || len(f.ix.queue) > 0 || f.ix.sweeping
		f.ix.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.t.Fatal("the jobs did not end")
}

// cutAt runs job (build or sync) in a Studio of its own on f's folders,
// and cuts it as phase starts, the n-th time it does: by a kill, or by the
// Studio's stop. It says whether the job reached that phase.
func (f *fixture) cutAt(job, phase string, n int, how string) bool {
	f.t.Helper()
	reached := filepath.Join(f.t.TempDir(), "reached")
	cmd := exec.Command(os.Args[0], "-test.run", "^TestCutBuildChild$", "-test.v")
	cmd.Env = append(os.Environ(), "CUT_CHILD="+job, "CUT_PHASE="+phase, "CUT_NTH="+fmt.Sprint(n), "CUT_HOW="+how,
		"CUT_SIGNED="+map[bool]string{true: "1"}[f.a.Cfg.Auth.JWKSURL != ""],
		"CUT_KB="+f.kb, "CUT_BASE="+f.base, "CUT_EMBED="+os.Getenv("STUDIO_EMBED_BIN"), "CUT_REACHED="+reached)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && (!errors.As(err, &ee) || ee.ExitCode() != -1) {
		f.t.Fatalf("the child: %v %s", err, out)
	}
	return exists(reached)
}

// TestCutBuildChild is the Studio cutAt cuts off.
func TestCutBuildChild(t *testing.T) {
	job := os.Getenv("CUT_CHILD")
	if job == "" {
		t.Skip("run by the cut build tests")
	}
	t.Setenv("STUDIO_EMBED_BIN", os.Getenv("CUT_EMBED"))
	jwks := ""
	if os.Getenv("CUT_SIGNED") != "" {
		jwks = signIn
	}
	f := (&fixture{t: t, kb: os.Getenv("CUT_KB"), base: os.Getenv("CUT_BASE")}).startOn(jwks)
	phase, how := os.Getenv("CUT_PHASE"), os.Getenv("CUT_HOW")
	var nth int
	fmt.Sscan(os.Getenv("CUT_NTH"), &nth)
	stop := make(chan struct{})
	var once sync.Once
	seen := 0
	f.ix.phaseStep = func(c *jobCtx, id string) {
		if id != phase {
			return
		}
		if seen++; seen != nth {
			return
		}
		write(t, os.Getenv("CUT_REACHED"), "")
		if how == "kill" {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
		once.Do(func() { close(stop) })
		<-c.ctx.Done()
		if how == "stop, then kill" {
			// The Studio's stop has cut the build, and the server is ended
			// before the build has: a shell's or the system's limit.
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
	}
	go func() {
		<-stop
		<-f.drain()
	}()
	switch job {
	case "build":
		j := f.finished(mustBuild(t, f.ix).ID)
		t.Logf("build %s", j.State)
	case "sync":
		f.ix.Sweep(context.Background(), func(string) {})
		f.settledJobs()
	case "folder":
		// The pass an upload or a saved text asks for (POST /api/index/job).
		j, err := f.ix.Enqueue("alpha")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("folder pass %s", f.finished(j.ID).State)
	case "start":
		f.ix.atStart(context.Background())
		f.ix.earlier.Wait()
		f.settledJobs()
	}
	select {
	case <-stop:
		// The stop ends with the lock let go.
		for f.a.Lock.Held() {
			time.Sleep(5 * time.Millisecond)
		}
	default:
	}
}

// wholeAgain is f's tree as a whole build of the same files makes it.
func wholeAgain(t *testing.T, f *fixture) string {
	t.Helper()
	g := f.startOn("")
	if j := g.finished(mustBuild(t, g.ix).ID); j.State != "done" || phaseStates(j) != allDone {
		t.Fatalf("the whole build: %s %s", j.State, phaseStates(j))
	}
	return treeContents(t, g)
}

type cutCase struct {
	name  string
	setup func(t *testing.T, f *fixture)
	job   string
	phase string
	nth   int
}

func cutCases() []cutCase {
	var cs []cutCase
	for _, ph := range []string{"names", "documents", "text", "meaning"} {
		cs = append(cs, cutCase{name: "first build/" + ph, job: "build", phase: ph, nth: 1})
	}
	built := func(t *testing.T, f *fixture) {
		if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
			t.Fatalf("the first build: %s", j.State)
		}
		for rel, text := range cutLater {
			write(t, filepath.Join(f.kb, rel), text)
		}
		// Each folder changed a second later than the sync state says.
		time.Sleep(1100 * time.Millisecond)
	}
	for _, ph := range []string{"names", "documents", "text", "meaning"} {
		cs = append(cs, cutCase{name: "rebuild/" + ph, setup: built, job: "build", phase: ph, nth: 1})
	}
	for _, ph := range []string{"names", "text", "meaning"} {
		cs = append(cs, cutCase{name: "sync/" + ph, setup: built, job: "sync", phase: ph, nth: 1})
	}
	shallow := func(t *testing.T, f *fixture) {
		if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "text"}); err != nil {
			t.Fatal(err)
		}
		if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
			t.Fatalf("the first build: %s", j.State)
		}
		if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "meaning-documents"}); err != nil {
			t.Fatal(err)
		}
	}
	cs = append(cs, cutCase{name: "depth/meaning", setup: shallow, job: "sync", phase: "meaning", nth: 1})
	return cs
}

// A job cut off, then a start: the index holds what a whole build of the
// same files holds.
func TestACutBuildIsWholeAfterTheNextStart(t *testing.T) {
	for _, c := range cutCases() {
		for _, how := range []string{"kill", "stop"} {
			t.Run(c.name+"/"+how, func(t *testing.T) {
				f := cutFixture(t)
				if c.setup != nil {
					c.setup(t, f)
				}
				if !f.cutAt(c.job, c.phase, c.nth, how) {
					t.Fatalf("the %s never reached %s", c.job, c.phase)
				}
				got := treeContents(t, f.startedAsTheServer())
				want := wholeAgain(t, f)
				if got != want {
					t.Errorf("after the start:\n%s\nwant, as a whole build:\n%s", got, want)
				}
			})
		}
	}
}

// whole is a whole build's tree of cutFiles, as wholeAgain makes it in a
// fixture of its own.
func wholeOfCutFiles(t *testing.T) string {
	t.Helper()
	return wholeAgain(t, cutFixture(t))
}

func (f *fixture) incomplete() bool {
	f.t.Helper()
	v, _ := f.status()["incomplete"].(bool)
	return v
}

func (f *fixture) lastBuildLabel() string {
	f.t.Helper()
	lb, _ := f.status()["lastBuild"].(map[string]any)
	s, _ := lb["label"].(string)
	return s
}

// A person's Cancel, or a failure, ends a first build: the start neither
// begins it again nor takes the tree as whole, and the next sync finishes
// it; the page says the index is incomplete until then.
func TestACancelledOrFailedBuildIsLeftToTheSync(t *testing.T) {
	want := wholeOfCutFiles(t)
	for _, how := range []string{"cancel", "fail"} {
		t.Run(how, func(t *testing.T) {
			f := cutFixture(t)
			f.ix.phaseStep = func(c *jobCtx, id string) {
				if id != "meaning" {
					return
				}
				if how == "cancel" {
					f.ix.Cancel(c.rec.pub.ID)
					return
				}
				panic("a program the build needs is missing")
			}
			j := f.finished(mustBuild(t, f.ix).ID)
			if j.State == "done" {
				t.Fatalf("the build was not ended: %s", j.State)
			}
			g := f.startOn("")
			g.ix.atStart(context.Background())
			g.ix.earlier.Wait()
			g.settledJobs()
			if runs := g.ix.loadRuns().Runs; len(runs) != 1 {
				t.Fatalf("the start ran a job: %d runs: %s", len(runs), runs)
			}
			if exists(g.ix.P.SweepState) {
				t.Fatal("the start wrote the sync state over the tree the build left")
			}
			if !g.incomplete() {
				t.Error("the page does not say the index is incomplete")
			}
			g.ix.Sweep(context.Background(), func(string) {})
			g.settledJobs()
			if got := treeContents(t, g); got != want {
				t.Fatalf("after the sync:\n%s\nwant:\n%s", got, want)
			}
			if g.incomplete() {
				t.Error("the page says the index is incomplete after a sync made it whole")
			}
		})
	}
}

// A build cut off at the same place three times in a row is not begun
// again by itself, and no sync runs it either; the page says the index
// is incomplete, and Update index finishes it.
func TestABuildCutOffAtTheSamePlaceIsNotBegunAgain(t *testing.T) {
	f := cutFixture(t)
	if !f.cutAt("build", "meaning", 1, "kill") {
		t.Fatal("the build never reached its meaning phase")
	}
	for i := 2; i <= cutsBeforeStuck; i++ {
		if !f.cutAt("start", "meaning", 1, "kill") {
			t.Fatalf("start %d did not begin the build again", i)
		}
	}
	short := treeContents(t, f)
	g := f.startedAsTheServer()
	if runs := g.ix.loadRuns().Runs; len(runs) != 0 {
		t.Fatalf("the build was begun again: %s", runs[0])
	}
	if got := treeContents(t, g); got != short {
		t.Fatalf("the tree changed:\n%s\nwas:\n%s", got, short)
	}
	if !g.incomplete() {
		t.Error("the page does not say the index is incomplete")
	}
	h := g.startedAsTheServer()
	if runs := h.ix.loadRuns().Runs; len(runs) != 0 {
		t.Fatalf("a later start began it: %s", runs[0])
	}
	if !h.incomplete() {
		t.Error("a later start: the page does not say the index is incomplete")
	}
	if j := h.finished(mustBuild(t, h.ix).ID); j.State != "done" {
		t.Fatalf("Update index: %s", j.State)
	}
	if h.incomplete() {
		t.Error("the page says the index is incomplete after a whole build")
	}
	if got, want := treeContents(t, h), wholeOfCutFiles(t); got != want {
		t.Fatalf("after Update index:\n%s\nwant:\n%s", got, want)
	}
}

// A build that gets further each time it is cut off is begun again each
// time, and the start after the last finishes it, as the build it was.
func TestABuildThatGetsFurtherIsBegunAgain(t *testing.T) {
	f := cutFixture(t)
	if !f.cutAt("build", "names", 1, "kill") {
		t.Fatal("the build never began")
	}
	for _, ph := range []string{"documents", "text", "meaning"} {
		if !f.cutAt("start", ph, 1, "kill") {
			t.Fatalf("the start did not begin the build again as far as %s", ph)
		}
	}
	g := f.startedAsTheServer()
	if got, want := treeContents(t, g), wholeOfCutFiles(t); got != want {
		t.Fatalf("after the last start:\n%s\nwant:\n%s", got, want)
	}
	if l := g.lastBuildLabel(); l != "Building the index" {
		t.Errorf("the build begun again showed as %q", l)
	}
	if g.incomplete() {
		t.Error("the page says the index is incomplete")
	}
}

// An earlier version's first build cut off left a tree with names and no
// words, or words and no vectors, and no build record: the start finishes
// it once. A whole tree, or one that only lacks vectors this Studio could
// not make, is left as it is, and not looked at again.
func TestAnEarlierVersionsShortIndexIsFinishedOnce(t *testing.T) {
	want := wholeOfCutFiles(t)
	for _, c := range []struct {
		name, phase string
		noModel     bool
		builds      int
		cutLook     bool // the look ends at its time limit
	}{
		{"names and no words", "text", false, 1, false},
		{"words and no vectors", "meaning", false, 1, false},
		{"words and no vectors, nothing to embed with", "meaning", true, 0, false},
		{"whole", "", false, 0, false},
		{"names and no words, the look cut off by its time limit", "text", false, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := cutFixture(t)
			if c.phase == "" {
				if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
					t.Fatal(j.State)
				}
			} else if !f.cutAt("build", c.phase, 1, "kill") {
				t.Fatal("the build never reached " + c.phase)
			}
			// As an earlier version leaves it: no record, and its start took
			// the tree as whole.
			os.Remove(f.ix.buildMarkFile())
			f.ix.saveSweepState(f.ix.sweepSnapshot())
			f.ix.pendingDepthChange(f.ix.Settings.Get("kb"))
			os.Remove(f.ix.P.RunsFile)
			if c.noModel {
				os.Remove(f.ix.P.EmbedModel)
			}
			before := treeContents(t, f)
			if c.cutLook {
				was := lookFor
				lookFor = time.Nanosecond
				defer func() { lookFor = was }()
			}
			g := f.startedAsTheServer()
			if c.cutLook && !strings.Contains(g.ix.Log.Tail(20), "does not look again") {
				t.Fatalf("the look was not cut: %s", g.ix.Log.Tail(20))
			}
			if runs := buildRuns(g.ix); runs != c.builds {
				t.Fatalf("%d builds, want %d: %s", runs, c.builds, g.ix.Log.Tail(30))
			}
			got := treeContents(t, g)
			if c.builds == 1 && got != want {
				t.Fatalf("not finished:\n%s\nwant:\n%s", got, want)
			}
			if c.builds == 0 && got != before {
				t.Fatalf("changed:\n%s\nwas:\n%s", got, before)
			}
			if m := g.ix.readBuildMark().State; m != markWhole {
				t.Errorf("the record says %q", m)
			}
			h := g.startedAsTheServer()
			if runs := buildRuns(h.ix); runs != c.builds {
				t.Fatalf("a later start: %d builds, want %d", runs, c.builds)
			}
		})
	}
}

// buildRuns counts the builds in the runs record.
func buildRuns(ix *Indexer) int {
	n := 0
	for _, r := range ix.loadRuns().Runs {
		var h runHead
		if json.Unmarshal(r, &h) == nil && h.Kind == "build" {
			n++
		}
	}
	return n
}

// A library with nothing to read text from (empty files, a picture with no
// text in it) built whole by an earlier version has words, as empty
// plain tables, and no vectors: it is not taken for a first build cut
// off before its meaning.
func TestAnEarlierVersionsLibraryWithNoTextIsNotBegunAgain(t *testing.T) {
	f, _ := embedderFixture(t)
	os.Remove(filepath.Join(f.kb, "README.md"))
	for _, d := range []string{"alpha", "beta", "node_modules"} {
		os.RemoveAll(filepath.Join(f.kb, d))
	}
	write(t, filepath.Join(f.kb, "empty", "a.md"), "")
	write(t, filepath.Join(f.kb, "empty", "deeper", "b.txt"), "")
	write(t, filepath.Join(f.kb, "pictures", "blank.png"), "\x89PNG\r\n\x1a\n")
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatal(j.State)
	}
	os.Remove(f.ix.buildMarkFile())
	os.Remove(f.ix.P.RunsFile)
	g := f.startedAsTheServer()
	if runs := buildRuns(g.ix); runs != 0 {
		t.Fatalf("%d builds: %s", runs, g.ix.Log.Tail(30))
	}
	if m := g.ix.readBuildMark().State; m != markWhole {
		t.Errorf("the record says %q", m)
	}
}

// The Studio's own stop (an update, a quit) at the same place, again and
// again, is not the build ending the server: the start begins it each time.
func TestTheStudiosStopsDoNotCountAsCutsThatGetNoFurther(t *testing.T) {
	f := cutFixture(t)
	if !f.cutAt("build", "meaning", 1, "stop") {
		t.Fatal("the build never reached its meaning phase")
	}
	for i := 2; i <= cutsBeforeStuck+1; i++ {
		if !f.cutAt("start", "meaning", 1, "stop") {
			t.Fatalf("start %d did not begin the build again", i)
		}
	}
	g := f.startedAsTheServer()
	if got, want := treeContents(t, g), wholeOfCutFiles(t); got != want {
		t.Fatalf("after the last start:\n%s\nwant:\n%s", got, want)
	}
	if g.incomplete() {
		t.Error("the page says the index is incomplete")
	}
}

// The Studio's own stop, with the server ended right after it cut the
// build and before the build ended, again and again at the same place,
// still does not count: the record says so from the cut on.
func TestTheStudiosStopsCutShortByAKillDoNotCount(t *testing.T) {
	f := cutFixture(t)
	if !f.cutAt("build", "meaning", 1, "stop, then kill") {
		t.Fatal("the build never reached its meaning phase")
	}
	if m := f.ix.readBuildMark(); m.State != markBuilding || !m.InOrder {
		t.Fatalf("the record after the cut: %+v", m)
	}
	for i := 2; i <= cutsBeforeStuck+1; i++ {
		if !f.cutAt("start", "meaning", 1, "stop, then kill") {
			t.Fatalf("start %d did not begin the build again", i)
		}
	}
	g := f.startedAsTheServer()
	if got, want := treeContents(t, g), wholeOfCutFiles(t); got != want {
		t.Fatalf("after the last start:\n%s\nwant:\n%s", got, want)
	}
	if g.incomplete() {
		t.Error("the page says the index is incomplete")
	}
}

// With the folders' permissions on, a build cut off is begun again at the
// next start, and what the start leaves opens nothing more than before.
func TestACutBuildOfAProtectedIndex(t *testing.T) {
	f := stepsFixture(t, true)
	later := filepath.Join(f.kb, "open", "late.md")
	write(t, later, "qzjvlate\n")
	future := time.Now().Add(2 * time.Second)
	os.Chtimes(later, future, future)
	os.Chtimes(filepath.Dir(later), future, future)
	if !f.cutAt("build", "text", 1, "kill") {
		t.Fatal("the build never reached its text phase")
	}
	g := f.boot(f.kb)
	g.settledJobs()
	protectedNow(t, g, "after the start")
	if !hasText(t, g.ix.P.GufiIndex, "qzjvlate") {
		t.Error("the build was not finished: the file added before it is not in the index")
	}
	if m := g.ix.readBuildMark().State; m != markWhole {
		t.Errorf("the record says %q", m)
	}
}
