package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/harness"
	"github.com/parallelworks/activate-studio/server-go/internal/harness/ursa"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// What answers a chat's message is one of its engines: the Studio assistant
// (stream.go), pw code (pwcodechat.go), or an outside harness, a program of
// its own that the Studio drives through internal/harness. The first two
// have paths of their own; every outside harness answers through this file,
// which knows none of them by name but where they are listed (New).
//
// An outside harness gets a session for each chat, the Studio's model relay
// (harnessmodel.go) and the Studio's tools that only read, by MCP: it asks
// no one before it acts, so it gets none that change anything. Its turn
// runs as the Studio assistant's reply does (liveturn.go): on past the page
// that asked, until it ends or is stopped.

// harnessEntry is an outside harness this Studio may offer.
type harnessEntry struct {
	h harness.Harness
	// on: its preview is switched on. One that is off is not mentioned.
	on func() bool
}

// outsideHarnesses are the harnesses the Studio has a driver for. Another
// is added here, with its setting.
func (m *Module) outsideHarnesses() []harnessEntry {
	return []harnessEntry{{
		h: ursa.New(filepath.Join(m.A.Cfg.IndexBase, "harness", ursa.ID), func() ursa.Config {
			return ursa.Config{Dashboard: m.eff().UrsaDashboard, Bearer: os.Getenv("URSA_DASHBOARD_TOKEN")}
		}, func() (string, error) { return m.issueHarnessKey(ursa.ID) }, m.A.Log),
		on: func() bool { return m.eff().UrsaPreview },
	}}
}

// harnessNamed is the outside harness id, where it is switched on.
func (m *Module) harnessNamed(id string) harness.Harness {
	for _, e := range m.harnesses {
		if e.h.Info().ID == id && e.on() {
			return e.h
		}
	}
	return nil
}

// harnessWhy says why h cannot answer the person u, "" when it can.
func (m *Module) harnessWhy(u *auth.User, h harness.Harness) string {
	if why := m.harnessBars(u, h.Info().Name); why != "" {
		return why
	}
	return h.Unavailable()
}

// harnessBars says why u may not use an outside harness here, "" when they
// may. One runs its commands as the Studio's own account, so on a Studio
// with sign-in only the person that account is (mainlib.Owner) may.
func (m *Module) harnessBars(u *auth.User, name string) string {
	if !m.A.Cfg.AuthEnabled() {
		return ""
	}
	if u != nil && mainlib.Owner(mainlib.Person{AuthEnabled: true, ID: u.ID, Username: u.Username}) {
		return ""
	}
	owner := mainlib.RunsAs()
	if owner == "" {
		return name + " runs commands as this Studio's own account, so where people sign in only the person the Studio runs as may use it, and this Studio does not say who that is (PW_USER)."
	}
	as := "you are not signed in"
	if u != nil {
		as = "you are signed in as " + u.Username
	}
	return name + " runs commands as this Studio's own account, so only " + owner + ", whom the Studio runs as, may use it; " + as + "."
}

// harnessGone says why the outside harness that answers a chat does not
// now answer r's person, in a sentence, "" when it does.
func (m *Module) harnessGone(r *http.Request, id string) string {
	for _, e := range m.harnesses {
		if in := e.h.Info(); in.ID == id {
			if !e.on() {
				return in.Name + " is switched off in [Settings, Feature previews](#view=settings:previews?" + engineNoteMark + ")."
			}
			return m.harnessWhy(user(r), e.h)
		}
	}
	return "What answered this chat is not on this Studio."
}

// harnessList is the outside harnesses for the chat's menu, as r's person
// may use them.
func (m *Module) harnessList(r *http.Request) []any {
	out := []any{}
	for _, e := range m.harnesses {
		if !e.on() {
			continue
		}
		in := e.h.Info()
		var reason any
		if why := m.harnessWhy(user(r), e.h); why != "" {
			reason = why
		}
		out = append(out, reqbody.O("id", in.ID, "name", in.Name, "hint", in.Hint, "agents", in.Agents, "reason", reason, "picksModel", e.h.Relays()))
	}
	return out
}

