package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSummarizeRunDetail(t *testing.T) {
	view := `{"slug":"hellobatch-00007","workflowName":"hellobatch","status":"completed","createdAt":"2026-09-05T12:50:00Z","completedAt":"2026-09-05T12:51:30Z",
"executedJobs":{
 "preprocessing":{"status":"completed","ssh":{"remoteHost":"vega.example.org"},"steps":[{"name":"Create command script","status":"completed"}]},
 "job_runner":{"status":"completed","ssh":{"remoteHost":"vega.example.org"},"steps":[{"name":"Submit batch job","status":"completed"},{"name":"Show job output","status":"completed"},{"name":"Notify","status":"skipped"}]}},
"yaml":{"jobs":{"job_runner":{"steps":[{"run":"cat > commands.sh << EOF\n` + strings.Repeat("x", 30_000) + `\nEOF"}]}}}}`
	logs := `=== job: preprocessing > step: Create command script (completed, 1s) ===
(error fetching logs: API error 400)
echo "$(date) Creating command script..."
=== job: job_runner > step: Submit batch job (completed, 60s) ===
Submitted batch job 5251
=== job: job_runner > step: Show job output (completed, 0s) ===
  Hostname:    xfer01
studio-e2e-mtodkzdu
JobId=5251 JobName=hellobatch-00007
=== job: job_runner > step: Notify (skipped, 0s) ===
`
	// The job output reaches the reader; the workflow's script text does not.
	text, status := summarizeRunDetail(view, "", logs, 12_000)
	if status != "completed" || !strings.HasPrefix(text, "Run hellobatch-00007 of hellobatch: completed, started 2026-09-05T12:50:00Z, ended 2026-09-05T12:51:30Z") {
		t.Errorf("head: %s %q", status, text)
	}
	for _, want := range []string{"job_runner: completed on vega.example.org [Submit batch job: completed; Show job output: completed; Notify: skipped]", "studio-e2e-mtodkzdu", "JobId=5251"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "xxxxxxxx") || strings.Contains(text, "error fetching logs") || len(text) >= 2000 {
		t.Errorf("not compact (%d chars):\n%s", len(text), text)
	}

	// A failed step comes first, and the run's errors are shown.
	view = `{"slug":"r-1","workflowName":"w","status":"error","executedJobs":{"j":{"status":"error","steps":[{"name":"Submit","status":"error"}]}}}`
	logs = "=== job: j > step: Prep (completed, 1s) ===\nok\n=== job: j > step: Submit (error, 0s) ===\nsbatch: error: Job rejected: No GRES specified\n"
	text, status = summarizeRunDetail(view, "Errors: sbatch failed", logs, 12_000)
	if status != "error" || !strings.Contains(text, "Errors:\nErrors: sbatch failed") || !strings.Contains(text, "No GRES specified") {
		t.Errorf("a failed run: %s\n%s", status, text)
	}
	if failed, prep := strings.Index(text, "--- j > Submit (error) ---"), strings.Index(text, "--- j > Prep (completed) ---"); failed < 0 || prep < failed {
		t.Errorf("the failed step is not first:\n%s", text)
	}

	if text, status := summarizeRunDetail("not json at all", "", "", 12_000); status != "unknown" || !strings.Contains(text, "Run detail:\nnot json at all") {
		t.Errorf("an unparseable view: %s %q", status, text)
	}
}

// A session that only sounds like a monitor (one that answers with a login
// page) is not taken for one; the session that answers JSON is.
func TestDiscoverStatusMonitor(t *testing.T) {
	monitor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/fleet/summary" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"clusters":3}`)
	}))
	defer monitor.Close()
	impostor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html>login</html>")
	}))
	defer impostor.Close()

	pw := filepath.Join(t.TempDir(), "pw")
	sessions := fmt.Sprintf(`[{"name":"hpc-status-fake","status":"running","externalHref":"%s/"},
 {"name":"status-monitor","status":"running","externalHref":"%s/"},
 {"name":"stopped-one","status":"stopped","externalHref":"%s/"}]`, impostor.URL, monitor.URL, monitor.URL)
	if err := os.WriteFile(pw, []byte("#!/bin/sh\ncat <<'JSON'\n"+sessions+"\nJSON\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PW_CLI", pw)
	m := commandsModule(t)
	if got := m.discoverStatusMonitor(httptest.NewRequest("POST", "/api/chat/stream", nil), ToolCtx{}); got != monitor.URL {
		t.Errorf("found %q, want %q", got, monitor.URL)
	}
}

