package pikoinstall

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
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
	return (m.A == nil || !m.A.Cfg.AuthEnabled()) && m.Getenv("PW_CLI") == ""
}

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

// programChecks keeps each program's check while its file stays as it
// was, so the dialog does not run every pw at each look.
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
	if err == nil {
		programChecks.Store(path, programSeen{fi: fi, pw: p})
	}
	return p
}

// Program is what the row says; all also lists every pw where the Studio
// looks, each checked, for the dialog.
func (m *Module) Program(ctx context.Context, all bool) Program {
	pl := m.places()
	out := Program{CanChange: m.canChange(), Env: m.Getenv("PW_CLI"), Source: platform.SourceNone}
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
		out = append(out, r)
	}
	return out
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
		apierr.JSON(w, http.StatusOK, m.Program(r.Context(), false))
	})
}