// stopHarnesses ends what the harnesses run, all of them or those switched
// off.
func (m *Module) stopHarnesses(all bool) {
	for _, e := range m.harnesses {
		if all || !e.on() {
			e.h.Stop()
		}
	}
}

// harnessRoutes: the relay, and Settings' check of a harness.
func (m *Module) harnessRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	h("POST /api/harness/{id}/v1/chat/completions", m.harnessModel)
	h("POST /api/harness/{id}/check", func(w http.ResponseWriter, r *http.Request) error {
		hh := m.harnessNamed(r.PathValue("id"))
		if hh == nil {
			return apierr.New(404, "this Studio offers no such harness; switch its preview on in Settings, Feature previews")
		}
		if why := m.harnessWhy(user(r), hh); why != "" {
			return reqbody.OK(w, reqbody.O("ok", false, "detail", why))
		}
		where, err := hh.Check(r.Context())
		if err != nil {
			return reqbody.OK(w, reqbody.O("ok", false, "detail", err.Error()))
		}
		return reqbody.OK(w, reqbody.O("ok", true, "detail", where))
	})
	// Each harness ends in a goroutine of its own, started with the other
	// stop hooks; its own stop bounds it (5 s for URSA's dashboard).
	var ending sync.WaitGroup
	m.A.OnStopWait("outside harnesses", func() int {
		for _, e := range m.harnesses {
			ending.Go(e.h.Stop)
		}
		return 0
	}, ending.Wait)
	m.A.OnStart("outside harnesses", func(ctx context.Context) {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// Not while the settings file is not read: what it says is
				// not known, and a running chat is not ended for it.
				if !m.A.Settings.Closed() {
					m.stopHarnesses(false)
				}
			}
		}
	})
}

