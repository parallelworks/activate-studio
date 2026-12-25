package delegation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/agentsmd"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// daemon is a pw code daemon with one session, s1, whose status the test
// sets; it keeps what the Studio asked of it, and what AGENTS.md said in
// the session's folder when the session was made.
type daemon struct {
	mu        sync.Mutex
	created   map[string]any
	agentsMD  string
	messages  []string
	goals     []string
	status    string
	lastError string
	approval  bool
	// failCreate makes starting a session fail; gone answers the session
	// as not there.
	failCreate, gone bool
	// goalStays keeps the goal active whatever the status, as a turn that
	// ended on an error leaves it; models is each PATCH settings model.
	goalStays bool
	models    []string
}

func (d *daemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	send := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
	d.mu.Lock()
	defer d.mu.Unlock()
	switch p := r.URL.Path; {
	case p == "/v1/status":
		send(map[string]any{"protocolVersion": pwcode.ProtocolVersion, "hostname": "box"})
	case p == "/v1/sessions" && r.Method == http.MethodPost && d.failCreate:
		w.WriteHeader(500)
		send(map[string]any{"error": "the daemon could not start a session"})
	case p == "/v1/sessions" && r.Method == http.MethodPost:
		json.NewDecoder(r.Body).Decode(&d.created)
		b, _ := os.ReadFile(filepath.Join(d.created["workspace"].(string), "AGENTS.md"))
		d.agentsMD = string(b)
		send(map[string]any{"id": "20261121-120000-abcdef", "status": "idle"})
	case strings.HasSuffix(p, "/messages"):
		var m struct{ Text string }
		json.NewDecoder(r.Body).Decode(&m)
		d.messages = append(d.messages, m.Text)
		send(map[string]any{"turnId": "t1"})
	case strings.HasSuffix(p, "/goal"):
		var g struct{ Args string }
		json.NewDecoder(r.Body).Decode(&g)
		d.goals = append(d.goals, g.Args)
		send(map[string]any{"output": "goal set"})
	case strings.HasSuffix(p, "/state"):
		send(map[string]any{"goal": map[string]any{"active": d.status == "running" || d.goalStays}})
	case strings.HasSuffix(p, "/settings") && r.Method == http.MethodPatch:
		var m struct{ Model string }
		json.NewDecoder(r.Body).Decode(&m)
		d.models = append(d.models, m.Model)
		send(map[string]any{"ok": true})
	case p == "/v1/sessions/20261121-120000-abcdef" && d.gone:
		w.WriteHeader(404)
		send(map[string]any{"error": "no such session"})
	case p == "/v1/sessions/20261121-120000-abcdef":
		out := map[string]any{"id": "20261121-120000-abcdef", "status": d.status, "history": []any{}}
		if d.lastError != "" {
			out["lastError"] = d.lastError
		}
		if d.approval {
			out["approvals"] = []any{map[string]any{"id": "ap1", "text": "rm -rf out"}}
		}
		send(out)
	default:
		w.WriteHeader(404)
	}
}

func (d *daemon) set(status, lastError string) {
	d.mu.Lock()
	d.status, d.lastError = status, lastError
	d.mu.Unlock()
}

