package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
	"github.com/parallelworks/activate-studio/server-go/internal/mcpclient"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// goTools is the tool layer in Go: the catalog, the system prompt, the
// held calls and every tool.
type goTools struct {
	m *Module
}

const mcpSep = mcpclient.Sep

// remoteTools is the MCP client as the catalog reads it.
type remoteTools struct{ c *mcpclient.Client }

func (t remoteTools) ToolSpecs() []ToolSpec {
	var out []ToolSpec
	for _, s := range t.c.ToolSpecs(context.Background()) {
		out = append(out, ToolSpec{Name: s.Name, Description: s.Description, Parameters: s.Parameters})
	}
	return out
}

func (t remoteTools) IsRemoteTool(name string) bool { return t.c.IsRemoteTool(name) }

/* ---- the platform values ---- */

// Platform is the part of internal/platform's *Platform the chat reads, by
// the names it has there; m.Plat is the shared one (platform.Of), and
// tests put a stand-in in its place.
type Platform interface {
	GatewayBase() string
	Origin() string
	PlatformGateway() bool
	CredentialContextName() string
	CLI() string
	EnvironAsDeployment(set map[string]string) []string
}

// pwCLI runs the pw CLI and returns its standard output.
func (m *Module) pwCLI(ctx context.Context, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.Plat.CLI(), args...)
	cmd.Env = m.Plat.EnvironAsDeployment(nil)
	out, err := cmd.Output()
	return string(out), err
}

/* ---- Tools ---- */

func remarshal(in any, out any) {
	b, _ := json.Marshal(in)
	_ = json.Unmarshal(b, out)
}

// readerSet is the reader's switches, nil when none were sent.
func readerSet(raw json.RawMessage) map[string]bool {
	var list []any
	if json.Unmarshal(raw, &list) != nil || list == nil {
		return nil
	}
	set := map[string]bool{}
	for _, x := range list {
		set[reqbody.JSString(x)] = true
	}
	return set
}

func readerFrom(tools []string, has bool) map[string]bool {
	if !has {
		return nil
	}
	set := map[string]bool{}
	for _, t := range tools {
		set[t] = true
	}
	return set
}

