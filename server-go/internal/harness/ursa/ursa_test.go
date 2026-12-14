package ursa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/harness"
)

// stub is a dashboard with URSA's API: one that keeps its sessions, and
// answers each message with the run script gives.
type stub struct {
	bearer string
	agents []string

	mu       sync.Mutex
	sessions map[string]map[string]any
	bodies   map[string][]map[string]any
	// script is the run's events, as Type, Level and Payload.
	script []stubEvent
	// cut: the first stream ends after this many of them.
	cut       int
	streams   int
	cancelled int
	hold      chan struct{}
}

type stubEvent struct {
	kind, level string
	payload     any
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.bearer != "" && r.Header.Get("Authorization") != "Bearer "+s.bearer {
		w.WriteHeader(401)
		fmt.Fprint(w, `{"detail":"Unauthorized"}`)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	send := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	p := r.URL.Path
	s.mu.Lock()
	if s.sessions == nil {
		s.sessions, s.bodies = map[string]map[string]any{}, map[string][]map[string]any{}
	}
	s.bodies[r.Method+" "+p] = append(s.bodies[r.Method+" "+p], body)
	s.mu.Unlock()
	switch {
	case p == "/agents":
		var out []any
		for _, a := range s.agents {
			out = append(out, map[string]any{"agent_id": a})
		}
		send(map[string]any{"agents": out})
	case r.Method == "POST" && p == "/sessions":
		s.mu.Lock()
		id := fmt.Sprintf("s%d", len(s.sessions)+1)
		s.sessions[id] = body
		s.mu.Unlock()
		send(map[string]any{"session": map[string]any{"session_id": id}})
	case strings.HasSuffix(p, "/message"):
		send(map[string]any{"run": map[string]any{"run_id": "r1"}})
	case strings.HasSuffix(p, "/workspace"):
		send(map[string]any{"files": []any{
			map[string]any{"rel_path": "out/plot.png", "size_bytes": 10, "mtime": 1.5},
			map[string]any{"rel_path": "web_summaries/x.txt", "size_bytes": 10, "mtime": 1.5},
			map[string]any{"rel_path": "graph_store.sqlite", "size_bytes": 10, "mtime": 1.5},
		}})
	case strings.HasSuffix(p, "/cancel"):
		s.mu.Lock()
		s.cancelled++
		s.mu.Unlock()
		send(map[string]any{})
	case strings.HasSuffix(p, "/stream"):
		s.stream(w, r)
	case strings.HasPrefix(p, "/runs/"):
		send(map[string]any{"error": map[string]any{"message": "the worker ended early"}})
	case strings.HasPrefix(p, "/sessions/"):
		s.mu.Lock()
		id := strings.TrimPrefix(p, "/sessions/")
		_, ok := s.sessions[id]
		s.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			return
		}
		send(map[string]any{"session": map[string]any{"session_id": id}})
	default:
		w.WriteHeader(404)
	}
}

func (s *stub) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	var after int
	fmt.Sscan(r.URL.Query().Get("after_seq"), &after)
	s.mu.Lock()
	s.streams++
	script, cut := s.script, s.cut
	if s.streams > 1 {
		cut = 0
	}
	s.mu.Unlock()
	for i, e := range script {
		if i+1 <= after {
			continue
		}
		if cut > 0 && i >= cut {
			return
		}
		b, _ := json.Marshal(map[string]any{"seq": i + 1, "type": e.kind, "level": e.level, "payload": e.payload})
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.kind, b)
		w.(http.Flusher).Flush()
	}
	if s.hold != nil {
		select {
		case <-s.hold:
		case <-r.Context().Done():
		}
	}
}

func printed(s string) stubEvent {
	return stubEvent{"log", "info", map[string]any{"stream": "stdout", "text": s}}
}
func answered(s, level string) stubEvent {
	return stubEvent{"final_output", level, map[string]any{"text": s}}
}
func ended(to string) stubEvent {
	return stubEvent{"state_change", "info", map[string]any{"to": to}}
}