// answerHarness answers a message with an outside harness, and stores the
// reply in the conversation.
func (m *Module) answerHarness(r *http.Request, res *sseWriter, body *streamBody, convID, model string, h harness.Harness) error {
	ctx, in := r.Context(), h.Info()
	// The engine was chosen by this rule too; here nothing gets past it.
	if why := m.harnessBars(user(r), in.Name); why != "" {
		m.keepRefused(r, convID, body, why, false)
		res.event("error", reqbody.O("message", why, "kind", "harness"))
		return nil
	}
	owner := ""
	if u := user(r); u != nil {
		owner = u.Username
	}
	// The person's messages this turn brings are kept, and go to the
	// harness as one message, in their order a blank line apart.
	own, kept := m.recordTurn(r, convID, body, owner)
	// Refused before the harness has the turn: its messages are kept as
	// not sent, with Retry.
	fail := func(msg, kind string) error {
		m.markRefused(convID, deref(body.UserMessageID), kept, msg, false)
		res.event("error", reqbody.O("message", msg, "kind", kind))
		return nil
	}
	content, _, with := m.together(convID, deref(body.UserMessageID), own, kept)
	turnIDs := append(with, deref(body.UserMessageID))
	if strings.TrimSpace(content) == "" {
		return fail("There is no message for "+in.Name+" to answer.", "harness")
	}
	c := m.Conv.Get(convID)
	if c == nil {
		return fail("The conversation is gone.", "harness")
	}
	if h.Relays() {
		if strings.TrimSpace(model) == "" {
			return fail("Choose a model under the message box: "+in.Name+" runs on it.", "harness")
		}
		if m.cred(r) == nil {
			m.refreshAccess(r, 15000)
		}
		if cred := m.cred(r); m.personalRequired(cred) || m.deploymentModelsKey() == "" && cred == nil && !m.LLM.SidecarConfigured() {
			return fail(m.noCredential(r), "credential")
		}
	}
	link := &conversations.HarnessLink{ID: in.ID}
	if c.Harness != nil && c.Harness.ID == in.ID {
		l := *c.Harness
		link = &l
	}
	if body.HarnessAgent != nil {
		link.Agent = *body.HarnessAgent
	}
	agent := in.Agents[0]
	for _, a := range in.Agents {
		if a.ID == link.Agent {
			agent = a
		}
	}
	link.Agent = agent.ID
	// What the harness was told last of the Scope, by id (scopetold.go).
	was := m.toldOf(r, link.Library, link.LabelScope, link.ScopeTold, link.ScopeNote)
	scope := m.harnessScope(r, body, link)
	now := m.scopeHeld(r, link.Library, link.LabelScope, scope)
	if err := m.harnessFolder(r, in.ID, convID, content, link); err != nil {
		return fail(in.Name+" has no folder to work in: "+err.Error(), "harness")
	}
	// Each write keeps what another turn of the chat set meanwhile.
	m.Conv.UpdateHarness(convID, in.ID, func(l *conversations.HarnessLink) {
		l.Agent, l.Library, l.LabelScope, l.Tools = link.Agent, link.Library, link.LabelScope, link.Tools
		l.Folder, l.Path = link.Folder, link.Path
	})
	res.event("harness", reqbody.O("conversationId", convID, "id", in.ID, "name", in.Name, "agent", agent.ID))

	t := &harnessTurn{m: m, r: r, res: res, convID: convID, parent: body.UserMessageID, link: link, info: in, started: time.Now(),
		model: model, effort: effortOf(body.Effort), tools: map[string]int{}}
	t.allocation = deref(body.Allocation)
	if body.Allocation == nil {
		t.allocation = os.Getenv("PW_ALLOCATION")
	}
	end := m.harnessTurns.begin(t)
	defer end()

	token, err := m.issueHarnessChatToken(user(r), convID, in.ID)
	if err != nil {
		m.markRefused(convID, deref(body.UserMessageID), kept, "", false)
		return err
	}
	self := m.mcpURLs(false)[0]
	title := firstLine(content, 80)
	if c.Title != nil && *c.Title != "" {
		title = *c.Title
	}
	s, err := h.Open(ctx, harness.Spec{
		Session: link.Session, Title: title, Workspace: link.Folder,
		Model: harness.Model{ID: model, BaseURL: strings.TrimSuffix(self, "/api/mcp") + "/api/harness/" + convID + "/v1"},
		Tools: harness.Tools{URL: self, Bearer: token},
	})
	if err != nil {
		t.failed(ctx, err.Error())
		t.finish(nil)
		return nil
	}
	fresh := s.ID() != link.Session
	if fresh {
		link.Session, link.LastMessage, link.ScopeNote, link.ScopeTold = s.ID(), "", "", nil
		was = nil
	}
	text := m.harnessText(r, c, link, was, now, content, turnIDs, fresh)
	link.ScopeNote, link.ScopeTold = scope, now
	m.Conv.UpdateHarness(convID, in.ID, func(l *conversations.HarnessLink) {
		if fresh {
			l.Session, l.Folder, l.Path, l.LastMessage = link.Session, link.Folder, link.Path, ""
		}
		l.ScopeNote, l.ScopeTold = scope, now
	})

	before, _ := s.Files(ctx)
	turn, err := s.Send(ctx, harness.Message{Text: text, Agent: agent.ID})
	if err == nil {
		// Stop asks the harness first, and the Studio stops following
		// the turn only once it has stopped: a refused Stop leaves the
		// reply running, with its Stop, to be pressed again.
		var told atomic.Bool
		if lt := m.live.get(convID); lt != nil {
			lt.setStopper(func(sctx context.Context) error {
				if err := s.Cancel(sctx, turn); err != nil {
					return errors.New(refusedBy(in.Name, err))
				}
				told.Store(true)
				return nil
			})
		}
		tell := func() {
			if told.Load() {
				return
			}
			cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.Cancel(cctx, turn); err != nil {
				m.A.Log.Warn("an outside harness's turn could not be stopped", "harness", in.ID, "err", err.Error())
			}
		}
		halt := context.AfterFunc(ctx, tell)
		err = s.Follow(ctx, turn, t.handle)
		// Follow may see the Stop and return before ctx starts tell, and
		// halt then keeps it from starting: the harness is told here, or
		// its turn would run on.
		if halt() && ctx.Err() != nil {
			go tell()
		}
	}
	if err != nil {
		t.failed(ctx, err.Error())
	}
	// Also after a Stop: what it wrote by then is there.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	var made []harness.File
	if after, err := s.Files(fctx); err == nil {
		made = harness.Changed(before, after)
	}
	t.finish(made)
	return nil
}

