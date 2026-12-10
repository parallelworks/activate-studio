//go:build linux

package workflows

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// What a launch and a Cleanup run stop (docs/DEPLOY.md, How the workflow
// runs): the Studio of their session and folder, and no other process. The
// tests run the workflow's own steps on stand-in processes. Their pgrep
// sees only processes under the test's own folder, so that a mistake in
// the workflow cannot stop a Studio of whoever runs the tests.

type stopBed struct {
	t         *testing.T
	doc       any
	top, home string
}

func newStopBed(t *testing.T) *stopBed {
	t.Helper()
	needBash(t)
	pgrep, err := exec.LookPath("pgrep")
	if err != nil {
		t.Skip("no pgrep")
	}
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &stopBed{t, deployDoc(t), top, filepath.Join(top, "home")}
	stub(t, filepath.Join(b.home, ".local/bin/pgrep"), fmt.Sprintf(`for p in $(%s "$@"); do
  case "$(readlink /proc/$p/cwd)" in "%s"/*) echo "$p"; found=1 ;; esac
done
[ -n "$found" ]
`, pgrep, top))
	// The pw agent, which serves until it is stopped.
	stub(t, filepath.Join(b.home, ".local/bin/pw"), "sleep 300 & wait\n")
	return b
}

func (b *stopBed) env() []string {
	return []string{"HOME=" + b.home, "PATH=" + filepath.Join(b.home, ".local/bin") + ":" + os.Getenv("PATH")}
}

func (b *stopBed) dir(name string) string {
	d := filepath.Join(b.top, name)
	os.MkdirAll(d, 0o755)
	return d
}

// start runs a command in its own process group, as the launch does.
func (b *stopBed) start(dir string, argv ...string) *proc {
	b.t.Helper()
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = dir
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		b.t.Fatal(err)
	}
	p := &proc{pid: c.Process.Pid, done: make(chan struct{})}
	go func() { c.Wait(); close(p.done) }()
	b.t.Cleanup(func() { syscall.Kill(-p.pid, syscall.SIGKILL) })
	return p
}

type proc struct {
	pid  int
	done chan struct{}
}

func (p *proc) stopped() bool {
	select {
	case <-p.done:
		return true
	case <-time.After(3 * time.Second):
		return false
	}
}

func (p *proc) running() bool {
	select {
	case <-p.done:
		return false
	case <-time.After(200 * time.Millisecond):
		return true
	}
}

// studio is a stand-in Studio in dir, serving session: its run loop, pw
// agent, server and watchdog, with the first two recorded as launches did
// before they noted when a process started.
type studio struct {
	dir   string
	procs map[string]*proc
}

func (b *stopBed) studio(dir, session string) *studio {
	b.t.Helper()
	server := filepath.Join(dir, "payload/app/bin/studio-server")
	for _, f := range []string{"studio-serve.sh", "watchdog.sh", "payload/app/bin/studio-server"} {
		stub(b.t, filepath.Join(dir, f), "sleep 300 & wait\n")
	}
	s := &studio{dir, map[string]*proc{
		"run loop": b.start(dir, "bash", filepath.Join(dir, "studio-serve.sh")),
		"server":   b.start(dir, "bash", server),
		"agent":    b.start(dir, "bash", filepath.Join(b.home, ".local/bin/pw"), "endpoints", "http", "-o", "text", "--name", session, "--subdomain", session, "8123"),
		"watchdog": b.start(dir, "bash", "watchdog.sh"),
	}}
	// Each is its program by now, rather than the test about to start it.
	time.Sleep(100 * time.Millisecond)
	b.record(dir, time.Now(), s.procs["run loop"].pid, s.procs["agent"].pid)
	return s
}

// record adds processes to a folder's record, last written at when.
func (b *stopBed) record(dir string, when time.Time, pids ...any) {
	f := filepath.Join(dir, "app-custom.pids")
	text, _ := os.ReadFile(f)
	for _, p := range pids {
		text = append(text, fmt.Sprintln(p)...)
	}
	if err := os.WriteFile(f, text, 0o644); err != nil {
		b.t.Fatal(err)
	}
	os.Chtimes(f, when, when)
}