var allAgents = []string{"chat_agent", "execution_agent", "planning_executor_workflow", "hypothesizer_agent", "hypothesis_symposium_agent"}

// against is a driver whose dashboard is s, at its address.
func against(t *testing.T, s *stub) *Driver {
	t.Helper()
	if s.agents == nil {
		s.agents = allAgents
	}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return New(t.TempDir(), func() Config { return Config{Dashboard: srv.URL, Bearer: s.bearer} }, nil, slog.New(slog.DiscardHandler))
}

// turn opens a session, sends it a message and follows it to its end.
func turn(t *testing.T, d *Driver, agent string) (harness.Session, []harness.Event) {
	t.Helper()
	s, err := d.Open(context.Background(), harness.Spec{Title: "t", Workspace: t.TempDir(), Tools: harness.Tools{URL: "http://studio/api/mcp", Bearer: "tok"}})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Send(context.Background(), harness.Message{Text: "go", Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	var got []harness.Event
	if err := s.Follow(context.Background(), id, func(e harness.Event) { got = append(got, e) }); err != nil {
		t.Fatal(err)
	}
	return s, got
}

// A run's printed lines are progress, its output the answer, and a stream
// that ends before the run does is asked for again where it stopped.
func TestARunsEvents(t *testing.T) {
	s := &stub{bearer: "b", cut: 2, script: []stubEvent{
		printed("\x1b[1m⚙️ Executing"), printed(" step 1\n│ code │\n"),
		{"log", "info", map[string]any{"stream": "stderr", "text": "DeprecationWarning\n"}},
		answered("The answer.", "info"), ended("succeeded"),
	}}
	sess, got := turn(t, against(t, s), "execute")
	want := []harness.Event{{Kind: harness.Progress, Text: "⚙️ Executing step 1"}, {Kind: harness.Text, Text: "The answer."}}
	if !slices.Equal(got, want) {
		t.Errorf("events %+v", got)
	}
	if s.streams != 2 {
		t.Errorf("the stream was asked for %d times", s.streams)
	}
	sent := s.bodies["POST /sessions/s1/message"][0]
	if sent["agent_id"] != "execution_agent" || sent["text"] != "go" {
		t.Errorf("sent %v", sent)
	}
	// The Studio's tools go with its token. A dashboard someone else runs
	// keeps its model.
	patch := s.bodies["PATCH /sessions/s1"][0]
	raw, _ := json.Marshal(patch)
	if !strings.Contains(string(raw), `"Authorization":"Bearer tok"`) || strings.Contains(string(raw), `"llm"`) {
		t.Errorf("patched with %s", raw)
	}
	fs, err := sess.Files(context.Background())
	if err != nil || len(fs) != 1 || fs[0].Path != "out/plot.png" {
		t.Errorf("files %v %v", fs, err)
	}
}

// Research is the chat agent with the web.
func TestResearchSearchesTheWeb(t *testing.T) {
	s := &stub{script: []stubEvent{answered("x", "info"), ended("succeeded")}}
	turn(t, against(t, s), "research")
	sent := s.bodies["POST /sessions/s1/message"][0]
	if in, _ := sent["agent_init"].(map[string]any); sent["agent_id"] != "chat_agent" || in["use_web"] != true {
		t.Errorf("sent %v", sent)
	}
}

// A run that ends without an answer says why.
func TestAFailedRunSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		script []stubEvent
		want   string
	}{
		"its model refused":  {[]stubEvent{answered("Response error 429 too many", "info"), ended("succeeded")}, "429 too many"},
		"it failed":          {[]stubEvent{answered("Run failed: no plan", "error"), ended("failed")}, "no plan"},
		"it said nothing":    {[]stubEvent{ended("failed")}, "the worker ended early"},
		"it was cancelled":   {[]stubEvent{ended("cancelled")}, "The run was stopped."},
		"it wrote no answer": {[]stubEvent{answered("  ", "info"), ended("succeeded")}, "the worker ended early"},
	} {
		t.Run(name, func(t *testing.T) {
			_, got := turn(t, against(t, &stub{script: tc.script}), "chat")
			if len(got) != 1 || got[0].Kind != harness.Failed || got[0].Text != tc.want {
				t.Errorf("events %+v, want %q", got, tc.want)
			}
		})
	}
}