func (t goTools) Begin(r *http.Request, in map[string]any) (*Begin, error) {
	m := t.m
	var b struct {
		Used           []json.RawMessage `json:"used"`
		LastUserIdx    *float64          `json:"lastUserIdx"`
		ChangeKey      *string           `json:"changeKey"`
		Owner          *string           `json:"owner"`
		Tools          json.RawMessage   `json:"tools"`
		RecentUserText string            `json:"recentUserText"`
		UsedTools      []string          `json:"usedTools"`
		Agent          any               `json:"agent"`
	}
	remarshal(in, &b)
	last := -1
	if b.LastUserIdx != nil {
		last = int(*b.LastUserIdx)
	}
	out := &Begin{History: []llm.Message{}}
	for i, raw := range b.Used {
		var msg llm.Message
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		var extra struct {
			AttachmentIDs []string `json:"attachment_ids"`
		}
		_ = json.Unmarshal(raw, &extra)
		if msg.Role == "system" || isEarlierToolTraffic(msg) {
			continue
		}
		content := msg.Text()
		if msg.Role == "assistant" {
			// A reply the server's stop ended goes on without its notice
			// (stopreplies.go), and a reply with no words (its tool calls
			// alone, which never go on) is not sent as an empty message,
			// which some providers refuse.
			content = withoutNotice(content)
			if strings.TrimSpace(content) == "" {
				continue
			}
		}
		if i == last && strings.HasPrefix(jsTrim(content), "/") {
			text, listing := m.expandSlashCommand(r, content)
			if listing != nil {
				out.Listing = listing
			} else if text != "" {
				content = text
			}
		}
		if len(extra.AttachmentIDs) > 0 {
			if ctx := m.attachmentContext(r, extra.AttachmentIDs); ctx != "" {
				if content != "" {
					content = content + "\n\n" + ctx
				} else {
					content = ctx
				}
			}
		}
		c := content
		if msg.Role == "user" {
			own := c
			out.LastUser = &llm.Message{Role: "user", Content: &own}
		}
		// Two messages of the person's side by side (a reply left out
		// above, a reply of tool calls alone) go as one, a blank line
		// between, so the turns alternate: some open models' chat
		// templates refuse them otherwise.
		if n := len(out.History); n > 0 && msg.Role == "user" && out.History[n-1].Role == "user" {
			joined := out.History[n-1].Text()
			if joined != "" && c != "" {
				joined += "\n\n"
			}
			joined += c
			out.History[n-1] = llm.Message{Role: "user", Content: &joined}
			continue
		}
		out.History = append(out.History, llm.Message{Role: msg.Role, Content: &c})
	}
	viewer := m.viewerOf(r)
	var username *string
	if u := user(r); u != nil && u.Username != "" {
		username = &u.Username
	}
	out.Viewer = viewer
	out.Changes = m.changesAvailable(viewer, b.ChangeKey, b.Owner, username)
	out.KBChanges = m.kbChangesAvailable(viewer, b.Owner, username)
	out.Platform = m.A.Providers.PlatformAvailable(r, userID(r))
	reader := readerSet(b.Tools)
	groups := initialToolGroups(b.RecentUserText, b.UsedTools)
	for g := range groups {
		if reader != nil && !reader[g] {
			delete(groups, g)
		}
	}
	if !out.Platform {
		for _, g := range PlatformGroups {
			// The agent tools work without a platform where this host is
			// offered as a site, as more_tools allows (toolroutes.go).
			if g == "agents" && m.localAgents() {
				continue
			}
			delete(groups, g)
		}
	}
	out.Groups = groupOrderList(groups)
	agent := ""
	if b.Agent != nil {
		agent = reqbody.JSString(b.Agent)
	}
	if p := m.Ext.AgentPrompt(agent); p != "" {
		out.Persona = &p
	}
	out.System = m.systemPrompt(r.Context(), groups["workflows"] || groups["agents"], out.Platform)
	out.Meta = m.toolMeta()
	return out, nil
}

// toolMeta is what the loop knows about tools by name.
func (m *Module) toolMeta() Meta {
	var names []string
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, s := range activeToolSpecs(m.eff(), m.Ext) {
		add(s.Name)
	}
	meta := Meta{MoreTools: MoreTools, PlatformGroups: PlatformGroups, Groups: map[string][]string{}, GroupOf: map[string]string{}, Labels: map[string]string{}, AsksFirst: []string{}}
	for _, g := range toolGroups {
		meta.GroupOrder = append(meta.GroupOrder, g.ID)
		meta.Groups[g.ID] = g.Names
		for _, n := range g.Names {
			add(n)
		}
	}
	for _, n := range names {
		if g := toolGroupOf(n); g != "" {
			meta.GroupOf[n] = g
		}
		if asksFirst(n) {
			meta.AsksFirst = append(meta.AsksFirst, n)
		}
		meta.Labels[n] = m.toolOptionLabel(n)
	}
	return meta
}

func (t goTools) System(r *http.Request, platform, connected bool) (string, error) {
	return t.m.systemPrompt(r.Context(), platform, connected), nil
}

// offered is whether a tool goes to a reply with this platform and these
// changes.
func offered(n string, platform, changesOK, localAgents bool) bool {
	if localAgents && localAgentTools[n] {
		return true
	}
	if !platform && needsPlatform(n) {
		return false
	}
	if n == launchMonitorTool {
		return changesOK
	}
	if !isPlatformTool(n) {
		return true
	}
	if asksFirst(n) {
		return changesOK
	}
	return platform
}