// harnessScope keeps the chat's libraries, labels and tools on the link,
// and says what the harness is told of them.
func (m *Module) harnessScope(r *http.Request, body *streamBody, link *conversations.HarnessLink) string {
	var l conversations.PWCodeLink
	said := m.pwScope(r, body, &l)
	link.Library, link.LabelScope, link.Tools = l.Library, l.LabelScope, l.Tools
	return said
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// harnessFolder gives link the folder its session works in, made where it
// is not there: <harness>/<date>-<the message's first words> in the main
// library, whose files the Studio opens and indexes, or, where the library
// takes none, a folder of the Studio's own.
func (m *Module) harnessFolder(r *http.Request, id, convID, message string, link *conversations.HarnessLink) error {
	if link.Folder != "" {
		mk := func() error { return os.MkdirAll(link.Folder, 0o755) }
		if link.Path != "" {
			mk = func() error {
				// Where r may not reach the shared library, its folder there
				// is not made again (foldergate); otherwise as before.
				if err := m.mainGate(r); err != nil {
					return err
				}
				return reach.MkdirAll(m.kbRoot(), link.Folder, 0o755)
			}
		}
		if err := mk(); err == nil {
			return nil
		}
	}
	if err := mainLibraryWritable(r); err == nil {
		words := strings.FieldsFunc(notSlug.ReplaceAllString(strings.ToLower(message), " "), func(r rune) bool { return r == ' ' })
		name := time.Now().Format("2006-01-02")
		for _, w := range words[:min(len(words), 6)] {
			if len(name)+len(w) > 56 {
				break
			}
			name += "-" + w
		}
		root, err := filepath.Abs(m.kbRoot())
		for n := 1; err == nil && n < 100; n++ {
			rel := id + "/" + name
			if n > 1 {
				rel += "-" + strconv.Itoa(n)
			}
			abs := filepath.Join(root, filepath.FromSlash(rel))
			if reach.MkdirAll(root, filepath.Dir(abs), 0o755) != nil {
				break
			}
			if err := reach.Change(root, abs, func(p string) error { return os.Mkdir(p, 0o755) }); err == nil {
				link.Folder, link.Path = abs, rel
				return nil
			} else if !errors.Is(err, os.ErrExist) {
				break
			}
		}
	}
	abs, err := filepath.Abs(filepath.Join(m.A.Cfg.IndexBase, "harness", id, "work", notSlug.ReplaceAllString(strings.ToLower(convID), "-")))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return err
	}
	link.Folder, link.Path = abs, ""
	return nil
}

// harnessText is the message as the harness gets it: what the Studio is, to
// a new session; what it is told of the chat's Scope, told was last (nil:
// nothing, a new session) and now (scopeToTell); the turns it has not
// seen; and what the person wrote.
func (m *Module) harnessText(r *http.Request, c *conversations.Conversation, link *conversations.HarnessLink, was, now *conversations.ScopeTold, content string, turnIDs []string, fresh bool) string {
	var b strings.Builder
	if fresh {
		if in := m.mcpInstructions(m.harnessTools(r), true, true); in != "" {
			b.WriteString(in + "\nSave the files you make in your workspace; the person opens them in the Studio.\n\n")
		}
		if note := strings.TrimSpace(sessionClosedNote(r)); note != "" {
			b.WriteString(note + "\n\n")
		}
	}
	if words := harnessScopeWords(was, now, link); words != "" {
		b.WriteString(words + "\n\n")
	}
	before := contextBetween(c, forHarness, link.LastMessage, "", turnIDs...)
	if before == "" && b.Len() > 0 {
		before = "The person's message:\n\n"
	}
	conv := ""
	if c != nil {
		conv = c.ID
	}
	return b.String() + before + content + m.linkedNote(r, conv, content)
}

