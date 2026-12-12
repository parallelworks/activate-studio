// Package ursa drives URSA (the ursa-ai package on PyPI), a Python agent
// harness for scientific work, as a harness for the Studio's chats, through
// the API of its dashboard.
//
// The Studio starts one dashboard (service.go), on this computer's loopback
// with a bearer token made at each start, keeps its state under the Studio's
// own, and gives each chat a session there. A session's model is the
// Studio's relay, so URSA holds no key of the person's, and its tools
// include the Studio's MCP server. The setting may instead name the address
// of a dashboard someone else runs, whose model is then its own.
package ursa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/harness"
)

// ID is the harness's id, the engine a chat keeps.
const ID = "ursa"

// way is one of the ways of working the chat's menu offers: an agent of
// the dashboard's, and what it is started with.
type way struct {
	harness.Agent
	agent string
	web   bool
}

var ways = []way{
	{harness.Agent{ID: "chat", Name: "Chat", Hint: "Answers, reads and writes files, and runs commands."}, "chat_agent", false},
	{harness.Agent{ID: "execute", Name: "Execute", Hint: "Writes and runs code until a review of its own says the work is done."}, "execution_agent", false},
	{harness.Agent{ID: "plan", Name: "Plan and execute", Hint: "Plans the work in steps, then runs each."}, "planning_executor_workflow", false},
	{harness.Agent{ID: "research", Name: "Research", Hint: "Also searches the web, arXiv and OSTI."}, "chat_agent", true},
	{harness.Agent{ID: "hypothesize", Name: "Hypothesize", Hint: "Proposes explanations, argues against each, and keeps the best."}, "hypothesizer_agent", false},
	{harness.Agent{ID: "symposium", Name: "Hypothesis symposium", Hint: "Several agents each test an explanation and review the others."}, "hypothesis_symposium_agent", true},
}

func wayOf(id string) way {
	for _, w := range ways {
		if w.ID == id {
			return w
		}
	}
	return ways[0]
}

// Config is what the Studio's settings say of URSA now.
type Config struct {
	// Dashboard is the ursa-dashboard command, or the address of one that
	// runs already; "" finds the command.
	Dashboard string
	// Bearer is the token of a dashboard named by its address.
	Bearer string
}

// Driver is the URSA harness.
type Driver struct {
	config func() Config
	svc    *service

	mu sync.Mutex
	// ids are the ids of ways this dashboard has no agent for, once it has
	// said which it has.
	missing map[string]bool
}

// New is a driver whose dashboard keeps its state under dir, and takes
// modelKey's answer as the key of the model it is given.
func New(dir string, config func() Config, modelKey func() (string, error), log *slog.Logger) *Driver {
	return &Driver{config: config, svc: newService(dir, modelKey, log)}
}

// Info is URSA for the chat's menu.
func (d *Driver) Info() harness.Info {
	in := harness.Info{ID: ID, Name: "URSA",
		Hint: "A scientific agent harness: plans, writes and runs code in this chat's folder, and searches these libraries. It does not ask before it acts."}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, w := range ways {
		if !d.missing[w.ID] {
			in.Agents = append(in.Agents, w.Agent)
		}
	}
	return in
}

// remote is the address of a dashboard the setting names, "" for one the
// Studio starts.
func (d *Driver) remote() string {
	if a := strings.TrimRight(d.config().Dashboard, "/"); isAddress(a) {
		return a
	}
	return ""
}