func (b *stopBed) wantStopped(name string, s *studio) {
	b.t.Helper()
	for k, p := range s.procs {
		if !p.stopped() {
			b.t.Errorf("%s: the %s is still running", name, k)
		}
	}
}

func (b *stopBed) wantRunning(name string, s *studio) {
	b.t.Helper()
	for k, p := range s.procs {
		if !p.running() {
			b.t.Errorf("%s: the %s was stopped", name, k)
		}
	}
}

// run is the steps that stop a session's Studio: a relaunch's, or the whole
// of a Cleanup run's.
func (b *stopBed) run(work, session, method string, more ...string) string {
	b.t.Helper()
	v := accessValues(work)
	v["inputs.session_settings.session_name"] = session
	v["inputs.session_settings.session_method"] = method
	v["needs.get_ports.outputs.APP_PORT"] = "8123"
	for i := 0; i+1 < len(more); i += 2 {
		v[more[i]] = more[i+1]
	}
	log := bash(b.t, work, step(b.t, b.doc, "run_app", stopStep, v), b.env()...)
	if method == "cleanup" {
		for _, name := range []string{"Generate run_app.sh", "Launch app on the login node"} {
			log += bash(b.t, work, step(b.t, b.doc, "run_app", name, v), b.env()...)
		}
	}
	return log
}

func TestDeployStopsItsOwnStudioAndNoOther(t *testing.T) {
	for _, method := range []string{"web", "cleanup"} {
		t.Run(method, func(t *testing.T) {
			b := newStopBed(t)
			mine := b.studio(b.dir("mine"), "tide")
			// Others of the account: one whose session's name starts with
			// this one's, and one in another folder.
			ota, reef := b.studio(b.dir("ota"), "tide-ota"), b.studio(b.dir("reef"), "reef")
			log := b.run(mine.dir, "tide", method)
			b.wantStopped("its own\n"+log, mine)
			b.wantRunning("tide-ota\n"+log, ota)
			b.wantRunning("reef\n"+log, reef)
		})
	}
}

// A process id in an earlier deployment's record may since be another
// program's, which is left alone.
func TestDeployLeavesARecordedProcessIDThatIsAnotherProgramsNow(t *testing.T) {
	b := newStopBed(t)
	work := b.dir("work")
	long := time.Now().Add(-time.Hour)

	// With no start recorded, as before: another program, and another
	// Studio's agent, which started after the record was written.
	editor := b.start(b.dir("elsewhere"), "sleep", "300")
	reef := b.studio(b.dir("reef"), "reef")
	b.record(work, long, editor.pid, reef.procs["agent"].pid, reef.procs["run loop"].pid, "", "not-a-pid")
	log := b.run(work, "tide", "web")
	b.wantRunning("another Studio", reef)
	if !editor.running() {
		t.Errorf("another program was stopped:\n%s", log)
	}
	if !strings.Contains(log, fmt.Sprintf("left %d alone", editor.pid)) {
		t.Errorf("the log does not say it left %d:\n%s", editor.pid, log)
	}

	// With another start recorded.
	b.record(work, time.Now(), fmt.Sprintf("%d 12345", reef.procs["agent"].pid), fmt.Sprintf("%d 12345", editor.pid))
	b.run(work, "tide", "cleanup")
	b.wantRunning("another Studio, by its start", reef)
	if !editor.running() {
		t.Error("another program with another start was stopped")
	}
}

// A folder that is gone has no path, which is not the folder of a process
// whose own cannot be read.
func TestDeployStopsNothingInAFolderThatIsGone(t *testing.T) {
	b := newStopBed(t)
	work := b.dir("work")
	b.run(work, "tide", "web")
	reef := b.studio(b.dir("reef"), "reef")
	stub(t, filepath.Join(b.home, ".local/bin/readlink"), "exit 1\n")
	stub(t, filepath.Join(b.top, "pgrep/pgrep"), fmt.Sprintf("echo %d; echo %d\n", reef.procs["run loop"].pid, reef.procs["watchdog"].pid))
	bash(t, work, `. ./studio-procs.sh
mkdir gone; cd gone; rmdir ../gone
sweep . 'studio-serve[.]sh'; sweep . 'bash watchdog[.]sh' KILL
true`, append(b.env(), "PATH="+filepath.Join(b.top, "pgrep")+":"+filepath.Join(b.home, ".local/bin")+":"+os.Getenv("PATH"))...)
	b.wantRunning("another Studio", reef)
}