// harnessScopeWords is what a harness's session told was is told of its
// chat's Scope now (scopeToTell), "" for nothing.
func harnessScopeWords(was, now *conversations.ScopeTold, link *conversations.HarnessLink) string {
	kind, scope := scopeToTell(was, now)
	switch {
	case kind != tellChanged:
	case scope == "":
		return "The person no longer limits this conversation to some of the libraries or labels."
	case link.LastMessage != "":
		// A change in a chat the harness has answered in (scopeChanged).
		scope += " " + scopeChangeRule
	}
	if lifted := scopeLifted(was, now); kind == tellChanged && lifted != "" {
		scope = "The person lifted a limit: " + lifted + " " + scope
	}
	return scope
}

// harnessTools are the Studio's tools an outside harness gets: those that
// only read, less the skills, which are written for the Studio assistant.
func (m *Module) harnessTools(r *http.Request) []ToolSpec {
	var out []ToolSpec
	for _, s := range m.chatTools(r, false) {
		if chatReadTools[s.Name] && s.Name != "use_skill" {
			out = append(out, s)
		}
	}
	return out
}

// harnessToolCtx is the context an outside harness's tool call runs in, as
// chatToolCtx is a pw code chat's.
func (m *Module) harnessToolCtx(r *http.Request, tok *chatToken) (ToolCtx, *conversations.PWCodeLink) {
	tc, _ := m.chatToolCtx(r, tok.Conv)
	tc.Library, tc.LabelScope, tc.Model = nil, nil, nil
	link := &conversations.PWCodeLink{}
	if c := m.Conv.Get(tok.Conv); c != nil && c.Harness != nil && c.Harness.ID == tok.Harness {
		tc.Library, tc.LabelScope = m.leftOut(r, c.Harness.Library), c.Harness.LabelScope
		link.Tools = c.Harness.Tools
	}
	return tc, link
}

// harnessTurns is the turns running now, by conversation.
type harnessTurns struct {
	mu    sync.Mutex
	turns map[string]*harnessTurn
}

func (l *harnessTurns) begin(t *harnessTurn) (end func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.turns == nil {
		l.turns = map[string]*harnessTurn{}
	}
	l.turns[t.convID] = t
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.turns[t.convID] == t {
			delete(l.turns, t.convID)
		}
	}
}

func (l *harnessTurns) get(convID string) *harnessTurn {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.turns[convID]
}

// harnessTurn is one turn of an outside harness.
type harnessTurn struct {
	m      *Module
	r      *http.Request
	res    *sseWriter
	convID string
	parent *string
	link   *conversations.HarnessLink
	info   harness.Info
	// model, allocation and effort are what the turn's model calls go out
	// with (harnessmodel.go).
	model, allocation, effort string
	started                   time.Time

	mu        sync.Mutex
	content   strings.Builder
	reasoning strings.Builder
	parts     []conversations.Part
	// tools is each tool call's place in parts.
	tools map[string]int
	// why is why it ended without an answer; stopped, that the person
	// stopped it.
	why     string
	stopped bool
	// ended: the server's stop ended it (stopreplies.go).
	ended *studioStop
}

func (t *harnessTurn) handle(ev harness.Event) {
	switch ev.Kind {
	case harness.Text:
		t.say(t.ownLinks(ev.Text))
	case harness.Progress:
		t.progress(ev.Text)
	case harness.ToolCall:
		t.call(ev.CallID, ev.Tool, ev.Args)
	case harness.ToolResult:
		t.result(ev.CallID, ev.Text, ev.Bad)
	case harness.Failed:
		t.failed(t.r.Context(), ev.Text)
	}
}