func isAddress(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// Relays: a dashboard the Studio started runs on the model it is given.
func (d *Driver) Relays() bool { return d.remote() == "" }

// Unavailable says why URSA cannot answer here.
func (d *Driver) Unavailable() string {
	if d.remote() != "" {
		return ""
	}
	_, why := find(d.config().Dashboard)
	return why
}

// connect is the dashboard's client, started where it is the Studio's.
func (d *Driver) connect(ctx context.Context) (*client, error) {
	cfg := d.config()
	if a := d.remote(); a != "" {
		d.svc.stop()
		return newClient(a, cfg.Bearer), nil
	}
	bin, why := find(cfg.Dashboard)
	if why != "" {
		return nil, errors.New(why)
	}
	return d.svc.client(ctx, bin)
}

// Check starts the dashboard, and says what it has: the command or address,
// and how many of the ways it offers.
func (d *Driver) Check(ctx context.Context) (where string, err error) {
	c, err := d.connect(ctx)
	if err != nil {
		return "", err
	}
	if err := d.learn(ctx, c); err != nil {
		return "", err
	}
	if a := d.remote(); a != "" {
		return a, nil
	}
	bin, _ := find(d.config().Dashboard)
	return bin, nil
}

// learn leaves out the ways a dashboard has no agent for.
func (d *Driver) learn(ctx context.Context, c *client) error {
	ids, err := c.agents(ctx)
	if err != nil {
		return unreached(err)
	}
	has := map[string]bool{}
	for _, id := range ids {
		has[id] = true
	}
	missing := map[string]bool{}
	for _, w := range ways {
		if !has[w.agent] {
			missing[w.ID] = true
		}
	}
	d.mu.Lock()
	d.missing = missing
	d.mu.Unlock()
	return nil
}

// Stop ends the dashboard the Studio started.
func (d *Driver) Stop() { d.svc.stop() }

// unreached is err in words for the person, where the dashboard did not
// answer.
func unreached(err error) error {
	var re *refusedError
	if errors.As(err, &re) {
		if re.status == 401 || re.status == 403 {
			return errors.New("URSA's dashboard refused the Studio's token.")
		}
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("URSA's dashboard did not answer: %w", err)
}

// Open opens a session.
func (d *Driver) Open(ctx context.Context, s harness.Spec) (harness.Session, error) {
	c, err := d.connect(ctx)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	known := d.missing != nil
	d.mu.Unlock()
	if !known {
		if err := d.learn(ctx, c); err != nil {
			return nil, err
		}
	}
	id, err := c.open(ctx, s.Session, ways[0].agent, s.Title, s.Workspace)
	if err != nil {
		return nil, unreached(err)
	}
	patch := map[string]any{}
	relays := d.Relays()
	if relays {
		patch["llm"] = map[string]any{
			"model": s.Model.ID, "base_url": s.Model.BaseURL, "credential_source": "environment", "api_key_env": modelKeyEnv,
			// The relay is an OpenAI-compatible endpoint, whatever the
			// model's id begins with.
			"model_kwargs": map[string]any{"model_provider": "openai", "use_responses_api": false},
		}
	}
	if s.Tools.URL != "" {
		patch["mcp"] = map[string]any{"enabled": true, "servers": map[string]any{"studio": map[string]any{
			"transport": "streamable_http", "url": s.Tools.URL, "headers": map[string]any{"Authorization": "Bearer " + s.Tools.Bearer},
		}}}
	}
	if len(patch) > 0 {
		if err := c.patch(ctx, id, patch); err != nil {
			return nil, unreached(err)
		}
	}
	return &session{c: c, id: id, relays: relays, workspace: s.Workspace}, nil
}

type session struct {
	c      *client
	id     string
	relays bool
	// workspace is the folder it works in.
	workspace string
}

func (s *session) ID() string { return s.id }

func (s *session) Send(ctx context.Context, m harness.Message) (string, error) {
	w := wayOf(m.Agent)
	init := map[string]any{"enable_metrics": false}
	if w.web {
		init["use_web"] = true
	}
	run, err := s.c.send(ctx, s.id, m.Text, w.agent, init)
	if err != nil {
		return "", unreached(err)
	}
	return run, nil
}

func (s *session) Cancel(ctx context.Context, turn string) error { return s.c.cancel(ctx, turn) }

func (s *session) Files(ctx context.Context) ([]harness.File, error) { return s.c.files(ctx, s.id) }

// follows is how many times a run's events are asked for again when they
// stop before the run has ended.
const follows = 5

// Follow passes on a run's events. The dashboard runs an agent as a
// program of its own and knows only what it prints and its answer, which
// comes whole at the end.
func (s *session) Follow(ctx context.Context, turn string, on func(harness.Event)) error {
	defer s.tidy()
	f := &follower{s: s, turn: turn, on: on, progress: progress{tools: s.relays}}
	var seq int64
	for try := 0; ; try++ {
		last := seq
		var err error
		seq, err = s.c.follow(ctx, turn, seq, func(ev event) { f.handle(ctx, ev) })
		if f.ended {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if seq > last {
			try = 0
		}
		if try >= follows {
			if err == nil {
				err = errors.New("the run's events ended before it did")
			}
			return unreached(err)
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// tidy takes what an agent kept for itself while it ran out of the folder,
// which the person sees. Each run starts from the session's messages, so
// none of it is read again.
func (s *session) tidy() {
	if !filepath.IsAbs(s.workspace) {
		return
	}
	for _, name := range []string{"graph_store.sqlite", "graph_store.sqlite-wal", "graph_store.sqlite-shm", "graph_store.sqlite-journal"} {
		_ = os.Remove(filepath.Join(s.workspace, name))
	}
}

type follower struct {
	s        *session
	turn     string
	on       func(harness.Event)
	progress progress
	answered bool
	ended    bool
	// failed is what a failed run gave in place of an answer.
	failed string
}

func (f *follower) say(lines []string) {
	for _, l := range lines {
		f.on(harness.Event{Kind: harness.Progress, Text: l})
	}
}

func (f *follower) handle(ctx context.Context, ev event) {
	switch ev.Type {
	case "log":
		var p struct {
			Stream string `json:"stream"`
			Text   string `json:"text"`
		}
		// What it prints to stderr is its libraries' warnings.
		if json.Unmarshal(ev.Payload, &p) == nil && p.Stream != "stderr" {
			f.say(f.progress.add(p.Text))
		}
	case "final_output":
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		f.say(f.progress.rest())
		if text := strings.TrimSpace(p.Text); text != "" {
			if why, bad := failure(text, ev.Level); bad {
				f.failed = why
			} else {
				f.answered = true
				f.on(harness.Event{Kind: harness.Text, Text: text})
			}
		}
	case "state_change":
		var p struct {
			To string `json:"to"`
		}
		_ = json.Unmarshal(ev.Payload, &p)
		switch p.To {
		case "succeeded", "failed", "cancelled":
		default:
			return
		}
		f.ended = true
		if f.answered {
			return
		}
		why := f.failed
		if why == "" && p.To != "cancelled" {
			why = f.s.c.runError(ctx, f.turn)
		}
		switch {
		case p.To == "cancelled":
			why = "The run was stopped."
		case why == "":
			why = "URSA ended without an answer."
		}
		f.on(harness.Event{Kind: harness.Failed, Text: why})
	}
}

// failure is what a run's output says where it is a failure: one that
// failed, or one whose agent could not reach its model, which it gives as
// its answer.
func failure(text, level string) (string, bool) {
	if why, ok := strings.CutPrefix(text, "Response error "); ok {
		return why, true
	}
	if level == "error" {
		return strings.TrimPrefix(text, "Run failed: "), true
	}
	return "", false
}