func stand(t *testing.T) (*Service, *daemon, string, *httptest.Server) {
	dir := t.TempDir()
	root, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	os.MkdirAll(filepath.Join(root, ".agents"), 0o755)
	os.WriteFile(filepath.Join(root, ".agents", "reviewer.md"), []byte("---\nname: reviewer\ndescription: Reviews\n---\n\nCheck every claim.\n"), 0o644)
	d := &daemon{status: "running"}
	sock := pwcodetest.Socket(t, d)
	env := map[string]string{"INDEX_BASE": ix, "KB_ROOT": root, "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "STUDIO_NODE": "off",
		"GUFI_BIN": filepath.Join(dir, "no-gufi"), "PW_CODE_SOCKET": sock, "PW_API_KEY": "owner-key"}
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kb.Register(mux, a)
	agentsmd.Register(mux, a)
	Register(mux, a)
	p := platform.New(platform.Options{IndexBase: ix, Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	sites := &agentsites.Sites{P: p, Daemon: pwcode.New(p)}
	s := Default
	s.Sites = func() *agentsites.Sites { return sites }
	s.Poll = 20 * time.Millisecond
	// The app runs and stops as the server's does: a record's watcher
	// (Start's watch) is a job of the app's that saves the record in the
	// index folder, so at the test's end the app's context ends and its
	// jobs are waited for, before the daemon and the test's folder go.
	ctx, stop := context.WithCancel(context.Background())
	a.Start(ctx)
	t.Cleanup(func() {
		stop()
		a.Wait(5 * time.Second)
		a.Lock.Release()
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.watching) > 0 {
			t.Errorf("%d watcher(s) still running at the test's end", len(s.watching))
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return s, d, root, srv
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out waiting for " + what)
}

// Delegating with instructions makes a folder under agents/<name>/ whose
// AGENTS.md carries them before the session is made, starts the session
// there with the objective and goal, records it, and when the session
// settles indexes the folder and lists what the agent wrote there.
func TestDelegateToAFolder(t *testing.T) {
	s, d, root, srv := stand(t)
	r := httptest.NewRequest("POST", "/", nil)
	rec, err := s.Start(r, Start{Site: agentsites.Local, Objective: "Summarize the Q3 pump tests", Goal: "summary.md exists", Instructions: "Reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rec.Folder, "agents/reviewer/") || !strings.HasSuffix(rec.Folder, "-summarize-the-q3-pump-tests") || rec.Instructions != "reviewer" || rec.State != "working" {
		t.Fatalf("record %+v", rec)
	}
	if !strings.Contains(d.agentsMD, "Check every claim.") {
		t.Fatalf("AGENTS.md when the session was made: %q", d.agentsMD)
	}
	// It reads the library and lists its folder without asking.
	if rules := fmt.Sprint(d.created["allowedTools"]); !strings.Contains(rules, "Bash(ls -la)") || !strings.Contains(rules, "ReadFile("+filepath.ToSlash(root)+"/**)") || strings.Contains(rules, "Bash(ls *)") {
		t.Fatalf("allowed tools: %s", rules)
	}
	if d.created["workspace"] != filepath.Join(root, rec.Folder) || len(d.messages) != 1 || d.messages[0] != "Summarize the Q3 pump tests\n\n"+agentsmd.WorkingNote || len(d.goals) != 1 || !strings.Contains(d.goals[0], "summary.md exists") {
		t.Fatalf("created %v messages %v goals %v", d.created, d.messages, d.goals)
	}
	os.WriteFile(filepath.Join(root, rec.Folder, "summary.md"), []byte("# Q3\n"), 0o644)
	d.set("idle", "")
	waitFor(t, "the record to finish", func() bool { g := s.get(rec.Session); return g != nil && g.State == "finished" })
	got := s.get(rec.Session)
	if strings.Join(got.Files, ",") != rec.Folder+"/summary.md" || got.Finished == "" {
		t.Fatalf("finished record %+v", got)
	}
	res, _ := http.Get(srv.URL + "/api/delegated")
	var body struct{ Sessions []Record }
	json.NewDecoder(res.Body).Decode(&body)
	if len(body.Sessions) != 1 || body.Sessions[0].Session != rec.Session {
		t.Fatalf("listed %+v", body.Sessions)
	}
}

// A named folder is used as given; a session that stops on an error is
// recorded as stopped with the error; an unknown template is refused
// before anything starts.
func TestDelegateNamedFolderAndStop(t *testing.T) {
	s, d, root, _ := stand(t)
	r := httptest.NewRequest("POST", "/", nil)
	if _, err := s.Start(r, Start{Site: agentsites.Local, Objective: "x", Instructions: "nobody"}); err == nil || d.created != nil {
		t.Fatalf("an unknown template: %v, created %v", err, d.created)
	}
	rec, err := s.Start(r, Start{Site: agentsites.Local, Objective: "Size the pumps", Folder: "reports/pumps"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Folder != "reports/pumps" || d.created["workspace"] != filepath.Join(root, "reports/pumps") || d.agentsMD != "" {
		t.Fatalf("record %+v created %v AGENTS.md %q", rec, d.created, d.agentsMD)
	}
	d.set("idle", "model refused")
	if !s.Look(context.Background(), rec.Session, "") {
		t.Fatal("a settled session's record did not finish")
	}
	if g := s.get(rec.Session); g.State != "stopped" || g.Error != "model refused" {
		t.Fatalf("record %+v", g)
	}
	if _, err := s.Start(r, Start{Site: agentsites.Local, Objective: "x", Folder: "../out"}); err == nil {
		t.Fatal("a folder outside the library was taken")
	}
}

func TestFolderFor(t *testing.T) {
	at := time.Date(2026, 11, 21, 9, 5, 0, 0, time.UTC)
	if got := folderFor("delegated", "Draft the RFQ: pumps, valves & seals for site B!", at); got != "agents/delegated/20261121-0905-draft-the-rfq-pumps-valves" {
		t.Fatal(got)
	}
	if got := folderFor("x", "!!!", at); got != "agents/x/20261121-0905" {
		t.Fatal(got)
	}
}

// A start that fails takes out only the instructions it put in: ones the
// person had already applied in the folder stay, with the rest of their
// AGENTS.md, and a folder it made for nothing goes.
func TestAFailedStartKeepsThePersonsInstructions(t *testing.T) {
	s, d, root, _ := stand(t)
	r := httptest.NewRequest("POST", "/", nil)
	d.failCreate = true
	had, err := agentsmd.Apply("", "reviewer", "Check every claim.")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "proj"), 0o755)
	os.WriteFile(filepath.Join(root, "proj", "AGENTS.md"), []byte(had), 0o644)
	if _, err := s.Start(r, Start{Site: agentsites.Local, Objective: "Review it", Folder: "proj", Instructions: "reviewer"}); err == nil {
		t.Fatal("the start did not fail")
	}
	if b, err := os.ReadFile(filepath.Join(root, "proj", "AGENTS.md")); err != nil || string(b) != had {
		t.Fatalf("the person's AGENTS.md: %q %v", b, err)
	}
	// A folder that had other files but not these instructions keeps its
	// files and loses only what the start put in.
	os.MkdirAll(filepath.Join(root, "notes"), 0o755)
	os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("a"), 0o644)
	s.Start(r, Start{Site: agentsites.Local, Objective: "Review it", Folder: "notes", Instructions: "reviewer"})
	if _, err := os.Stat(filepath.Join(root, "notes", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("the start's instructions stayed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "notes", "a.md")); err != nil {
		t.Fatal(err)
	}
	// A folder it made is taken away again.
	s.Start(r, Start{Site: agentsites.Local, Objective: "Review it", Folder: "fresh/one", Instructions: "reviewer"})
	if _, err := os.Stat(filepath.Join(root, "fresh", "one")); !os.IsNotExist(err) {
		t.Fatalf("the folder it made stayed: %v", err)
	}
}

// A session the daemon no longer has is recorded as gone, and watching it
// stops.
func TestAGoneSessionIsGone(t *testing.T) {
	s, d, _, _ := stand(t)
	r := httptest.NewRequest("POST", "/", nil)
	rec, err := s.Start(r, Start{Site: agentsites.Local, Objective: "Size the pumps", Folder: "reports/pumps"})
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.gone = true
	d.mu.Unlock()
	if !s.Look(context.Background(), rec.Session, "") {
		t.Fatal("watching a gone session goes on")
	}
	if g := s.get(rec.Session); g.State != "gone" || g.Finished == "" {
		t.Fatalf("record %+v", g)
	}
}

// A session waiting for an approval is finished once when it begins to
// wait, not again on every look, and finishes when it goes on.
func TestAWaitingSessionIsFinishedOnce(t *testing.T) {
	s, d, root, _ := stand(t)
	s.Poll = time.Hour
	r := httptest.NewRequest("POST", "/", nil)
	rec, err := s.Start(r, Start{Site: agentsites.Local, Objective: "Size the pumps", Folder: "reports/pumps"})
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.status, d.approval = "awaiting_approval", true
	d.mu.Unlock()
	ctx := context.Background()
	if s.Look(ctx, rec.Session, "") || s.get(rec.Session).State != "waiting" {
		t.Fatalf("not waiting: %+v", s.get(rec.Session))
	}
	st, _ := os.Stat(s.file())
	os.WriteFile(filepath.Join(root, "reports/pumps", "late.md"), []byte("x"), 0o644)
	for i := 0; i < 3; i++ {
		time.Sleep(5 * time.Millisecond)
		if s.Look(ctx, rec.Session, "") {
			t.Fatal("a waiting session's watch ended")
		}
	}
	if again, _ := os.Stat(s.file()); !again.ModTime().Equal(st.ModTime()) || len(s.get(rec.Session).Files) != 0 {
		t.Fatalf("the waiting record was finished again: %+v", s.get(rec.Session))
	}
	d.mu.Lock()
	d.status, d.approval = "idle", false
	d.mu.Unlock()
	if !s.Look(ctx, rec.Session, "") || s.get(rec.Session).State != "finished" || len(s.get(rec.Session).Files) != 1 {
		t.Fatalf("after the approval: %+v", s.get(rec.Session))
	}
}

// Records are capped for each person: one person's delegations never
// push out another's.
func TestRecordsAreCappedPerPerson(t *testing.T) {
	var rs []Record
	rs = append(rs, Record{Owner: "ada", Session: "ada-only"})
	for i := 0; i < maxRecords+20; i++ {
		rs = append(rs, Record{Owner: "bob", Session: fmt.Sprintf("bob-%d", i)})
	}
	out := trim(rs, maxRecords)
	if len(out) != maxRecords+1 || out[0].Session != "ada-only" || out[1].Session != "bob-20" || out[len(out)-1].Session != fmt.Sprintf("bob-%d", maxRecords+19) {
		t.Fatalf("kept %d: first %+v, second %+v", len(out), out[0], out[1])
	}
}

// A record that cannot be written is logged, and the start says the
// session is not recorded, rather than dropping it without a word.
func TestARecordThatCannotBeWritten(t *testing.T) {
	s, _, _, _ := stand(t)
	var logged strings.Builder
	old := s.A.Log
	s.A.Log = slog.New(slog.NewTextHandler(&logged, nil))
	defer func() { s.A.Log = old }()
	// The record's folder is a file: nothing can be written in it.
	os.MkdirAll(filepath.Dir(filepath.Dir(s.file())), 0o700)
	os.RemoveAll(filepath.Dir(s.file()))
	os.WriteFile(filepath.Dir(s.file()), []byte("x"), 0o600)
	rec, err := s.Start(httptest.NewRequest("POST", "/", nil), Start{Site: agentsites.Local, Objective: "Size the pumps", Folder: "reports/pumps"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Unrecorded != Unrecorded || !strings.Contains(logged.String(), "the record could not be written") {
		t.Fatalf("record %+v, log %q", rec, logged.String())
	}
}

// A delegated session whose turn stopped on an error (a model the AI
// connection does not offer) leaves its goal active and works no more:
// its record reads stopped with the error, not working. A session made on
// such a model is moved to one the connection offers, and the record
// says so.
func TestASessionThatStopsOnAnErrorIsFailed(t *testing.T) {
	s, d, _, _ := stand(t)
	r := httptest.NewRequest("POST", "/", nil)
	rec, err := s.Start(r, Start{Site: agentsites.Local, Objective: "List the notes", Folder: "notes",
		ModelFor: func(cur string) (string, string) {
			return "acct:codex/gpt-b", "piko's model acct:anthropic/claude-x is not enabled for the AI connection, so the session runs on acct:codex/gpt-b"
		}})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.models) != 1 || d.models[0] != "acct:codex/gpt-b" || !strings.Contains(rec.ModelNote, "runs on acct:codex/gpt-b") {
		t.Fatalf("models %v, note %q", d.models, rec.ModelNote)
	}
	d.mu.Lock()
	d.goalStays = true
	d.mu.Unlock()
	d.set("idle", "This model is not enabled for the AI connection")
	s.Hold = 0
	defer func() { s.Hold = 2 * time.Second }()
	if s.Look(context.Background(), rec.Session, "") {
		t.Fatal("the first look at an error with the goal active finished the record")
	}
	if !s.Look(context.Background(), rec.Session, "") {
		t.Fatal("a session stopped on an error is still taken as working")
	}
	if g := s.get(rec.Session); g.State != "stopped" || !strings.Contains(g.Error, "not enabled") {
		t.Fatalf("record %+v", g)
	}
}

// After review 2, R5: the daemon reads a goal session idle with the last
// turn's error for a moment before the goal's check is armed, and the next
// turn clears the error. A look in that moment does not finish the record
// as failed: the session goes on to finish its goal, and its record reads
// finished.
func TestAPassingErrorBetweenAGoalsTurnsIsNotAFailure(t *testing.T) {
	s, d, _, _ := stand(t)
	r := httptest.NewRequest("POST", "/", nil)
	rec, err := s.Start(r, Start{Site: agentsites.Local, Objective: "List the notes", Folder: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.goalStays = true
	d.mu.Unlock()
	d.set("idle", "upstream gateway timed out")
	ctx := context.Background()
	if s.Look(ctx, rec.Session, "") || s.Look(ctx, rec.Session, "") {
		t.Fatal("a look between a goal's turns finished the record")
	}
	if g := s.get(rec.Session); g.State != "working" {
		t.Fatalf("record %+v", g)
	}
	// The goal's check starts the next turn, which clears the error.
	d.set("running", "")
	if s.Look(ctx, rec.Session, "") {
		t.Fatal("a working session was finished")
	}
	d.mu.Lock()
	d.goalStays = false
	d.mu.Unlock()
	d.set("idle", "")
	if !s.Look(ctx, rec.Session, "") {
		t.Fatal("the goal is met and the record is still working")
	}
	if g := s.get(rec.Session); g.State != "finished" || g.Error != "" {
		t.Fatalf("record %+v", g)
	}
}

// Start watches the record in the background, and the watcher saves it in
// the index folder as the session settles. It has ended by the time the
// test's cleanups ran, so nothing writes in the folder as it is removed.
func TestARecordsWatcherEndsWithItsTest(t *testing.T) {
	var s *Service
	t.Run("start", func(t *testing.T) {
		s, _, _, _ = stand(t)
		if _, err := s.Start(httptest.NewRequest("POST", "/", nil), Start{Site: agentsites.Local, Objective: "List the notes", Folder: "notes"}); err != nil {
			t.Fatal(err)
		}
	})
	s.mu.Lock()
	n := len(s.watching)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d watcher(s) still running once the test's folder was removed", n)
	}
}

// A delegation works in the shared library's folder: with the setting on,
// one is not started, and a finished one's folder is neither listed nor
// indexed from the poll, which has no request behind it. With the setting
// off both are as before (TestDelegateToAFolder).
func TestDelegationReadsNoSharedFolderWithFolderPermissions(t *testing.T) {
	s, _, root, _ := stand(t)
	os.MkdirAll(filepath.Join(root, "work"), 0o755)
	os.WriteFile(filepath.Join(root, "work", "out.md"), []byte("x"), 0o644)
	rec := &Record{Folder: "work"}
	s.finish(context.Background(), rec, jsonv.NewObject())
	if len(rec.Files) == 0 {
		t.Fatal("setting off: the folder's files were not listed")
	}
	for _, st := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		s.A.SetFolderState(st)
		rec := &Record{Folder: "work"}
		s.finish(context.Background(), rec, jsonv.NewObject())
		if len(rec.Files) != 0 {
			t.Errorf("%v: the folder's files were listed: %v", st, rec.Files)
		}
		r := httptest.NewRequest("POST", "/api/delegations", nil)
		if _, err := s.Start(r, Start{Objective: "x", Folder: "work"}); err == nil || !strings.Contains(err.Error(), "folders' permissions") && !strings.Contains(err.Error(), "access setting") {
			t.Errorf("%v: started: %v", st, err)
		}
	}
}