func (t *harnessTurn) say(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.content.WriteString(s)
	t.res.event("content", reqbody.O("text", s))
}

// progress is a line on what it is doing, shown with its reasoning.
func (t *harnessTurn) progress(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.reasoning.Len() > 0 {
		s = "\n" + s
	}
	t.reasoning.WriteString(s)
	t.res.event("reasoning", reqbody.O("text", s))
}

func (t *harnessTurn) call(id, name, args string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.tools[id]; ok || id == "" {
		return
	}
	t.tools[id] = len(t.parts)
	t.parts = append(t.parts, conversations.Part{Kind: "tool_call", ID: id, Name: name, Args: args, Status: "running"})
	t.res.event("tool", reqbody.O("phase", "call", "id", id, "name", name, "args", args))
}

// resultLead is the empty heading a command's output comes under.
var resultLead = regexp.MustCompile(`^\s*(?:STDOUT:\s*(?:STDERR:\s*)?)`)

// result settles a call the turn made, once.
func (t *harnessTurn) result(id, text string, bad bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	i, ok := t.tools[id]
	if !ok || t.parts[i].Status != "running" {
		return
	}
	p := &t.parts[i]
	p.Status = "ok"
	if bad {
		p.Status = "error"
	}
	// Without the Studio's words above a tool's answer (tooltold.go).
	text = resultLead.ReplaceAllString(t.m.cutAnswer(text), "")
	p.Result = sp(sliceRunes(text, 4000))
	t.res.event("tool", reqbody.O("phase", "result", "id", id, "name", p.Name, "summary", firstLine(text, 160), "error", bad))
}

// failed keeps why the turn did not finish; one whose context ended was
// stopped.
func (t *harnessTurn) failed(ctx context.Context, why string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		t.stopped = true
		t.ended = stopOf(ctx)
	case ctx.Err() != nil:
		t.why = "it ran past " + replyLimit.String()
	case t.why == "":
		t.why = why
	}
}

// linkRe is a Markdown link to a file, through the Studio or by its path.
var linkRe = regexp.MustCompile(`\]\(((?:#open=file:)?)([^()\s#?&]+)\)`)

// ownLinks makes the links an answer gives to the files in the turn's
// folder open them: a model names them as it knows them, by their path in
// the folder or on this computer, and the Studio's links are paths in the
// library.
func (t *harnessTurn) ownLinks(s string) string {
	if t.link.Path == "" {
		return s
	}
	return linkRe.ReplaceAllStringFunc(s, func(l string) string {
		m := linkRe.FindStringSubmatch(l)
		p, err := url.PathUnescape(m[2])
		if err != nil || strings.Contains(p, "://") {
			return l
		}
		p = strings.TrimPrefix(strings.TrimPrefix(p, t.link.Folder+"/"), "./")
		if !filepath.IsLocal(filepath.FromSlash(p)) {
			return l
		}
		there := func(dir string) bool {
			st, err := reach.Stat(dir, filepath.Join(dir, filepath.FromSlash(p)))
			return err == nil && st.Mode().IsRegular()
		}
		// A path that is a file of the library's already says where it is.
		if !there(t.link.Folder) || m[1] != "" && there(t.m.kbRoot()) {
			return l
		}
		return "](" + OpenTarget(t.link.Path+"/"+p, "", "") + ")"
	})
}

// harnessFilesShown is how many of the files a turn made its reply links.
const harnessFilesShown = 20

// files is the end of a reply: the files the turn made, as links that open
// them in the Library.
func (t *harnessTurn) files(made []harness.File) string {
	if len(made) == 0 {
		return ""
	}
	slices.SortFunc(made, func(a, b harness.File) int { return strings.Compare(a.Path, b.Path) })
	var b strings.Builder
	b.WriteString("\n\n**Files**\n")
	if t.link.Path == "" {
		b.WriteString("\nIn `" + t.link.Folder + "`:\n")
	}
	for i, f := range made {
		if i == harnessFilesShown {
			fmt.Fprintf(&b, "\nand %d more.", len(made)-i)
			break
		}
		if t.link.Path != "" {
			b.WriteString("\n- " + citeLink(f.Path, t.link.Path+"/"+f.Path, "", ""))
		} else {
			b.WriteString("\n- `" + f.Path + "`")
		}
	}
	return b.String()
}