// A stopped turn lets go of the stream, and Cancel reaches the dashboard.
func TestCancel(t *testing.T) {
	s := &stub{hold: make(chan struct{}), script: []stubEvent{printed("working\n")}}
	d := against(t, s)
	sess, err := d.Open(context.Background(), harness.Spec{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	err = sess.Follow(ctx, "r1", func(harness.Event) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("follow ended with %v", err)
	}
	if err := sess.Cancel(context.Background(), "r1"); err != nil || s.cancelled != 1 {
		t.Errorf("cancelled %d %v", s.cancelled, err)
	}
}

// A chat goes on in its session, and gets another where the dashboard has
// lost it; a way the dashboard has no agent for is not offered.
func TestSessionsAndWays(t *testing.T) {
	s := &stub{agents: []string{"chat_agent", "execution_agent"}}
	d := against(t, s)
	if n := len(d.Info().Agents); n != len(ways) {
		t.Errorf("%d ways before the dashboard is asked", n)
	}
	ctx := context.Background()
	one, err := d.Open(ctx, harness.Spec{Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := d.Open(ctx, harness.Spec{Session: one.ID()}); err != nil || again.ID() != one.ID() {
		t.Errorf("again %v %v", again, err)
	}
	if other, err := d.Open(ctx, harness.Spec{Session: "lost"}); err != nil || other.ID() == "lost" || other.ID() == one.ID() {
		t.Errorf("a lost session: %v %v", other, err)
	}
	var ids []string
	for _, a := range d.Info().Agents {
		ids = append(ids, a.ID)
	}
	if !slices.Equal(ids, []string{"chat", "execute", "research"}) {
		t.Errorf("ways %v", ids)
	}
}

// A dashboard that refuses the token, or is not there, is said so.
func TestADashboardThatDoesNotAnswer(t *testing.T) {
	srv := httptest.NewServer(&stub{bearer: "right", agents: allAgents})
	defer srv.Close()
	for addr, want := range map[string]string{srv.URL: "refused the Studio's token", "http://127.0.0.1:1": "did not answer"} {
		d := New(t.TempDir(), func() Config { return Config{Dashboard: addr, Bearer: "wrong"} }, nil, slog.New(slog.DiscardHandler))
		if _, err := d.Check(context.Background()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

// The setting runs no program but ursa-dashboard.
func TestTheSettingNamesOnlyUrsasCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	if bin, why := find(""); bin != "" || !strings.Contains(why, "not installed") {
		t.Errorf("find: %q %q", bin, why)
	}
	if runtime.GOOS == "windows" {
		t.Skip("needs an executable")
	}
	cmd := filepath.Join(dir, "ursa", "venv", "bin", "ursa-dashboard")
	_ = os.MkdirAll(filepath.Dir(cmd), 0o755)
	_ = os.WriteFile(cmd, []byte("#!/bin/sh\n"), 0o755)
	for _, set := range []string{"", cmd, "~/ursa/venv/bin/ursa-dashboard"} {
		if bin, why := find(set); bin != cmd {
			t.Errorf("find(%q): %q %q", set, bin, why)
		}
	}
	for _, set := range []string{"/bin/sh", "sh -c ursa-dashboard x", "/opt/none/ursa-dashboard"} {
		if bin, why := find(set); bin != "" || why == "" {
			t.Errorf("find(%q): %q %q", set, bin, why)
		}
	}
}

// What URSA runs sees none of the Studio's secrets.
func TestCleanEnv(t *testing.T) {
	got := cleanEnv([]string{"PATH=/bin", "PW_API_KEY=k", "MY_TOKEN=t", "DB_PASSWORD=p", "PYTHONPATH=/x", "URSA_DASHBOARD_MODE=remote", "LANG=C"})
	if !slices.Equal(got, []string{"PATH=/bin", "LANG=C"}) {
		t.Errorf("%v", got)
	}
}

// Where the calls show as cards of their own, the lines about them are left
// out, with what they ran, which goes on past a terminal's width.
func TestProgress(t *testing.T) {
	out := "─── Planner ───\n⚙️ Step one\n⚙️ Step one\n▶ run_command python x.py\n  and more of it\nstill more\n💡 Done\n╭──╮\n│ x │\n"
	all := progress{}
	if got := all.add(out); !slices.Equal(got, []string{"Planner", "⚙️ Step one", "▶ run_command python x.py", "💡 Done"}) {
		t.Errorf("%q", got)
	}
	p := progress{tools: true}
	if got := p.add(out + "tail"); !slices.Equal(got, []string{"Planner", "⚙️ Step one", "💡 Done"}) {
		t.Errorf("%q", got)
	}
	if got := p.rest(); !slices.Equal(got, []string{"tail"}) {
		t.Errorf("the last line %q", got)
	}
}

// TestMain is also the dashboard TestTheStudiosOwnDashboard starts.
func TestMain(m *testing.M) {
	if os.Getenv("URSA_TEST_STUB") == "" {
		os.Exit(m.Run())
	}
	port := ""
	for i, a := range os.Args {
		if a == "--port" {
			port = os.Args[i+1]
		}
	}
	s := &stub{bearer: os.Getenv("URSA_DASHBOARD_TOKEN"), agents: allAgents, script: []stubEvent{
		answered(strings.Join([]string{os.Getenv(modelKeyEnv), os.Getenv("PW_API_KEY"), os.Getenv("URSA_DASHBOARD_MODE")}, "|"), "info"), ended("succeeded")}}
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println(http.Serve(l, s))
}

// The Studio starts its own dashboard with a token and the relay's key, and
// none of its own secrets; one for every chat; and it ends with the Studio.
func TestTheStudiosOwnDashboard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "ursa-dashboard")
	_ = os.WriteFile(bin, []byte("#!/bin/sh\nURSA_TEST_STUB=1 exec '"+self+"' \"$@\"\n"), 0o755)
	t.Setenv("PW_API_KEY", "the person's own")
	state := filepath.Join(dir, "state")
	d := New(state, func() Config { return Config{Dashboard: bin} }, func() (string, error) { return "relay-key", nil }, slog.New(slog.DiscardHandler))
	defer d.Stop()
	if !d.Relays() || d.Unavailable() != "" {
		t.Fatalf("relays %v, unavailable %q", d.Relays(), d.Unavailable())
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := d.Check(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	r := d.svc.live()
	if r == nil {
		t.Fatal("no dashboard runs")
	}
	if _, got := turn(t, d, "chat"); len(got) != 1 || got[0].Text != "relay-key||remote" {
		t.Errorf("its environment: %+v", got)
	}
	// Nobody reaches it without the token.
	if res, err := http.Get(r.c.base + "/agents"); err != nil || res.StatusCode != 401 {
		t.Errorf("without the token: %v %v", res, err)
	}
	if st, err := os.Stat(state); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("its folder: %v %v", st, err)
	}
	if d.svc.live() != r {
		t.Error("another dashboard was started")
	}
	d.Stop()
	select {
	case <-r.gone:
	case <-time.After(5 * time.Second):
		t.Error("it runs on")
	}
}

// One that ends as it starts says why.
func TestADashboardThatDoesNotStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	bin := filepath.Join(t.TempDir(), "ursa-dashboard")
	_ = os.WriteFile(bin, []byte("#!/bin/sh\necho 'No module named fastapi'\nexit 1\n"), 0o755)
	d := New(t.TempDir(), func() Config { return Config{Dashboard: bin} }, func() (string, error) { return "k", nil }, slog.New(slog.DiscardHandler))
	if _, err := d.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "No module named fastapi") {
		t.Errorf("%v", err)
	}
}
