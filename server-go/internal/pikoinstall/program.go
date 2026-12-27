package pikoinstall

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// Which pw the Studio runs piko from, and its change (Settings, piko, On
// this computer, and Settings, Accounts, pw CLI: one row and one dialog).
// The places looked in and their order are platform.FindCLI's; a location
// chosen here is kept as before (INDEX_BASE/pw-cli.json), once the program
// there is checked: it runs, answers --version as pw does, is built for
// this computer and carries a piko this Studio works with. A development
// build is often not named pw, and any file name is taken.

// cliPlaces is what platform gives of where pw is: tests give their own.
type cliPlaces interface {
	FindCLI() (string, string)
	UsualCLI() (string, string)
	FoundCLIs() []platform.FoundCLI
	ChosenCLI() string
	ChosenCLIGone() string
	ChooseCLI(path string) (string, string, error)
}

// PW is a pw on this computer as Settings shows it.
type PW struct {
	Path string `json:"path"`
	// LinksTo is the file Path links to, where it is a link.
	LinksTo     string `json:"linksTo,omitempty"`
	Version     string `json:"version,omitempty"`
	PikoVersion string `json:"pikoVersion,omitempty"`
	// Dev: a development build, whose version is not one of the
	// platform's releases (devBuild).
	Dev bool `json:"dev,omitempty"`
	// Where is each place it was found: chosen, path, common, installed.
	Where []string `json:"where,omitempty"`
	// Why is why it is not taken, in one sentence; "" where it is.
	Why   string `json:"why,omitempty"`
	InUse bool   `json:"inUse,omitempty"`
}

// Program is GET /api/piko/program.
type Program struct {
	// CanChange: this Studio is one person's and PW_CLI does not name the
	// program, so Settings may change it.
	CanChange bool `json:"canChange"`
	// CanRestart: a running piko may be started again from here (a Studio
	// of one person, PW_CLI set or not).
	CanRestart bool `json:"canRestart"`
	// Source is how the pw in use was found: env, chosen, path, common or
	// none (platform's sources).
	Source string `json:"source"`
	InUse  *PW    `json:"inUse,omitempty"`
	// Env is PW_CLI where it is set: the program is changed where the
	// Studio is started.
	Env string `json:"env,omitempty"`
	// ChosenGone is a location chosen here with no program there now.
	ChosenGone string `json:"chosenGone,omitempty"`
	// Usual is the pw found with no choice: what "Use the usual one"
	// gives.
	Usual *PW `json:"usual,omitempty"`
	// Found is every pw where the Studio looks (?all=1, for the dialog).
	Found []PW `json:"found,omitempty"`
	// Running is each piko running now, with the program it runs.
	Running []Running `json:"running,omitempty"`
}

// Running is a piko running now.
type Running struct {
	// Name is the daemon's (Daemon.Name); Shared: the account's, which
	// the person's terminal uses too.
	Name   string `json:"name"`
	Shared bool   `json:"shared,omitempty"`
	// Path is the program it runs, where this computer says; Version its
	// own account of its build.
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	// Differs: it runs another program than the one in use.
	Differs bool `json:"differs,omitempty"`
	// Moving: the Studio starts it again on the program in use once
	// nothing runs in it; Turns is what runs in it now. MoveError is why
	// the last start again did not happen.
	Moving    bool   `json:"moving,omitempty"`
	Turns     int    `json:"turns,omitempty"`
	MoveError string `json:"moveError,omitempty"`
}

// places is where pw is looked for: platform's, or the test's.
func (m *Module) places() cliPlaces {
	if m.CLIs != nil {
		return m.CLIs
	}
	if m.A == nil {
		return nil
	}
	return platform.Of(m.A)
}

// canChange is whether a person may change the program here: a Studio of
// one person, with no PW_CLI.
func (m *Module) canChange() bool {
	return m.onePerson() && m.Getenv("PW_CLI") == ""
}

// onePerson is a Studio with no sign-in: one person's.
func (m *Module) onePerson() bool { return m.A == nil || !m.A.Cfg.AuthEnabled() }

// pikoIn is the piko module a program carries, by its build record, and
// whether it carries one: tests give their own.
var pikoIn = func(path string) (string, bool) {
	bi, err := buildinfo.ReadFile(path)
	if err != nil {
		return "", false
	}
	if bi.Main.Path == pikoModule {
		return bi.Main.Version, true
	}
	for _, d := range bi.Deps {
		if d.Path == pikoModule {
			if d.Replace != nil {
				return d.Replace.Version, true
			}
			return d.Version, true
		}
	}
	return "", false
}