func (t goTools) Specs(r *http.Request, tools []string, has bool, platform, changesOK bool, groups []string) (*Specs, error) {
	reader := readerFrom(tools, has)
	local := t.m.localAgents()
	var available []ToolSpec
	signedIn := t.m.A.Cfg.AuthEnabled()
	for _, s := range t.m.activeToolSpecsWithRemote() {
		if signedIn && signedInOnlyOff[s.Name] {
			continue
		}
		if readsNoLibrary(r) && libraryTool(s.Name) {
			// A chat that reads no library is offered no tool that reads
			// one (leftout.go).
			continue
		}
		if t.m.readerAllows(s.Name, reader) && offered(s.Name, platform, changesOK, local) {
			available = append(available, s)
		}
	}
	active := map[string]bool{}
	for _, g := range groups {
		active[g] = true
	}
	out := &Specs{Available: []Spec{}, Selected: []Spec{}}
	for _, s := range available {
		out.Available = append(out.Available, s.JSON())
	}
	for _, s := range selectToolSpecs(available, active) {
		out.Selected = append(out.Selected, s.JSON())
	}
	return out, nil
}

func (t goTools) Names(r *http.Request, tools []string, has bool, names []string) (*Names, error) {
	reader := readerFrom(tools, has)
	out := &Names{Allowed: map[string]bool{}, Labels: map[string]string{}, GroupOf: map[string]*string{}, AsksFirst: map[string]bool{}}
	for _, n := range names {
		out.Allowed[n] = t.m.readerAllows(n, reader) && !(readsNoLibrary(r) && libraryTool(n))
		out.Labels[n] = t.m.toolOptionLabel(n)
		if g := toolGroupOf(n); g != "" {
			out.GroupOf[n] = &g
		} else {
			out.GroupOf[n] = nil
		}
		out.AsksFirst[n] = asksFirst(n)
	}
	return out, nil
}

func (t goTools) Execute(r *http.Request, name, args string, ctx ToolCtx) (*Outcome, error) {
	if o, ok := t.m.executeInGo(r, name, args, ctx); ok {
		return o, nil
	}
	return &Outcome{Result: "The tool " + name + " does not exist in this environment; it may be a backend built-in that is unavailable here. Use only the tools declared for this conversation, or answer in plain text.",
		Summary: "no such tool " + name}, nil
}

func (t goTools) Prepare(r *http.Request, name, args, changeKey string) (*Prepared, error) {
	m := t.m
	// The paths as the run will take them (computerpath.go): the card
	// lists, and the yes runs, the same files.
	args, wrong := m.libraryPathsJSON(r, name, args, ToolCtx{})
	if wrong != nil {
		return &Prepared{Problem: wrong.Result + " Nothing ran."}, nil
	}
	// The shared library's gate before anything is looked at, so a card
	// says nothing of it that the tool would not (foldergate). A request
	// the chat loop marked already keeps its mark.
	if !foldergate.Marked(r.Context()) {
		gr, _, refused := m.gateCall(r, name, args, ToolCtx{})
		if refused != nil {
			return &Prepared{Problem: refused.Result + " Nothing ran."}, nil
		}
		r = gr
	}
	if isTransferAsksFirst(name) {
		return m.prepareTransfer(r, name, args), nil
	}
	if isPagesAsksFirst(name) {
		return m.preparePages(r, args), nil
	}
	pt := platformByName[name]
	needsAccount := pt != nil && len(pt.Defaults) > 0
	var account *Account
	if needsAccount {
		account = m.viewerAccount(r.Context(), changeKey)
	}
	username := ""
	if account != nil {
		username = account.Username
	}
	if name == "delete_kb_files" {
		if why := m.deleteNamesReadOnly(r, args); why != "" {
			return &Prepared{Problem: why + " Nothing ran."}, nil
		}
		if p, ok := m.prepareBucketDelete(r, args); ok {
			return p, nil
		}
	}
	if isKBAsksFirst(name) {
		args = m.mainPathsIn(r, args)
	}
	obj, canonical, problem := prepareArgs(name, args, username)
	if problem == "" && isKBAsksFirst(name) {
		// A change in the main library is not offered for approval to a
		// person who may not make it.
		if err := mainLibraryWritable(r); err != nil {
			problem = err.Error()
		}
	}
	if problem != "" {
		if needsAccount && account == nil {
			return &Prepared{Problem: fmt.Sprintf("Your platform account could not be read with your key, so %s could not be prepared. Nothing ran.", name)}, nil
		}
		return &Prepared{Problem: problem + " Nothing ran."}, nil
	}
	b, _ := jsonobj.Marshal(obj)
	return &Prepared{Args: b, Canonical: canonical}, nil
}