// finish ends the reply, and stores it.
func (t *harnessTurn) finish(made []harness.File) {
	m := t.m
	end := ""
	t.mu.Lock()
	switch said := t.content.Len() > 0; {
	case t.stopped && !said:
		end = "Stopped."
	case t.why != "":
		end = t.info.Name + " did not finish this reply: " + t.why
		if said {
			end = "\n\n" + end
		}
		m.A.Log.Warn("an outside harness's turn did not finish", "harness", t.info.ID, "conversation", t.convID, "why", t.why)
	case !said:
		end = t.info.Name + " ended without an answer."
	}
	t.mu.Unlock()
	if end += t.files(made); end != "" {
		t.say(end)
	}
	if t.link.Path != "" {
		if len(made) > 0 && kb.Default != nil {
			dir, ix, ctx := t.link.Path, kb.Default.Files.Indexer, context.WithoutCancel(t.r.Context())
			go func() { _, _ = kb.ReindexForDir(ctx, ix, dir) }()
		} else if abs, err := filepath.Abs(filepath.Join(m.kbRoot(), filepath.FromSlash(t.link.Path))); err == nil && abs == t.link.Folder {
			// A chat that has made no files leaves no folder in the library.
			_ = reach.Change(m.kbRoot(), abs, os.Remove)
			_ = reach.Change(m.kbRoot(), filepath.Dir(abs), os.Remove)
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	calls := 0
	for i := range t.parts {
		if t.parts[i].Status == "running" {
			// The turn ended with no more calls to its model, so what the
			// last of its tools said went unseen.
			t.parts[i].Status = "ok"
			if t.stopped || t.why != "" {
				t.parts[i].Status = "error"
			}
			t.res.event("tool", reqbody.O("phase", "result", "id", t.parts[i].ID, "name", t.parts[i].Name, "summary", "", "error", t.parts[i].Status == "error"))
		}
		calls++
	}
	shown := t.info.Name
	if t.model != "" {
		shown += " · " + lastSeg(t.model)
	}
	if t.reasoning.Len() == 0 && calls > 0 {
		s := "s"
		if calls == 1 {
			s = ""
		}
		line := fmt.Sprintf("%s ran %d tool call%s%s.", t.info.Name, calls, s, tookWords(time.Since(t.started)))
		t.reasoning.WriteString(line)
		t.res.event("reasoning", reqbody.O("text", line))
	}
	took := float64(time.Since(t.started).Milliseconds())
	reason := "stop"
	content := t.content.String()
	if t.stopped {
		reason = "stopped"
	}
	if t.stopped && t.ended != nil {
		reason, content = t.ended.reason(), withNotice(content, t.ended)
	}
	id := harnessReplyPrefix + strconv.FormatInt(time.Now().UnixMilli(), 10)
	m.Conv.RecordAssistantTurn(t.convID, conversations.Message{
		ID: id, Role: "assistant", Content: sp(content), ParentID: t.parent, Timestamp: nowISO(),
		Model: sp(shown), HasModel: true, Reasoning: t.reasoning.String(), ReasoningDuration: &took, Parts: t.parts, FinishReason: reason,
	})
	m.Conv.UpdateHarness(t.convID, t.info.ID, func(l *conversations.HarnessLink) {
		// The chat may have another session by now, which did not say this.
		if l.Session == t.link.Session {
			l.LastMessage = id
		}
	})
	t.res.event("done", reqbody.O("content", content, "finishReason", reason, "model", shown, "messageId", id))
	t.res.end()
}

// harnessReplyPrefix starts the id of a reply an outside harness gave.
const harnessReplyPrefix = "hns-"