// builtFor is the system and processor a program's build record names,
// "" where it names none (not a Go program, or an old one): tests give
// their own.
var builtFor = func(path string) string {
	bi, err := buildinfo.ReadFile(path)
	if err != nil {
		return ""
	}
	var goos, arch string
	for _, s := range bi.Settings {
		switch s.Key {
		case "GOOS":
			goos = s.Value
		case "GOARCH":
			arch = s.Value
		}
	}
	if goos == "" || arch == "" {
		return ""
	}
	return goos + "/" + arch
}

// pwVersionLine is pw's own `--version` line: "pw version v8.6.0".
var pwVersionLine = regexp.MustCompile(`(?m)^pw version (\S+)`)

// release is a version as the platform's releases are named: v8.6.0.
var release = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// devBuild is whether a pw at version, carrying piko, is a development
// build: a version that is not a release's, or a piko built from a
// working copy (devel) or a commit (a pseudo-version, v0.0.0-…).
func devBuild(version, piko string) bool {
	return !release.MatchString(version) || piko == "(devel)" || strings.Count(piko, "-") >= 2
}

// checkPW is what Settings says of the program at path: its versions, and
// why it is not taken where it is not.
func (m *Module) checkPW(path string) PW {
	p := PW{Path: path}
	if l, err := filepath.EvalSymlinks(path); err == nil && l != path {
		p.LinksTo = l
	}
	refuse := func(why string) PW { p.Why = why; return p }
	if !filepath.IsAbs(path) {
		return refuse("The location has to be a full path, such as /Users/me/bin/pw.")
	}
	fi, err := os.Stat(path)
	if err != nil {
		return refuse("There is nothing at " + path + ".")
	}
	if fi.IsDir() {
		return refuse(path + " is a folder, not a program.")
	}
	goos := m.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if b := builtFor(path); b != "" && b != goos+"/"+runtime.GOARCH {
		return refuse(path + " is built for " + b + ", not for this computer (" + goos + "/" + runtime.GOARCH + ").")
	}
	out, err := bounded(pwLimit*2, "", path, "--version")
	text := strings.TrimSpace(string(out))
	if v := pwVersionLine.FindStringSubmatch(text); v != nil {
		p.Version = v[1]
	} else if v := semverRe.FindString(text); v != "" && err == nil {
		p.Version = "v" + strings.TrimPrefix(v, "v")
	}
	if p.Version == "" {
		if _, why, _ := runPWNow(path); why != "" {
			return refuse(path + " " + why + ".")
		}
		return refuse(path + " does not answer --version as pw does.")
	}
	piko, has := pikoIn(path)
	if !has {
		return refuse(path + " carries no piko, so piko cannot run from it.")
	}
	p.PikoVersion = piko
	p.Dev = devBuild(p.Version, piko)
	if piko == "(devel)" {
		p.PikoVersion = ""
	}
	if !p.Dev && OlderThan(piko, Oldest.Piko) {
		return refuse(path + " carries piko " + strings.TrimPrefix(piko, "v") + "; this Studio works with piko " + Oldest.Piko + " or newer (pw " + Oldest.PW + ").")
	}
	return p
}

// programChecks keeps each program that passed its check while its file
// stays as it was, so the dialog does not run every pw at each look.
var programChecks sync.Map // path -> programSeen

type programSeen struct {
	fi os.FileInfo
	pw PW
}

func (m *Module) checked(path string) PW {
	fi, err := os.Stat(path)
	if err == nil {
		if s, ok := programChecks.Load(path); ok && samePW(s.(programSeen).fi, fi) {
			return s.(programSeen).pw
		}
	}
	p := m.checkPW(path)
	// Only a pass is kept: a refusal may be a program slow to answer once
	// (a first run under the system's own scan, a network folder), so it is
	// checked again the next time it is asked.
	if err == nil && p.Why == "" {
		programChecks.Store(path, programSeen{fi: fi, pw: p})
	} else {
		programChecks.Delete(path)
	}
	return p
}

// Program is what the row says; all also lists every pw where the Studio
// looks, each checked, for the dialog.
func (m *Module) Program(ctx context.Context, all bool) Program {
	pl := m.places()
	out := Program{CanChange: m.canChange(), CanRestart: m.onePerson(), Env: m.Getenv("PW_CLI"), Source: platform.SourceNone}
	if pl == nil {
		return out
	}
	path, source := pl.FindCLI()
	out.Source = source
	out.ChosenGone = pl.ChosenCLIGone()
	if path != "" {
		p := m.checked(path)
		p.InUse, p.Where = true, []string{source}
		out.InUse = &p
	}
	if u, src := pl.UsualCLI(); u != "" {
		p := m.checked(u)
		p.Where = []string{src}
		p.InUse = u == path
		out.Usual = &p
	}
	if all {
		found := pl.FoundCLIs()
		if r := m.receipt(); r != nil && r.PW != "" {
			if _, plain := statRegular(r.PW); plain {
				found = appendWhere(found, r.PW, "installed")
			}
		}
		var wg sync.WaitGroup
		out.Found = make([]PW, len(found))
		for i, f := range found {
			wg.Add(1)
			go func() {
				defer wg.Done()
				p := m.checked(f.Path)
				p.Where, p.InUse = f.Where, f.Path == path
				out.Found[i] = p
			}()
		}
		wg.Wait()
	}
	out.Running = m.running(ctx, path)
	return out
}