// A scheduler submission that names no partition gets the up partition
// with the most free nodes on the system, and says so; one the caller
// named is left alone, and a direct submission is given none.
func TestRunWorkflowDefaultPartition(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("wf.json", `{"name":"hellobatch","yaml":{"on":{"execute":{"inputs":{
 "resource":{"type":"compute-clusters"},"scheduler":{"type":"boolean","default":false},
 "slurm":{"type":"group","items":{"partition":{"type":"slurm-partitions"},"time":{"type":"string","default":"00:30:00"}}}}}},"jobs":{"j":{}}},"configurations":[]}`, 0o644)
	write("envs.json", `[
 {"clusterName":"vega","clusterUser":"me","schedulerType":"slurm","partitionName":"gpu","partitionState":"up","availNodes":2,"totalNodes":8,"maxTime":"1-00:00:00"},
 {"clusterName":"vega","clusterUser":"me","schedulerType":"slurm","partitionName":"cpu","partitionState":"up","availNodes":20,"totalNodes":24,"maxTime":"7-00:00:00"},
 {"clusterName":"vega","clusterUser":"me","schedulerType":"slurm","partitionName":"maint","partitionState":"down","availNodes":99,"totalNodes":99,"maxTime":"1:00:00"}]`, 0o644)
	write("pw", fmt.Sprintf(`#!/bin/sh
d=%q
case "$1 $2" in
"workflows run") printf '%%s\n' "$@" >"$d/run-args"; echo '{"run":{"slug":"hellobatch-00004","status":"running"}}' ;;
"workflows get") cat "$d/wf.json" ;;
"environments ls") cat "$d/envs.json" ;;
*) echo '{}' ;;
esac
`, dir), 0o755)
	t.Setenv("PW_CLI", filepath.Join(dir, "pw"))
	m := commandsModule(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	run := func(inputs string) (string, map[string]any) {
		t.Helper()
		args := fmt.Sprintf(`{"name":"hellobatch","resource":"vega","dry_run":false,"inputs":%q}`, inputs)
		out, ok := m.executeInGo(r, "run_workflow", args, ToolCtx{})
		if !ok || out == nil {
			t.Fatalf("run_workflow: %v %+v", ok, out)
		}
		b, err := os.ReadFile(filepath.Join(dir, "run-args"))
		if err != nil {
			t.Fatalf("nothing submitted: %s", out.Result)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		var sent map[string]any
		for i, l := range lines {
			if l == "-i" && i+1 < len(lines) {
				if err := json.Unmarshal([]byte(lines[i+1]), &sent); err != nil {
					t.Fatal(err)
				}
			}
		}
		return out.Result, sent
	}
	partition := func(sent map[string]any) any {
		slurm, _ := sent["slurm"].(map[string]any)
		return slurm["partition"]
	}

	result, sent := run(`{"scheduler":true,"slurm":{"time":"00:05:00"}}`)
	if partition(sent) != "cpu" || sent["resource"] != "pw://me/vega" || !strings.Contains(result, "Partition cpu was chosen for vega (20/24 nodes free") {
		t.Errorf("no partition named: sent %v\n%s", sent, result)
	}
	result, sent = run(`{"scheduler":true,"slurm":{"partition":"gpu"}}`)
	if partition(sent) != "gpu" || strings.Contains(result, "was chosen") {
		t.Errorf("a partition named: sent %v\n%s", sent, result)
	}
	if _, sent = run(`{"scheduler":false}`); sent["slurm"] != nil {
		t.Errorf("a direct submission was given %v", sent["slurm"])
	}
}

// Launching on an HPC system without knowing scheduler syntax: systems and
// partitions read from the CLI (whose JSON carries its upgrade notice
// after it), saved configurations by name, the system resolved into the
// workflow's own input, and a run followed to its live step.
func TestHPCTools(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("wf.json", `{"name":"mp.ollama.latest","yaml":{"on":{"execute":{"inputs":{
 "resource":{"type":"compute-clusters","default":null},
 "cluster":{"type":"group","items":{"scheduler":{"type":"boolean","default":false},
  "slurm":{"type":"group","items":{"partition":{"type":"slurm-partitions","default":null},"qos":{"type":"slurm-qos","default":null},
   "account":{"type":"slurm-accounts","default":null},"time":{"type":"string","default":"00:30:00"}}}}},
 "service":{"type":"group","items":{"models":{"type":"string","default":"a-model"}}}}}},
 "jobs":{"preprocessing":{},"session_runner":{"needs":["preprocessing"]}}},
"configurations":[
 {"name":"Vega","builtin":true,"inputs":{"cluster":{"scheduler":true,"slurm":{"partition":"standard","qos":"standard","time":"01:00:00"}}}},
 {"name":"gemma-uncensored","builtin":false,"inputs":{"resource":"pw://someone/vega",
  "cluster":{"scheduler":true,"slurm":{"partition":"standard","qos":"standard","account":"acct123","time":"01:00:00"}},
  "service":{"models":"hf.co/some/abliterated-GGUF:Q4_K_M"}}}]}`, 0o644)
	write("envs.json", `[
 {"clusterName":"vega","clusterDisplayName":"Vega (Site A)","clusterUser":"someone","schedulerType":"slurm","partitionName":"AIML","partitionState":"up",
  "availNodes":9,"totalNodes":16,"maxTime":"7-00:00:00","defaults":{"numNodes":1,"walltime":"7-00:00:00"},
  "fields":[{"key":"walltime","required":true},{"key":"account","required":true},{"key":"qos","required":true}]},
 {"clusterName":"juno","clusterDisplayName":"Juno (Site B)","clusterUser":"someone","schedulerType":"pbs","partitionName":"standard","partitionState":"up",
  "availNodes":40,"totalNodes":100,"maxTime":"1-00:00:00","defaults":{},"fields":[]}]`, 0o644)
	write("view.json", `{"slug":"mp-ollama-00028","workflowName":"mp.ollama.latest","status":"running",
 "inputs":{"service":{"endpoint_name":"gemma-heretic","models":"hf.co/some/abliterated-GGUF:Q4_K_M"}},
 "executedJobs":{
  "preprocessing":{"status":"completed","ssh":{"remoteHost":"vega.example.org"},"steps":[{"name":"Checkout","status":"completed"}]},
  "session_runner":{"status":"running","ssh":{"remoteHost":"vega.example.org"},"steps":[{"name":"Start service","status":"running"}]},
  "cleanup":{"status":"skipped","steps":[{"name":"Never ran","status":"skipped"}]}}}`, 0o644)
	// The platform refuses a submission with no SLURM account.
	write("pw", fmt.Sprintf(`#!/bin/sh
d=%q
notice() { printf '\n\nA new version of the PW CLI is available (current: v7.91.0, latest: v7.94.0).\n'; }
case "$1 $2 $3" in
environments*) cat "$d/envs.json"; notice ;;
"workflows get"*) cat "$d/wf.json"; notice ;;
"workflows runs view")
  case "$4" in mp-ollama-00028|abc123) cat "$d/view.json"; notice ;; *) echo '[ERROR] Workflow run not found' >&2; exit 1 ;; esac ;;
"workflows runs list") echo '{"runs":[{"id":"abc123","slug":"mp-ollama-00028"}]}'; notice ;;
"workflows run "*)
  printf '%%s\n' "$@" >"$d/run-args"
  sent= prev=
  for a in "$@"; do [ "$prev" = -i ] && sent=$a; prev=$a; done
  case "$sent" in *'"account":"'?*) ;; *) echo '[ERROR] Missing required fields: SLURM account' >&2; exit 1 ;; esac
  echo '{"run":{"slug":"mp-ollama-00028","status":"validated"}}'; notice ;;
*) echo '{}' ;;
esac
`, dir), 0o755)
	t.Setenv("PW_CLI", filepath.Join(dir, "pw"))
	m := commandsModule(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	call := func(name, args string) string {
		t.Helper()
		out, ok := m.executeInGo(r, name, args, ToolCtx{})
		if !ok || out == nil {
			t.Fatalf("%s: %v %+v", name, ok, out)
		}
		return out.Result
	}
	lastRun := func() (args []string, sent map[string]any) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "run-args"))
		if err != nil {
			t.Fatal("nothing submitted")
		}
		args = strings.Split(strings.TrimSpace(string(b)), "\n")
		if i := slices.Index(args, "-i"); i >= 0 && i+1 < len(args) {
			if err := json.Unmarshal([]byte(args[i+1]), &sent); err != nil {
				t.Fatal(err)
			}
		}
		return args, sent
	}
	slurm := func(sent map[string]any) map[string]any {
		c, _ := sent["cluster"].(map[string]any)
		s, _ := c["slurm"].(map[string]any)
		return s
	}
	expect := func(what, text string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(text, w) {
				t.Errorf("%s lacks %q:\n%s", what, w, text)
			}
		}
	}

	expect("systems", call("hpc_environments", `{}`), "vega (Vega (Site A)), slurm", "juno (Juno (Site B)), pbs")
	expect("partitions", call("hpc_environments", `{"cluster":"vega"}`), "AIML: up, 9/16 nodes free, max walltime 7-00:00:00", "required walltime, account, qos")
	expect("an unknown system", call("hpc_environments", `{"cluster":"nosuch"}`), "vega", "juno")
	expect("configurations", call("workflow_configs", `{"name":"mp.ollama.latest"}`), "Vega (builtin): partition=standard, qos=standard", "account=acct123", "resource=pw://someone/vega")

	// No configuration and no system: refused, naming the configurations.
	expect("a launch with neither", call("run_workflow", `{"name":"mp.ollama.latest","dry_run":false}`), "names no saved configuration and no system", "Vega, gemma-uncensored", "Nothing was submitted")

	call("run_workflow", `{"name":"mp.ollama.latest","config":"gemma-uncensored","dry_run":false}`)
	if args, _ := lastRun(); slices.Index(args, "--saved-inputs") < 0 || args[slices.Index(args, "--saved-inputs")+1] != "gemma-uncensored" || slices.Contains(args, "--dry-run") {
		t.Errorf("a saved configuration: %q", args)
	}
	call("run_workflow", `{"name":"mp.ollama.latest","config":"gemma-uncensored","resource":"vega","dry_run":false}`)
	if _, sent := lastRun(); sent["resource"] != "pw://someone/vega" || slurm(sent)["partition"] != "standard" || slurm(sent)["account"] != "acct123" {
		t.Errorf("a named system with a configuration: %v", sent)
	}
	call("run_workflow", `{"name":"mp.ollama.latest","config":"gemma-uncensored","dry_run":false,"inputs":"{\"cluster\":{\"slurm\":{\"time\":\"04:00:00\"}}}"}`)
	if _, sent := lastRun(); slurm(sent)["time"] != "04:00:00" || slurm(sent)["qos"] != "standard" {
		t.Errorf("caller inputs over a configuration: %v", sent)
	}
	refused := call("run_workflow", `{"name":"mp.ollama.latest","config":"Vega","resource":"vega","dry_run":false}`)
	expect("a missing account", refused, "SLURM account", "acct123")
	if strings.Contains(refused, "[ERROR]") {
		t.Errorf("the CLI's own line reached the model:\n%s", refused)
	}

	watched := call("watch_run", `{"run":"mp-ollama-00028","wait":0}`)
	expect("a run", watched, `session_runner: running on vega.example.org (at "Start service")`, `Endpoint "gemma-heretic"`)
	if regexp.MustCompile(`cleanup: skipped.*\(at`).MatchString(watched) {
		t.Errorf("a skipped job is given a live step:\n%s", watched)
	}
	expect("an unknown run", call("watch_run", `{"run":"nope","wait":0}`), "No run named nope")
}
