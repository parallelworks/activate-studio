//go:build !windows

package workflows

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// The deployment workflow's sign-in and sharing settings (docs/DEPLOY.md,
// Sign-in) reach the Studio on each way it is placed: the run script on
// the login node, the container there, and the scheduler's job. Each test
// runs the workflow's own steps with bash, with stand-ins for the server,
// the container runtime and the pw CLI that record what they were given.

func deployDoc(t *testing.T) any {
	t.Helper()
	b, err := os.ReadFile("../../../deploy/workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonv.ParseYAML(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func formField(doc any, group, field string) *jsonv.Object {
	return jsonv.Obj(jsonv.Path(doc, "on", "execute", "inputs", group, "items", field))
}

var expr = regexp.MustCompile(`\$\{\{\s*([^}]*?)\s*\}\}`)

// step is a job's step with its ${{ }} filled in: the values given, else
// the form's defaults.
func step(t *testing.T, doc any, job, name string, values map[string]string) string {
	t.Helper()
	var run string
	for _, s := range jsonv.Arr(jsonv.Path(doc, "jobs", job, "steps")) {
		if jsonv.Str(jsonv.Path(s, "name")) == name {
			run = jsonv.Str(jsonv.Path(s, "run"))
		}
	}
	if run == "" {
		t.Fatalf("no step %q in %s", name, job)
	}
	return expr.ReplaceAllStringFunc(run, func(m string) string {
		k := expr.FindStringSubmatch(m)[1]
		if v, ok := values[k]; ok {
			return v
		}
		p := strings.Split(strings.TrimPrefix(k, "inputs."), ".")
		if len(p) != 2 || !strings.HasPrefix(k, "inputs.") {
			t.Fatalf("no value for %s", k)
		}
		f := formField(doc, p[0], p[1])
		if f == nil {
			t.Fatalf("the form has no %s", k)
		}
		d, _ := f.Get("default")
		return jsonv.String(d)
	})
}

func bash(t *testing.T, dir, script string, env ...string) string {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

func stub(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func waitFile(t *testing.T, path string) string {
	t.Helper()
	for range 100 {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return string(b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s never written", path)
	return ""
}

const (
	exAdmins    = "ada, group:studio-admins"
	exEndpoints = "s3.storage.example.com:9443,bucket.vpce-0example.s3.us-east-1.vpce.amazonaws.com"
	exSelf      = "https://tide.sessions.example.com/"
	exSecret    = "example-client-secret"
)

func accessValues(work string) map[string]string {
	return map[string]string{
		"needs.setup.outputs.WORKDIR":                     work,
		"needs.setup.outputs.KB_ROOT":                     filepath.Join(work, "kb"),
		"inputs.app_settings.rundir":                      filepath.Join(work, "run"),
		"inputs.app_settings.self_url":                    exSelf,
		"inputs.model_settings.posture":                   "multi-strict",
		"inputs.model_settings.platform_host":             "platform.example.com",
		"inputs.access_settings.admins":                   exAdmins,
		"inputs.access_settings.change_files":             "add",
		"inputs.access_settings.bucket_endpoints":         exEndpoints,
		"inputs.access_settings.shared_chat_history":      "true",
		"inputs.access_settings.custom_tools":             "false",
		"inputs.access_settings.oidc_client_id":           "tide-studio",
		"inputs.access_settings.oidc_client_secret":       exSecret,
		"inputs.resource_and_execution.resource.provider": "aws",
	}
}

// wantAccess is what the Studio is given for accessValues.
var wantAccess = map[string]string{
	"STUDIO_ADMINS":                 exAdmins,
	"MAIN_LIBRARY_START":            "add",
	"STUDIO_BUCKET_ENDPOINTS":       exEndpoints,
	"CHAT_SHARED_HISTORY":           "1",
	"STUDIO_CUSTOM_TOOLS":           "0",
	"STUDIO_SELF_URL":               exSelf,
	"OIDC_ISSUER":                   "https://platform.example.com/api/oidc",
	"OIDC_CLIENT_ID":                "tide-studio",
	"OIDC_CLIENT_SECRET":            exSecret,
	"OIDC_REDIRECT_URI":             "https://tide.sessions.example.com/api/auth/callback",
	"OIDC_POST_LOGOUT_REDIRECT_URI": "https://tide.sessions.example.com/",
	"OIDC_SCOPES":                   "openid profile email groups offline_access",
	"AUTH_REQUIRED":                 "1",
	"REQUIRE_PERSONAL_KEY":          "1",
}

// stopStep stops what an earlier launch of the session left running.
const stopStep = "Stop dangling processes from a prior launch"

func needBash(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
}

func TestDeployFormSignInFields(t *testing.T) {
	doc := deployDoc(t)
	for _, f := range []string{"admins", "bucket_endpoints", "shared_chat_history", "custom_tools", "oidc_client_id", "oidc_client_secret"} {
		o := formField(doc, "access_settings", f)
		if o == nil {
			t.Fatalf("the form has no access_settings.%s", f)
		}
		if jsonv.Str(jsonv.Path(o, "tooltip")) == "" || jsonv.Str(jsonv.Path(o, "label")) == "" {
			t.Fatalf("%s has no label or help line", f)
		}
		if d, _ := o.Get("default"); jsonv.Str(jsonv.Path(o, "type")) == "boolean" {
			// Custom tools are on unless turned off, as STUDIO_CUSTOM_TOOLS is.
			if want := f == "custom_tools"; d != want {
				t.Fatalf("%s defaults to %v", f, d)
			}
		} else if d != "" || jsonv.Path(o, "optional") != true {
			t.Fatalf("%s is not optional and empty by default", f)
		}
	}
}

// Who may change files: the form starts a new Studio as the server does
// where nothing says, and offers each choice the server knows.
func TestDeployFormWhoMayChangeFiles(t *testing.T) {
	f := formField(deployDoc(t), "access_settings", "change_files")
	if d, _ := f.Get("default"); d != mainlib.StartAccess {
		t.Errorf("the form starts with %v, the server with %s", d, mainlib.StartAccess)
	}
	var got []string
	for _, o := range jsonv.Arr(jsonv.Path(f, "options")) {
		got = append(got, jsonv.Str(jsonv.Path(o, "value")))
	}
	if strings.Join(got, " ") != "everyone add admins" {
		t.Errorf("the form offers %v", got)
	}
}

// listen gives the run script a port that answers, so it does not wait.
func listen(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func runAppScript(t *testing.T, source string, values map[string]string) (work, home string) {
	t.Helper()
	work = t.TempDir()
	home = t.TempDir()
	v := accessValues(work)
	for k, x := range values {
		v[k] = x
	}
	v["inputs.app_settings.source"] = source
	v["needs.get_ports.outputs.APP_PORT"] = listen(t)
	doc := deployDoc(t)
	// The step before it, which writes studio-procs.sh. It sees no process.
	stub(t, filepath.Join(home, "bin/pgrep"), "exit 1\n")
	bash(t, work, step(t, doc, "run_app", stopStep, v), "HOME="+home, "PATH="+filepath.Join(home, "bin")+":"+os.Getenv("PATH"))
	bash(t, work, step(t, doc, "run_app", "Generate run_app.sh", v), "HOME="+home)
	// The watchdog the script starts would outlive the test.
	t.Cleanup(func() {
		b, _ := os.ReadFile(filepath.Join(work, "watchdog.pid"))
		if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); pid > 1 {
			syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
	return work, home
}

func TestDeployFormReachesTheLoginNodeServer(t *testing.T) {
	needBash(t)
	work, home := runAppScript(t, "github", nil)
	// Written whole and then moved, since waitFile returns at the first bytes.
	stub(t, filepath.Join(work, "payload/app/bin/studio-server"), `env -0 > "$PWD/server.env.part" && mv "$PWD/server.env.part" "$PWD/server.env"; exec sleep 30`+"\n")
	bash(t, work, "bash run/run_app.sh", "HOME="+home)
	pid, _ := strconv.Atoi(strings.TrimSpace(waitFile(t, filepath.Join(work, "serve.pid"))))
	t.Cleanup(func() {
		if pid > 0 {
			syscall.Kill(-pid, syscall.SIGTERM)
		}
	})
	env := map[string]string{}
	for _, kv := range strings.Split(waitFile(t, filepath.Join(work, "server.env")), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	for k, want := range wantAccess {
		if k == "STUDIO_SELF_URL" {
			want = exSelf // given as typed on this path
		}
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	// The run loop, whose process id tells the server that it is started
	// again after an update.
	if env["STUDIO_RUN_LOOP"] != strconv.Itoa(pid) {
		t.Errorf("STUDIO_RUN_LOOP = %q, run loop %d", env["STUDIO_RUN_LOOP"], pid)
	}
	// The resource's provider, for the note on an index under home on a
	// cloud cluster.
	if env["STUDIO_CLUSTER_PROVIDER"] != "aws" {
		t.Errorf("STUDIO_CLUSTER_PROVIDER = %q", env["STUDIO_CLUSTER_PROVIDER"])
	}
}

// runtimeArgs is the stand-in container runtime: it records its --env
// arguments, one a line, and exits.
const runtimeArgs = `[ "$1" = run ] || exit 0
out="${RUNTIME_ARGS:-$PWD/runtime.args}"
while [ $# -gt 0 ]; do [ "$1" = --env ] && printf '%s\n' "$2" >> "$out"; shift; done
`

func envArgs(t *testing.T, path string) map[string]string {
	env := map[string]string{}
	for _, kv := range strings.Split(strings.TrimSpace(waitFile(t, path)), "\n") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

func TestDeployFormReachesTheLoginNodeContainer(t *testing.T) {
	needBash(t)
	work, home := runAppScript(t, "container", nil)
	stub(t, filepath.Join(home, ".local/bin/apptainer"), runtimeArgs)
	os.WriteFile(filepath.Join(work, ".image"), []byte("studio.sif"), 0o644)
	bash(t, work, "bash run/run_app.sh", "HOME="+home)
	env := envArgs(t, filepath.Join(work, "runtime.args"))
	for k, want := range wantAccess {
		if env[k] != want {
			t.Errorf("--env %s = %q, want %q", k, env[k], want)
		}
	}
	if env["STUDIO_CLUSTER_PROVIDER"] != "aws" {
		t.Errorf("--env STUDIO_CLUSTER_PROVIDER = %q", env["STUDIO_CLUSTER_PROVIDER"])
	}
}

func TestDeployFormReachesTheSchedulerJob(t *testing.T) {
	needBash(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	work, home := t.TempDir(), t.TempDir()
	bin := filepath.Join(home, "bin")
	stub(t, filepath.Join(bin, "apptainer"), runtimeArgs)
	// pw endpoints run starts the command after --, with the port it gives.
	stub(t, filepath.Join(bin, "pw"), `[ "$1 $2" = "endpoints run" ] || exit 0
while [ $# -gt 0 ] && [ "$1" != -- ]; do shift; done; shift
PORT=8123 exec "$@"
`)
	os.MkdirAll(filepath.Join(work, "compute-run"), 0o755)
	path := "PATH=" + bin + ":" + os.Getenv("PATH")
	doc := deployDoc(t)
	log := bash(t, work, step(t, doc, "submit_compute", "Write the job script", accessValues(work)), "HOME="+home, path)
	if strings.Contains(log, exSecret) {
		t.Fatal("the job's log shows the client secret")
	}
	args := filepath.Join(work, "runtime.args")
	bash(t, work, "bash compute-run/job.sh", "HOME="+home, path, "RUNTIME_ARGS="+args)
	env := envArgs(t, args)
	for k, want := range wantAccess {
		if k == "STUDIO_SELF_URL" {
			want = strings.TrimSuffix(exSelf, "/")
		}
		if env[k] != want {
			t.Errorf("--env %s = %q, want %q", k, env[k], want)
		}
	}

	// Empty fields set nothing.
	os.Remove(args)
	v := accessValues(work)
	for _, k := range []string{"admins", "bucket_endpoints", "oidc_client_id", "oidc_client_secret"} {
		v["inputs.access_settings."+k] = ""
	}
	v["inputs.access_settings.shared_chat_history"] = "false"
	v["inputs.access_settings.custom_tools"] = "true"
	bash(t, work, step(t, doc, "submit_compute", "Write the job script", v), "HOME="+home, path)
	bash(t, work, "bash compute-run/job.sh", "HOME="+home, path, "RUNTIME_ARGS="+args)
	env = envArgs(t, args)
	for _, k := range []string{"STUDIO_ADMINS", "STUDIO_BUCKET_ENDPOINTS", "CHAT_SHARED_HISTORY", "STUDIO_CUSTOM_TOOLS", "OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI", "OIDC_SCOPES"} {
		if _, ok := env[k]; ok {
			t.Errorf("--env %s given for an empty field", k)
		}
	}
}

// The Work Directory and Knowledge Base Directory left at their defaults
// go in the person's folder under /shared, where there is one, unless a
// deployment already has its data under home (docs/DEPLOY.md, Where the
// Studio keeps its data). A cloud cluster's home is warned of.
func TestDeployFormPlacesTheStudio(t *testing.T) {
	needBash(t)
	if _, err := exec.LookPath("awk"); err != nil {
		t.Skip("no awk")
	}
	id, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatal(err)
	}
	me := strings.TrimSpace(string(id))
	doc := deployDoc(t)
	const inWork, inKB, inIndex = "inputs.app_settings.workdir", "inputs.kb_settings.kb_root", "inputs.kb_settings.index_base"
	for _, c := range []struct {
		name, provider, mounts string // mounts: one beside /'s, or none
		noShared               bool
		closed                 string // a folder closed to the person
		inputs                 map[string]string
		files, dirs            []string // there before the launch
		work, kb               string   // HOME, SHARED and ME are filled in
		warn                   []string // the labels warned of, in order
	}{
		{name: "defaults left", provider: "aws", work: "SHARED/ME/studio-work", kb: "SHARED/ME/knowledge-base"},
		{name: "not a cloud cluster", provider: "existing", work: "SHARED/ME/studio-work", kb: "SHARED/ME/knowledge-base"},
		{name: "home on shared storage", provider: "aws", mounts: "HOME nfs4 rw", work: "SHARED/ME/studio-work", kb: "SHARED/ME/knowledge-base"},
		{name: "their folder is there", provider: "existing", dirs: []string{"SHARED/ME"}, work: "SHARED/ME/studio-work", kb: "SHARED/ME/knowledge-base"},
		{name: "inputs left empty", provider: "aws", inputs: map[string]string{inWork: "", inKB: ""},
			work: "SHARED/ME/studio-work", kb: "SHARED/ME/knowledge-base"},
		{name: "relaunched there", provider: "gcp", files: []string{"SHARED/ME/studio-work/data/index/settings.json", "SHARED/ME/knowledge-base/a.md"},
			work: "SHARED/ME/studio-work", kb: "SHARED/ME/knowledge-base"},
		{name: "empty folders at the home default", provider: "aws", dirs: []string{"HOME/studio-work", "HOME/knowledge-base"},
			work: "SHARED/ME/studio-work", kb: "SHARED/ME/knowledge-base"},
		{name: "explicit inputs", provider: "aws", inputs: map[string]string{inWork: "SHARED/mine/work", inKB: "SHARED/mine/kb"},
			work: "SHARED/mine/work", kb: "SHARED/mine/kb"},
		{name: "explicit inputs under home", provider: "aws", inputs: map[string]string{inWork: "${HOME}/mine", inKB: "~/kb"},
			work: "HOME/mine", kb: "HOME/kb", warn: []string{"Work Directory", "Knowledge Base Directory"}},
		{name: "data at the home default", provider: "aws", files: []string{"HOME/studio-work/data/index/settings.json"},
			work: "HOME/studio-work", kb: "HOME/knowledge-base", warn: []string{"Work Directory", "Knowledge Base Directory"}},
		{name: "data at the home default, not a cloud cluster", provider: "existing", files: []string{"HOME/studio-work/data/index/settings.json"},
			work: "HOME/studio-work", kb: "HOME/knowledge-base"},
		{name: "only a corpus at the home default", provider: "aws", files: []string{"HOME/knowledge-base/a.md"},
			work: "SHARED/ME/studio-work", kb: "HOME/knowledge-base", warn: []string{"Knowledge Base Directory"}},
		{name: "data at the home default, the index elsewhere", provider: "aws", inputs: map[string]string{inIndex: "SHARED/index"},
			files: []string{"HOME/studio-work/app.log"}, work: "HOME/studio-work", kb: "HOME/knowledge-base", warn: []string{"Knowledge Base Directory"}},
		{name: "no /shared", provider: "aws", noShared: true, work: "HOME/studio-work", kb: "HOME/knowledge-base",
			warn: []string{"Work Directory", "Knowledge Base Directory"}},
		{name: "no /shared, not a cloud cluster", provider: "existing", noShared: true, work: "HOME/studio-work", kb: "HOME/knowledge-base"},
		{name: "a /shared they cannot write to", provider: "existing", closed: "SHARED", work: "HOME/studio-work", kb: "HOME/knowledge-base"},
		{name: "a folder there they cannot write to", provider: "existing", dirs: []string{"SHARED/ME"}, closed: "SHARED/ME",
			work: "HOME/studio-work", kb: "HOME/knowledge-base"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Resolved, as the step resolves home (macOS's is under a link).
			top, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			home, shared := filepath.Join(top, "home"), filepath.Join(top, "shared")
			fill := strings.NewReplacer("HOME/", home+"/", "HOME ", home+" ", "SHARED", shared, "ME", me).Replace
			if c.closed != "" && os.Getuid() == 0 {
				t.Skip("root writes anywhere")
			}
			dirs := append([]string{"HOME/", "SHARED"}, c.dirs...)
			if c.noShared {
				dirs = dirs[:1]
			}
			for _, d := range dirs {
				os.MkdirAll(fill(d), 0o755)
			}
			if c.closed != "" {
				os.Chmod(fill(c.closed), 0o555)
				t.Cleanup(func() { os.Chmod(fill(c.closed), 0o755) })
			}
			for _, f := range c.files {
				os.MkdirAll(filepath.Dir(fill(f)), 0o755)
				os.WriteFile(fill(f), []byte("x"), 0o644)
			}
			mounts := "src / ext4 rw 0 0\n"
			if c.mounts != "" {
				mounts += "src " + fill(c.mounts) + " 0 0\n"
			}
			table, outputs := filepath.Join(top, "mounts"), filepath.Join(top, "outputs")
			os.WriteFile(table, []byte(mounts), 0o644)
			v := map[string]string{"inputs.resource_and_execution.resource.provider": c.provider}
			for k, x := range c.inputs {
				v[k] = x
			}
			run := strings.NewReplacer("/proc/mounts", table, "/shared", shared, "SHARED", shared).Replace(step(t, doc, "setup", "Create directories", v))
			log := bash(t, top, run, "HOME="+home, "OUTPUTS="+outputs)

			out := waitFile(t, outputs)
			if want := "WORKDIR=" + fill(c.work) + "\nKB_ROOT=" + fill(c.kb) + "\n"; out != want {
				t.Errorf("outputs\n%swant\n%s", out, want)
			}
			for _, d := range []string{fill(c.work), fill(c.kb)} {
				st, err := os.Stat(d)
				if err != nil {
					t.Fatal(err)
				}
				// Closed to other accounts, as a folder under home is.
				if len(c.inputs) == 0 && len(c.files) == 0 && strings.HasPrefix(d, shared) && st.Mode().Perm() != 0o700 {
					t.Errorf("%s has mode %v", d, st.Mode())
				}
			}
			if moved := strings.Contains(log, "since this computer has"); moved != (strings.HasPrefix(c.work, "SHARED/ME") || strings.HasPrefix(c.kb, "SHARED/ME")) {
				t.Errorf("the log says it moved: %v\n%s", moved, log)
			}
			var warned []string
			for _, m := range regexp.MustCompile(`WARNING: ([A-Z][A-Za-z ]+) /`).FindAllStringSubmatch(log, -1) {
				warned = append(warned, m[1])
			}
			if strings.Join(warned, "|") != strings.Join(c.warn, "|") {
				t.Errorf("warned of %q, want %q:\n%s", warned, c.warn, log)
			}
			if len(c.files) > 0 && len(c.warn) > 0 && strings.HasPrefix(c.work, "HOME/studio-work") && len(c.inputs) == 0 && !strings.Contains(log, fill("copy that folder to SHARED/ME/studio-work,")) {
				t.Errorf("the log does not name where to move it:\n%s", log)
			}
		})
	}
}

// Every job takes the two folders from setup, so none can use another.
func TestDeployFormJobsUseTheFoldersSetupChose(t *testing.T) {
	b, err := os.ReadFile("../../../deploy/workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := deployDoc(t)
	if jsonv.Path(doc, "jobs", "setup", "if") != nil {
		t.Error("setup does not run for every placement")
	}
	for _, in := range []string{"inputs.app_settings.workdir", "inputs.kb_settings.kb_root"} {
		if n := strings.Count(string(b), in); n != 1 {
			t.Errorf("%s is read %d times, want setup's one", in, n)
		}
	}
	for _, job := range jsonv.Obj(jsonv.Path(doc, "jobs")).Keys() {
		uses, needs := false, false
		for _, s := range jsonv.Arr(jsonv.Path(doc, "jobs", job, "steps")) {
			uses = uses || strings.Contains(jsonv.Str(jsonv.Path(s, "run")), "needs.setup.outputs.")
		}
		for _, n := range jsonv.Arr(jsonv.Path(doc, "jobs", job, "needs")) {
			needs = needs || n == "setup"
		}
		if uses && !needs {
			t.Errorf("%s uses setup's folders and does not need setup", job)
		}
	}
}