// A container's recorded process runs in / and is named for its runtime, so
// its command line and age are what tell it.
func TestDeployStopsAnEarlierContainer(t *testing.T) {
	b := newStopBed(t)
	work := b.dir("work")
	container := b.start("/", "bash", "-c", `exec -a "Apptainer runtime parent" sleep 300`)
	time.Sleep(100 * time.Millisecond)
	b.record(work, time.Now(), container.pid)
	if log := b.run(work, "tide", "cleanup"); !container.stopped() {
		t.Fatalf("the container is still running:\n%s", log)
	}
}

// Cleanup stops the session's Studio where it runs, and leaves another
// session's in the folder the form names.
func TestCleanupIsForItsSession(t *testing.T) {
	b := newStopBed(t)
	tide, reef := b.studio(b.dir("old-home"), "tide"), b.studio(b.dir("work"), "reef")
	log := b.run(reef.dir, "tide", "cleanup")
	b.wantStopped("in another folder\n"+log, tide)
	b.wantRunning("another session's, in the folder the form names\n"+log, reef)
	if !strings.Contains(log, "is session reef, not tide") {
		t.Errorf("the log does not say why:\n%s", log)
	}

	// One whose agent is gone, told by the name its launch noted.
	agentless := b.studio(b.dir("agentless"), "shoal")
	syscall.Kill(-agentless.procs["agent"].pid, syscall.SIGKILL)
	agentless.procs["agent"].stopped()
	delete(agentless.procs, "agent")
	os.WriteFile(filepath.Join(agentless.dir, ".session"), []byte("shoal\n"), 0o644)
	b.run(agentless.dir, "tide", "cleanup")
	b.wantRunning("another session's, with no agent", agentless)
	b.run(agentless.dir, "shoal", "cleanup")
	b.wantStopped("its own, with no agent", agentless)
}

func TestCleanupKnowsASessionNamedWithItsPort(t *testing.T) {
	b := newStopBed(t)
	s := b.studio(b.dir("work"), "tide-8123")
	log := b.run(s.dir, "tide", "cleanup", "inputs.session_settings.unique_suffix", "true")
	b.wantStopped("its own\n"+log, s)
}