func appendWhere(found []platform.FoundCLI, path, where string) []platform.FoundCLI {
	for i, f := range found {
		if filepath.Clean(f.Path) == filepath.Clean(path) {
			found[i].Where = append(found[i].Where, where)
			return found
		}
	}
	return append(found, platform.FoundCLI{Path: path, Where: []string{where}})
}

// exeOf is the program a process runs, where this computer says: tests
// give their own.
var exeOf = func(pid int) string {
	if pid <= 0 {
		return ""
	}
	if runtime.GOOS == "linux" {
		l, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
		if err != nil {
			return ""
		}
		return strings.TrimSuffix(l, " (deleted)")
	}
	if runtime.GOOS == "darwin" {
		out, err := bounded(3*time.Second, "", "/bin/ps", "-o", "comm=", "-p", strconv.Itoa(pid))
		if err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "/") {
			return strings.TrimSpace(string(out))
		}
	}
	return ""
}

// running is each piko that answers, with the program it runs, set
// against inUse: one running another program Differs. Where this computer
// does not say which program a process runs, the versions are set side by
// side.
func (m *Module) running(ctx context.Context, inUse string) []Running {
	var out []Running
	want := ""
	if inUse != "" {
		want = m.checked(inUse).Version
	}
	for i, d := range m.daemons() {
		st := d.State(ctx)
		if st == nil {
			continue
		}
		r := Running{Name: d.Name, Shared: i == 0, Version: st.Version, Path: exeOf(st.PID)}
		switch {
		case r.Path != "":
			r.Differs = !sameFile(r.Path, inUse)
		case want != "" && st.Version != "":
			r.Differs = strings.TrimPrefix(st.Version, "v") != strings.TrimPrefix(want, "v")
		}
		if mv := m.moveOf(d.Name); mv != nil {
			r.Moving, r.Turns, r.MoveError = mv.waiting, mv.turns, mv.err
		}
		out = append(out, r)
	}
	return out
}

// move is one piko being started again on the program in use.
type move struct {
	waiting bool
	turns   int
	err     string
}

// moveOf is a copy of what is known of name's move; nil for none.
func (m *Module) moveOf(name string) *move {
	m.movesMu.Lock()
	defer m.movesMu.Unlock()
	if mv := m.moves[name]; mv != nil {
		c := *mv
		return &c
	}
	return nil
}

// moveIdle is how long a piko has had nothing running in it before it is
// stopped and started again: a turn that just ended is often followed by
// the next one.
var moveIdle = 10 * time.Second

// moveWhenIdle starts the piko named again on the program in use, once
// nothing has run in it for moveIdle: it is stopped (its chats stay saved)
// and started as the Studio starts it, which is from the pw found. piko
// does not move by itself to another file: its daemon hands over only when
// its own file is replaced, as an update does, and a client of another
// program does not take a running daemon over. It waits up to waitLimit;
// a second ask while it waits is the same move. False where no piko of
// that name answers.
func (m *Module) moveWhenIdle(name string) bool {
	var d *Daemon
	for _, x := range m.daemons() {
		if x.Name == name {
			d = &x
			break
		}
	}
	if d == nil {
		return false
	}
	m.movesMu.Lock()
	if m.moves == nil {
		m.moves = map[string]*move{}
	}
	if mv := m.moves[name]; mv != nil && mv.waiting {
		m.movesMu.Unlock()
		return true
	}
	m.moves[name] = &move{waiting: true}
	m.movesMu.Unlock()
	// The request's context ends with its answer; the wait runs on, so it
	// takes its own, bounded by waitLimit. d holds clients of the daemons,
	// which outlive any one request.
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	go func() {
		defer cancel()
		err := m.moveDaemonWhenIdle(ctx, *d)
		m.movesMu.Lock()
		defer m.movesMu.Unlock()
		if err != nil {
			m.moves[name] = &move{err: err.Error()}
			m.log("piko: not started again on the pw chosen", "daemon", name, "err", err.Error())
			return
		}
		delete(m.moves, name)
	}()
	return true
}