func (t goTools) Hold(r *http.Request, in map[string]any) (json.RawMessage, error) {
	viewer := t.m.viewerOf(r)
	if viewer == nil {
		return nil, fmt.Errorf("no viewer")
	}
	var b struct {
		ConversationID string            `json:"conversationId"`
		MessageID      string            `json:"messageId"`
		ToolCallID     string            `json:"toolCallId"`
		Tool           string            `json:"tool"`
		Canonical      string            `json:"canonical"`
		Args           json.RawMessage   `json:"args"`
		Turn           []json.RawMessage `json:"turn"`
		Groups         []string          `json:"groups"`
		Where          []whereOption     `json:"where"`
		WhereWhy       string            `json:"whereWhy"`
		Before         string            `json:"before"`
	}
	remarshal(in, &b)
	rec := newHold(b.ConversationID, b.MessageID, b.ToolCallID, b.Tool, b.Canonical, viewer, b.Turn, b.Groups, t.m.held.now())
	rec.Before = b.Before
	if ask, ok := in["labels"].(*labelAsk); ok && ask != nil {
		scope, _ := in["labelScope"].([]string)
		rec.Labels = &labelHold{Scope: scope}
		t.m.held.hold(rec)
		return jsonobj.Marshal(ask.part(b.Tool, b.ToolCallID, rec.ExpiresAt, scope))
	}
	if len(b.Where) > 0 {
		rec.Where = b.Where
		t.m.held.hold(rec)
		return jsonobj.Marshal(wherePart(b.ToolCallID, b.Where, b.WhereWhy, rec.ExpiresAt))
	}
	if isTransferAsksFirst(b.Tool) {
		canonical, approval, err := t.m.holdTransfer(r, b.ConversationID, b.ToolCallID, b.Tool, b.Canonical, b.Args, rec.ExpiresAt)
		if err != nil {
			return nil, err
		}
		rec.Args = canonical
		t.m.held.hold(rec)
		t.m.scheduleTransferExpiry(b.ConversationID, b.ToolCallID, canonical)
		return jsonobj.Marshal(approval)
	}
	args, err := jsonobj.Parse(b.Args)
	if err != nil || args == nil {
		args = jsonobj.New()
	}
	approval := approvalPart(b.Tool, args, b.ToolCallID, rec.ExpiresAt)
	t.m.held.hold(rec)
	return jsonobj.Marshal(approval)
}

func (t goTools) Answer(r *http.Request, ans map[string]any, changeKey *string) (*Answered, error) {
	var a answer
	remarshal(ans, &a)
	m := t.m
	enabled := func(tool string) bool {
		return slices.ContainsFunc(activeToolSpecs(m.eff(), m.Ext), func(s ToolSpec) bool { return s.Name == tool })
	}
	return m.answerHeld(r, a, m.viewerOf(r), changeKey, enabled), nil
}

func (t goTools) Held(r *http.Request, conversationID string) ([]conversations.Holder, error) {
	return holders(t.m.held.in(conversationID)), nil
}

// Access is the platform values the chat reads, from the shared platform:
// ensureFreshAccess(freshMS), GATEWAY_BASE, the deployment credential, the
// credential's context, platformAvailable for the viewer and the pw CLI.
func (t goTools) Access(r *http.Request, freshMS int) (*Access, error) {
	p := t.m.pf
	if freshMS > 0 {
		p.EnsureFreshAccess(time.Duration(freshMS) * time.Millisecond)
	}
	key := p.GatewayKey()
	var ctxName *string
	if n := p.CredentialContextName(); n != "" {
		ctxName = &n
	}
	avail := false
	if r != nil && t.m.A.Providers.PlatformAvailable != nil {
		avail = t.m.A.Providers.PlatformAvailable(r, userID(r))
	}
	return &Access{GatewayBase: p.GatewayBase(), DeploymentKey: key, ContextName: ctxName, Platform: avail, CLI: p.CLI()}, nil
}