// What a launch starts, as it records it, is what the next one stops.
func TestDeployLaunchIsStoppedByTheNext(t *testing.T) {
	b := newStopBed(t)
	work := b.dir("work")
	reef := b.studio(b.dir("reef"), "reef")
	stub(t, filepath.Join(work, "payload/app/bin/studio-server"), "sleep 300 & wait\n")
	v := accessValues(work)
	v["inputs.app_settings.source"] = "github"
	v["inputs.session_settings.session_name"] = "tide"
	v["needs.get_ports.outputs.APP_PORT"] = listen(t)
	b.run(work, "tide", "web")
	for _, name := range []string{"Generate run_app.sh", "Launch app on the login node"} {
		bash(t, work, step(t, b.doc, "run_app", name, v), b.env()...)
	}
	var pids []int
	t.Cleanup(func() {
		for _, p := range pids {
			syscall.Kill(-p, syscall.SIGKILL)
		}
	})
	for _, f := range []string{"app-custom.pids", "watchdog.pid"} {
		for _, line := range strings.Split(strings.TrimSpace(waitFile(t, filepath.Join(work, f))), "\n") {
			w := strings.Fields(line)
			pid, err := strconv.Atoi(w[0])
			if err != nil || f == "app-custom.pids" && len(w) != 2 {
				t.Fatalf("%s: %q", f, line)
			}
			pids = append(pids, pid)
		}
	}
	if len(pids) != 3 {
		t.Fatalf("recorded %v, want the run loop, the agent and the watchdog", pids)
	}
	log := b.run(work, "tide", "cleanup")
	for _, p := range pids {
		gone := false
		for range 30 {
			if gone = syscall.Kill(p, 0) != nil; gone {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !gone {
			t.Errorf("%d is still running:\n%s", p, log)
		}
	}
	b.wantRunning("another Studio", reef)
}

// A launch over an earlier deployment deletes none of its folders.
func TestDeployKeepsAnEarlierDeploymentsFolders(t *testing.T) {
	for _, indexBase := range []string{"", "elsewhere"} {
		b := newStopBed(t)
		work := b.dir("work")
		kept := []string{"app/server/dist/main.js", "app/docs/notes.md", "cache/a", "repo/b", "GUFI/c", "node-runtime/d"}
		for _, f := range append(kept, "app/index/settings.json") {
			os.MkdirAll(filepath.Dir(filepath.Join(work, f)), 0o755)
			os.WriteFile(filepath.Join(work, f), []byte("x"), 0o644)
		}
		// The release in place, so that nothing is downloaded.
		stub(t, filepath.Join(work, "payload/app/bin/studio-server"), "exit 0\n")
		os.WriteFile(filepath.Join(work, ".bundle"), []byte("github:v1.0:abc\n"), 0o644)
		stub(t, filepath.Join(b.home, ".local/bin/curl"), "echo abc\n")
		v := accessValues(work)
		v["inputs.app_settings.source"] = "github"
		v["inputs.app_settings.git_ref"] = "v1.0"
		v["inputs.app_settings.refresh_software"] = "false"
		v["inputs.app_settings.bundlebucket.uri"] = ""
		index := "data/index/settings.json" // moved, as before
		if indexBase != "" {
			v["inputs.kb_settings.index_base"] = filepath.Join(b.top, indexBase)
			index = "app/index/settings.json"
		}
		log := bash(t, work, step(t, b.doc, "pull_software", "Put the app in place", v), b.env()...)
		for _, f := range append(kept, index) {
			if _, err := os.Stat(filepath.Join(work, f)); err != nil {
				t.Errorf("index base %q: %v\n%s", indexBase, err, log)
			}
		}
	}
}

// PBS cuts a job's name at 15 characters, so a Cleanup run cancels one with
// a longer name only where its output goes to this session's folder.
func TestCleanupCancelsItsSessionsPBSJobAndNoOther(t *testing.T) {
	b := newStopBed(t)
	work := b.dir("work")
	bin := filepath.Join(b.home, ".local/bin")
	stub(t, filepath.Join(bin, "qselect"), `[ "${@: -1}" = studio-tidepool ] && printf '1.pbs\n2.pbs\n'`+"\n")
	// qstat breaks long values over lines.
	stub(t, filepath.Join(bin, "qstat"), fmt.Sprintf(`case "$2" in 1.pbs) d=%s ;; *) d=/elsewhere ;; esac
printf '    Output_Path = host:%%s/compu\n\tte-run/job-17.out\n' "$d"`+"\n", work))
	stub(t, filepath.Join(bin, "qdel"), fmt.Sprintf(`echo "$1" >> %s/deleted`+"\n", b.top))
	for _, c := range []struct{ session, want string }{
		{"tidepool-north", "1.pbs\n"},
		{"tidepool", "1.pbs\n2.pbs\n"}, // not cut, so the name alone tells it
	} {
		os.Remove(filepath.Join(b.top, "deleted"))
		v := accessValues(work)
		v["inputs.session_settings.session_name"] = c.session
		v["inputs.session_settings.session_method"] = "cleanup"
		v["inputs.resource_and_execution.resource.schedulerType"] = "pbs"
		bash(t, work, step(t, b.doc, "submit_compute", "Submit in the resource's scheduler dialect and watch", v), b.env()...)
		if got := waitFile(t, filepath.Join(b.top, "deleted")); got != c.want {
			t.Errorf("%s: cancelled %q, want %q", c.session, got, c.want)
		}
	}
}