// moveDaemonWhenIdle waits until nothing has run in d for moveIdle (no
// turn, and nothing else piko counts as busy), then
// stops it and starts it again. One that no longer answers is left for the
// Studio to start when next needed, which is from the program in use.
func (m *Module) moveDaemonWhenIdle(ctx context.Context, d Daemon) error {
	idleSince := time.Time{}
	for {
		if d.State(ctx) == nil {
			return nil
		}
		n, err := d.Turns(ctx)
		if err != nil {
			return err
		}
		m.movesMu.Lock()
		if mv := m.moves[d.Name]; mv != nil {
			mv.turns = n
		}
		m.movesMu.Unlock()
		switch {
		case n > 0 || busy(ctx, d):
			idleSince = time.Time{}
		case idleSince.IsZero():
			idleSince = time.Now()
		case time.Since(idleSince) >= moveIdle:
			// Looked at once more just before the stop: a turn begun
			// meanwhile is left to end first.
			if n, err := d.Turns(ctx); err != nil || n > 0 || busy(ctx, d) {
				idleSince = time.Time{}
				break
			}
			if err := d.Stop(ctx); err != nil {
				return errors.New("it did not stop (" + err.Error() + ")")
			}
			if err := d.Start(ctx); err != nil {
				return errors.New("it did not start again (" + err.Error() + ")")
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("what runs in it did not end within 12 hours; it moves when it is started again")
		case <-time.After(waitEvery / 5):
		}
	}
}

// busy is d's own word that a stop would cut something off, where it has
// one (Daemon.Busy).
func busy(ctx context.Context, d Daemon) bool { return d.Busy != nil && d.Busy(ctx) }

// moveOwn starts again, once idle, each of the Studio's own pikos that
// runs another program than the one in use. The account's piko is shared
// with the person's terminal, so it moves only when they ask (Start it
// again).
func (m *Module) moveOwn(ctx context.Context, inUse string) {
	for _, r := range m.running(ctx, inUse) {
		if r.Differs && !r.Shared {
			m.moveWhenIdle(r.Name)
		}
	}
}

// programBody is PUT /api/piko/program and POST /api/piko/program/check.
type programBody struct {
	// Path is the program; null or "" in PUT goes back to the usual one.
	Path *string `json:"path"`
}

// programRoutes serves GET and PUT /api/piko/program and POST
// /api/piko/program/check.
func (m *Module) programRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/piko/program", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		apierr.JSON(w, http.StatusOK, m.Program(r.Context(), r.URL.Query().Get("all") == "1"))
	})
	read := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot change which pw the Studio runs."})
			return "", false
		}
		if !m.canChange() {
			why := "Which pw the Studio runs is changed only on a Studio of one person."
			if e := m.Getenv("PW_CLI"); e != "" {
				why = "PW_CLI names the pw this Studio runs (" + e + "); it is changed where the Studio is started."
			}
			apierr.JSON(w, http.StatusConflict, map[string]string{"error": why})
			return "", false
		}
		var b programBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&b); err != nil {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": `Send {"path": "/full/path/to/pw"}.`})
			return "", false
		}
		if b.Path == nil {
			return "", true
		}
		return strings.TrimSpace(*b.Path), true
	}
	mux.HandleFunc("POST /api/piko/program/check", func(w http.ResponseWriter, r *http.Request) {
		path, ok := read(w, r)
		if !ok {
			return
		}
		if path == "" {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": "Give the program's full path."})
			return
		}
		programChecks.Delete(path)
		apierr.JSON(w, http.StatusOK, m.checked(path))
	})
	mux.HandleFunc("PUT /api/piko/program", func(w http.ResponseWriter, r *http.Request) {
		path, ok := read(w, r)
		if !ok {
			return
		}
		pl := m.places()
		if pl == nil {
			apierr.JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "The Studio cannot look for pw here."})
			return
		}
		if path != "" {
			programChecks.Delete(path)
			if p := m.checked(path); p.Why != "" {
				apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": p.Why})
				return
			}
		}
		if _, _, err := pl.ChooseCLI(path); err != nil {
			apierr.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		if now, _ := pl.FindCLI(); now != "" {
			m.moveOwn(r.Context(), now)
		}
		apierr.JSON(w, http.StatusOK, m.Program(r.Context(), false))
	})
	// Start it again: the piko named is started again on the program in
	// use once nothing runs in it.
	mux.HandleFunc("POST /api/piko/program/restart", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot start piko again."})
			return
		}
		if !m.onePerson() {
			apierr.JSON(w, http.StatusConflict, map[string]string{"error": "piko is started again from here only on a Studio of one person."})
			return
		}
		var b struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&b); err != nil || b.Name == "" {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": `Send {"name": "piko"}.`})
			return
		}
		if !m.moveWhenIdle(b.Name) {
			apierr.JSON(w, http.StatusNotFound, map[string]string{"error": b.Name + " is not running."})
			return
		}
		apierr.JSON(w, http.StatusOK, m.Program(r.Context(), false))
	})
}
