package settings

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
)

// UpdatePolicy is settings.ts's UpdatePolicy.
type UpdatePolicy struct {
	Check   bool   `json:"check"`
	Install string `json:"install"`
	Channel string `json:"channel"`
}

// MCPServer is one saved MCP server.
type MCPServer struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Header string `json:"header,omitempty"`
}

// CustomTool is one saved custom tool.
type CustomTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Command     string `json:"command"`
}

// Effective is effectiveSettings()'s object, its keys in Node's order.
type Effective struct {
	AppName             string            `json:"appName"`
	KbLabel             string            `json:"kbLabel"`
	Sections            []string          `json:"sections"`
	WorkflowCollection  []string          `json:"workflowCollection"`
	Theme               string            `json:"theme"`
	Accent              string            `json:"accent"`
	Surface             string            `json:"surface"`
	NavWidth            Number            `json:"navWidth"`
	IconURL             string            `json:"iconUrl"`
	IconURLDark         string            `json:"iconUrlDark"`
	SweepIntervalSec    Number            `json:"sweepIntervalSec"`
	SearchTimeLimitSec  Number            `json:"searchTimeLimitSec"`
	SearchEngine        string            `json:"searchEngine"`
	GufiLog             bool              `json:"gufiLog"`
	SuggestedPrompts    []string          `json:"suggestedPrompts"`
	VisionModel         string            `json:"visionModel"`
	DisabledTools       []string          `json:"disabledTools"`
	McpEnabled          bool              `json:"mcpEnabled"`
	RagProxyEnabled     bool              `json:"ragProxyEnabled"`
	HistoryIntervalSec  Number            `json:"historyIntervalSec"`
	McpServers          []json.RawMessage `json:"mcpServers"`
	DelegationEnabled   bool              `json:"delegationEnabled"`
	DelegationMaxAgents Number            `json:"delegationMaxAgents"`
	MaxToolRounds       Number            `json:"maxToolRounds"`
	DelegationMaxDepth  Number            `json:"delegationMaxDepth"`
	// AgentExecution chose how the retired task engine ran its agents;
	// nothing reads it now. Kept so saved settings and the legacy Node
	// server keep their shape.
	AgentExecution string `json:"agentExecution"`
	// VoicePreview is the voice mode preview: a Voice button in the chat's
	// composer that lets the person talk in the chat in place of typing,
	// through a voice service this Studio's server relays (internal/voice).
	// VOICE_PREVIEW=1 turns it on for a deployment. VoiceService is that
	// service's address as this server reaches it (VOICE_SERVICE_URL),
	// DefaultVoiceService unless set.
	VoicePreview bool   `json:"voicePreview"`
	VoiceService string `json:"voiceService"`
	// UrsaPreview is the URSA preview: URSA, an agent harness for
	// scientific work (internal/harness/ursa), among what answers a chat.
	// URSA_PREVIEW=1 turns it on for a deployment. UrsaDashboard is its
	// ursa-dashboard command, or the address of one that runs already
	// (URSA_DASHBOARD); empty finds the command.
	UrsaPreview   bool   `json:"ursaPreview"`
	UrsaDashboard string `json:"ursaDashboard"`
	// ExtdbPreview is the GUFI common external database preview
	// (docs/EXTDB-PREVIEW.md): libraries' next index passes write their
	// external databases in GUFI's common schema. EXTDB_PREVIEW=1 turns
	// it on for a deployment.
	ExtdbPreview bool `json:"extdbPreview"`
	// EmbedEndpointPreview is the embedding endpoint preview: Settings,
	// Indexing, Embedding model, and a library's model from it. Off, the
	// Studio embeds with its own model only. EMBED_ENDPOINT_PREVIEW=1 turns
	// it on for a deployment.
	EmbedEndpointPreview   bool              `json:"embedEndpointPreview"`
	SetupDone              bool              `json:"setupDone"`
	AiEnabled              bool              `json:"aiEnabled"`
	Updates                UpdatePolicy      `json:"updates"`
	CustomTools            []json.RawMessage `json:"customTools"`
	RagDefaultModel        string            `json:"ragDefaultModel"`
	RagTopK                Number            `json:"ragTopK"`
	RagAdvertiseRagModel   bool              `json:"ragAdvertiseRagModel"`
	RagAdvertiseAgentModel bool              `json:"ragAdvertiseAgentModel"`
	ChatSharedHistory      bool              `json:"chatSharedHistory"`
	RagEndpointAutoStart   bool              `json:"ragEndpointAutoStart"`
	RagEndpointName        string            `json:"ragEndpointName"`
	RequirePersonalKey     bool              `json:"requirePersonalKey"`
	BannerText             string            `json:"bannerText"`
	KbMission              string            `json:"kbMission"`
	BannerColor            string            `json:"bannerColor"`
	BannerWhenEmbedded     bool              `json:"bannerWhenEmbedded"`
	HpcStatusURL           string            `json:"hpcStatusUrl"`
	HpcStatusWorkflow      string            `json:"hpcStatusWorkflow"`
	ChatTemplateKwargs     string            `json:"chatTemplateKwargs"`
	ChatModelWindows       string            `json:"chatModelWindows"`
	ServeWorkflows         string            `json:"serveWorkflows"`
	// ChatEngine is what answers in chat: "auto" (pw code where a pw code
	// daemon is usable under ACTIVATE, else the Studio assistant),
	// "pwcode" or "studio".
	ChatEngine string `json:"chatEngine"`
	// PWCodeModel is the model pw code chat sessions start with; "" for
	// the daemon's default.
	PWCodeModel string `json:"pwcodeModel"`
	// PWCodePermissionMode is the permission mode they start in; "" for
	// auto, held to what the machine takes (chat.defaultStartMode).
	PWCodePermissionMode string `json:"pwcodePermissionMode"`
	// ClaudeCodeAccounts is whether pw code may run on Claude Code
	// accounts here: "on", "off", or "auto" (on for a Studio of one, off
	// where several people sign in or the platform deployed it, except for
	// a person already using them). See ClaudeCodeModes.
	ClaudeCodeAccounts string `json:"claudeCodeAccounts"`
	// MainLibraryAdders is who adds files to the main library on a Studio
	// with sign-in: "everyone" who signs in (the default) or its "admins"
	// alone, which leaves it read only for everyone else (mainlib).
	MainLibraryAdders string `json:"mainLibraryAdders"`
	// MainLibraryEditors is who changes what is already there (edit,
	// replace, rename, move, label, delete) among those who may add:
	// "everyone" (the default) or "admins", which leaves the rest adding
	// only (mainlib).
	MainLibraryEditors string `json:"mainLibraryEditors"`
	// QueryExporters is who may run a full query export (every matching
	// row, kept on the server or downloaded) where people sign in:
	// "admins", the default there, for the Studio's administrators and a
	// library's own owner, or "everyone" who signs in. A Studio of one
	// allows it to its one person either way.
	QueryExporters string `json:"queryExporters"`
	// CustomToolsOff is STUDIO_CUSTOM_TOOLS=0 (Store.CustomToolsOff); not
	// a setting, so not in the JSON.
	CustomToolsOff bool `json:"-"`
	// TerminalClosed: the terminal is off whatever Sections says, since the
	// settings file was not read (closedWhileUnread); not a setting, so not
	// in the JSON.
	TerminalClosed bool `json:"-"`
}

// ChatEngines are chatEngine's values; PWCodeModes are
// pwcodePermissionMode's (never bypass-permissions).
var (
	ChatEngines = []string{"auto", "pwcode", "studio"}
	// MainLibraryAdderModes are mainLibraryAdders' values.
	MainLibraryAdderModes = []string{"everyone", "admins"}
	// MainLibraryEditorModes are mainLibraryEditors' values.
	MainLibraryEditorModes = []string{"everyone", "admins"}
	// QueryExporterModes are queryExporters' values.
	QueryExporterModes = []string{"admins", "everyone"}
	PWCodeModes        = []string{"", "read-only", "accept-edits", "auto", "plan"}
	// ClaudeCodeModes are claudeCodeAccounts's values.
	ClaudeCodeModes = []string{"auto", "on", "off"}
)

// PersonalPrompts, PersonalSections and PersonalMission are settings.ts's.
var PersonalPrompts = []string{
	"What is in my folder, and how is it organized?",
	"Which files changed most recently, and what changed in them?",
	"Summarize the documents in a folder I name.",
	"Find my notes and documents about a topic I name.",
	"Which PDFs do I have, and what is each one about?",
	"Which are my largest files and folders?",
	"Compare two documents I name and list how they differ.",
	"Which spreadsheets do I have, and what does each one track?",
	"List my presentations and the topic of each.",
	"What have I written about a project I name, and when?",
}

var deploymentPrompts = []string{
	"What tools can you use and what can I ask you to do?",
	"What is in this knowledge base?",
	"Which workflows are available to run?",
}

var PersonalSections = []string{"chat", "library", "transfers", "search", "query", "overview", "history", "agents", "terminal", "settings", "help"}

// SectionsGen is the generation of the pages a saved sections list
// knows of, saved beside it as sectionsGen. Generation 1 added Transfers,
// 2 the Terminal.
const SectionsGen = 2

// DefaultChatModelWindows is chatModelWindows where neither Settings nor
// CHAT_MODEL_WINDOWS sets it: windows guessed by a part of a model's name,
// which a size the model's endpoint gives goes before (chat's windowFor).
const DefaultChatModelWindows = `{"qwen":57344,"gpt-oss":65536}`

// newPages are pages added after lists of sections were first saved,
// each with the generation that added it and the page it follows. A page
// that deployed asks for joins a list that came from a deployment's own
// STUDIO_SECTIONS only when that list names it: setup saves the
// deployment's list, and an index viewer should not gain a shell.
var newPages = []struct {
	id, after string
	gen       int
	deployed  bool
}{{"transfers", "library", 1, false}, {"terminal", "agents", 2, true}}

// WithNewPages is a saved sections list with the pages added since it
// was saved, each after the page it follows. A list saved since a page
// was added keeps the choice it records, on or off. deployment is the
// deployment's STUDIO_SECTIONS, empty when it sets none.
func WithNewPages(sections []string, gen int, deployment []string) []string {
	if len(sections) == 0 {
		return sections
	}
	out := sections
	for _, p := range newPages {
		if gen >= p.gen || slices.Contains(out, p.id) {
			continue
		}
		if p.deployed && len(deployment) > 0 && !slices.Contains(deployment, p.id) {
			continue
		}
		i := slices.Index(out, p.after)
		out = slices.Insert(slices.Clone(out), i+1, p.id)
	}
	return out
}

var PersonalMission = strings.Join([]string{
	"This Studio indexes one person's own files on their computer: notes, documents, papers, spreadsheets, code and other files in the indexed folder.",
	"The person asking owns these files.",
	"Answer from the files, cite the ones used, and say when the files do not cover a question.",
	"Most questions are about finding a file, summarizing or comparing documents, or what changed recently.",
}, " ")

// The main library's name when none is set (kbLabel, KB_LABEL). On a
// Studio nobody signs in to, the main library is the person's own folder,
// read and written as them: My library. Where people sign in, it is the
// library they share, and each person's own is a folder on their system.
const (
	MainLabelPersonal = "My library"
	MainLabelShared   = "Shared library"
)

// MainLabel is the main library's default name for this Studio's mode.
// MainLabelFor is the main library's default name: "Shared library" where
// people sign in, "My library" on a Studio one person uses.
func MainLabelFor(signIn bool) string {
	if signIn {
		return MainLabelShared
	}
	return MainLabelPersonal
}

func (s *Store) MainLabel() string { return MainLabelFor(s.authEnabled) }

// MainDefaultLabel is the main library's name with no kbLabel saved: the
// deployment's KB_LABEL, else the name for the Studio's mode.
func (s *Store) MainDefaultLabel() string { return s.envOr("KB_LABEL", s.MainLabel()) }

// SignIn is whether people sign in to this Studio.
func (s *Store) SignIn() bool { return s.authEnabled }

// PersonalInstall is settings.ts's personalInstall: nobody signs in and
// the platform did not deploy it.
func (s *Store) PersonalInstall() bool {
	return !s.authEnabled && s.env("PW_PLATFORM_HOST") == ""
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *Store) envPrompts() []string {
	fallback := deploymentPrompts
	if s.PersonalInstall() {
		fallback = PersonalPrompts
	}
	raw := s.envOr("SUGGESTED_PROMPTS", "[]")
	var list []any
	if json.Unmarshal([]byte(raw), &list) != nil || len(list) == 0 {
		return fallback
	}
	out := make([]string, len(list))
	for i, v := range list {
		if str, ok := v.(string); ok {
			out[i] = str
		} else {
			b, _ := json.Marshal(v)
			out[i] = string(b)
		}
	}
	return out
}

// jsTrim is String.prototype.trim: Unicode white space and line ends.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == 0xfeff })
}

func splitList(v string) []string {
	out := []string{}
	for _, x := range strings.Split(v, ",") {
		if x = jsTrim(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func or[T any](p *T, d T) T {
	if p != nil {
		return *p
	}
	return d
}

// envOr is `process.env[k] ?? d`: a variable set to the empty string is
// a value.
func (s *Store) envOr(k, d string) string {
	if v, ok := s.lookup(k); ok {
		return v
	}
	return d
}

// Effective is effectiveSettings(): saved settings over environment
// defaults.
func (s *Store) Effective() Effective { return s.AsShown(s.EffectiveOf(s.Saved())) }

// AsShown is e as the Studio uses it now: closed (closedWhileUnread) on a
// Studio people sign in to whose settings file was not read.
func (s *Store) AsShown(e Effective) Effective {
	s.mu.Lock()
	closed := s.closed()
	s.mu.Unlock()
	if closed && s.authEnabled {
		e = closedWhileUnread(e)
	}
	return e
}

// ClosedWhileUnreadList is what closedWhileUnread closes, in words, for the
// administrators' sentence in Settings (docs/HELP.md says the same).
const ClosedWhileUnreadList = "AI features and the tools, the terminal, full query exports, the grounded model's endpoint, the voice and URSA previews, delegation, MCP access, coding-agent accounts, shared chat history, adding and changing files in the shared library, and updates by themselves"

// ToolsAdminsTurnOff is the names of the tools an administrator can turn
// off in Settings (internal/chat sets it).
var ToolsAdminsTurnOff func() []string

// closedWhileUnread is e on a Studio people sign in to whose settings file
// was not read this run: what an administrator may have closed is closed,
// since the file may say so.
//   - Only administrators add and change files in the shared library, and
//     run full query exports.
//   - The tools they can turn off are off, and so are AI features, the
//     grounded model at /v1 and its endpoint, the voice and URSA previews,
//     delegation, the Studio's MCP server, coding-agent accounts, shared
//     chat history and the terminal.
//   - Updates are neither looked for nor installed by themselves.
//
// Personal keys stay as the environment says. What would change an index
// (the sweep's interval, the embedding endpoint and external database
// previews) stays as it is. unread_test.go walks Effective's fields: each
// is closed here or named there as one that opens nothing.
func closedWhileUnread(e Effective) Effective {
	e.MainLibraryAdders, e.MainLibraryEditors = "admins", "admins"
	e.QueryExporters = "admins"
	if ToolsAdminsTurnOff != nil {
		e.DisabledTools = ToolsAdminsTurnOff()
	}
	e.AiEnabled = false
	e.RagProxyEnabled, e.RagEndpointAutoStart = false, false
	e.VoicePreview, e.UrsaPreview = false, false
	e.DelegationEnabled, e.McpEnabled = false, false
	e.ClaudeCodeAccounts = "off"
	e.ChatSharedHistory = false
	e.TerminalClosed = true
	e.Updates.Check, e.Updates.Install = false, "manual"
	return e
}

// DefaultVoiceService is the voice service's address when neither
// Settings nor VOICE_SERVICE_URL name one: Speakrail's page port on this
// host, where the speakrail workflow serves it next to the Studio.
const DefaultVoiceService = "http://127.0.0.1:8770"

// EffectiveOf is the effective settings were m the saved ones: what a save
// of m would make them.
func (s *Store) EffectiveOf(m map[string]json.RawMessage) Effective {
	env := s.env
	setupDone := field[bool](m, "setupDone")
	freshPersonal := s.PersonalInstall() && !or(setupDone, false)
	str := func(k string) *string { return field[string](m, k) }
	b := func(k string) *bool { return field[bool](m, k) }
	num := func(k string) *Number { return field[Number](m, k) }
	list := func(k string) *[]string { return field[[]string](m, k) }
	raws := func(k string) *[]json.RawMessage { return field[[]json.RawMessage](m, k) }
	envNum := func(k, d string) Number { return Number(JSNumber(s.envOr(k, d))) }

	e := Effective{}
	e.AppName = or(str("appName"), s.envOr("APP_NAME", "Studio"))
	e.KbLabel = or(str("kbLabel"), s.envOr("KB_LABEL", s.MainLabel()))
	switch {
	case list("sections") != nil:
		e.Sections = WithNewPages(*list("sections"), int(or(num("sectionsGen"), 0)), splitList(env("STUDIO_SECTIONS")))
	case env("STUDIO_SECTIONS") != "":
		e.Sections = splitList(env("STUDIO_SECTIONS"))
	case freshPersonal:
		e.Sections = PersonalSections
	default:
		e.Sections = []string{}
	}
	if l := list("workflowCollection"); l != nil {
		e.WorkflowCollection = *l
	} else if v := env("STUDIO_WORKFLOWS"); v != "" {
		e.WorkflowCollection = splitList(v)
	} else {
		e.WorkflowCollection = []string{}
	}
	theme := "light"
	if env("THEME") == "dark" {
		theme = "dark"
	}
	e.Theme = or(str("theme"), theme)
	e.Accent = or(str("accent"), s.envOr("APP_ACCENT", "none"))
	e.Surface = or(str("surface"), s.envOr("APP_SURFACE", "warm"))
	e.NavWidth = or(num("navWidth"), 240)
	e.IconURL = or(str("iconUrl"), env("APP_ICON"))
	e.IconURLDark = or(str("iconUrlDark"), env("APP_ICON_DARK"))
	e.SweepIntervalSec = or(num("sweepIntervalSec"), envNum("SWEEP_INTERVAL_SEC", "300"))
	e.SearchTimeLimitSec = or(num("searchTimeLimitSec"), defaultSearchTimeLimit(env("STUDIO_SEARCH_DEADLINE_MS")))
	engine := "parallel"
	if env("STUDIO_SEARCH_ENGINE") == "gufi_vt" {
		engine = "gufi_vt"
	}
	e.SearchEngine = or(str("searchEngine"), engine)
	e.GufiLog = or(b("gufiLog"), env("STUDIO_GUFI_LOG") == "1")
	saved := list("suggestedPrompts")
	if saved == nil || len(*saved) == 0 || (s.PersonalInstall() && sameList(*saved, deploymentPrompts)) {
		e.SuggestedPrompts = s.envPrompts()
	} else {
		e.SuggestedPrompts = *saved
	}
	e.VisionModel = or(str("visionModel"), env("ADE_VISION_MODEL"))
	e.DisabledTools = or(list("disabledTools"), []string{})
	e.McpEnabled = or(b("mcpEnabled"), env("MCP_ENABLED") != "0")
	e.RagProxyEnabled = or(b("ragProxyEnabled"), env("RAG_PROXY_ENABLED") != "0")
	e.HistoryIntervalSec = or(num("historyIntervalSec"), envNum("HISTORY_INTERVAL_SEC", "86400"))
	e.McpServers = or(raws("mcpServers"), []json.RawMessage{})
	e.CustomToolsOff = s.CustomToolsOff()
	e.DelegationEnabled = or(b("delegationEnabled"), env("DELEGATION_ENABLED") != "0")
	e.DelegationMaxAgents = or(num("delegationMaxAgents"), envNum("DELEGATION_MAX_AGENTS", "6"))
	rounds := JSNumber(env("STUDIO_MAX_TOOL_ROUNDS"))
	if !truthy(rounds) {
		rounds = 50
	}
	e.MaxToolRounds = or(num("maxToolRounds"), Number(rounds))
	e.DelegationMaxDepth = or(num("delegationMaxDepth"), envNum("DELEGATION_MAX_DEPTH", "1"))
	exec := "runner"
	if v := env("AGENT_EXECUTION"); v == "runner" || v == "sessions" || v == "both" {
		exec = v
	}
	if v := str("agentExecution"); v != nil {
		exec = *v
	}
	e.AgentExecution = exec
	// The voice preview replaced one through Unmute, whose saved
	// voiceEnabled and voiceUrl are not read.
	e.VoicePreview = or(b("voicePreview"), env("VOICE_PREVIEW") == "1")
	voiceService := env("VOICE_SERVICE_URL")
	if voiceService == "" {
		voiceService = DefaultVoiceService
	}
	e.VoiceService = or(str("voiceService"), voiceService)
	e.ExtdbPreview = or(b("extdbPreview"), env("EXTDB_PREVIEW") == "1")
	e.EmbedEndpointPreview = or(b("embedEndpointPreview"), env("EMBED_ENDPOINT_PREVIEW") == "1")
	e.UrsaPreview = or(b("ursaPreview"), env("URSA_PREVIEW") == "1")
	e.UrsaDashboard = or(str("ursaDashboard"), env("URSA_DASHBOARD"))
	e.SetupDone = or(setupDone, false)
	ai := env("AI_ENABLED") != "0"
	if freshPersonal {
		ai = env("AI_ENABLED") == "1"
	}
	e.AiEnabled = or(b("aiEnabled"), ai)
	e.Updates = asPolicy(m["updates"])
	e.CustomTools = or(raws("customTools"), []json.RawMessage{})
	e.RagDefaultModel = or(str("ragDefaultModel"), env("RAG_DEFAULT_MODEL"))
	topK := JSNumber(env("RAG_TOP_K"))
	if !truthy(topK) {
		topK = 6
	}
	e.RagTopK = or(num("ragTopK"), Number(min(max(topK, 1), 20)))
	e.RagAdvertiseRagModel = or(b("ragAdvertiseRagModel"), env("RAG_ADVERTISE_RAG_MODEL") == "1")
	e.RagAdvertiseAgentModel = or(b("ragAdvertiseAgentModel"), env("RAG_ADVERTISE_AGENT_MODEL") != "0")
	e.ChatSharedHistory = s.sharedHistory(m)
	e.RagEndpointAutoStart = or(b("ragEndpointAutoStart"), env("RAG_ENDPOINT_AUTOSTART") == "1")
	e.RagEndpointName = or(str("ragEndpointName"), env("RAG_ENDPOINT_NAME"))
	e.RequirePersonalKey = or(b("requirePersonalKey"), env("REQUIRE_PERSONAL_KEY") == "1")
	e.BannerText = or(str("bannerText"), env("BANNER_TEXT"))
	if v := str("kbMission"); v != nil && jsTrim(*v) != "" {
		e.KbMission = *v
	} else if v, ok := s.lookup("KB_MISSION"); ok {
		e.KbMission = v
	} else if s.PersonalInstall() {
		e.KbMission = PersonalMission
	}
	e.BannerColor = or(str("bannerColor"), s.envOr("BANNER_COLOR", "#24612e"))
	e.BannerWhenEmbedded = or(b("bannerWhenEmbedded"), env("BANNER_WHEN_EMBEDDED") == "1")
	e.HpcStatusURL = or(str("hpcStatusUrl"), env("HPC_STATUS_URL"))
	e.HpcStatusWorkflow = or(str("hpcStatusWorkflow"), s.envOr("HPC_STATUS_WORKFLOW", "hpc_status"))
	e.ChatTemplateKwargs = or(str("chatTemplateKwargs"), s.envOr("CHAT_TEMPLATE_KWARGS", `{"qwen":{"enable_thinking":false},"gpt-oss":{"reasoning_effort":"low"}}`))
	e.ChatModelWindows = or(str("chatModelWindows"), s.envOr("CHAT_MODEL_WINDOWS", DefaultChatModelWindows))
	e.ServeWorkflows = or(str("serveWorkflows"), s.envOr("SERVE_WORKFLOWS", `{"vllm":{"workflow":"vllm-endpoint","inputs":{}},"ollama":{"workflow":"ollama-endpoint","inputs":{}}}`))
	e.ChatEngine = or(str("chatEngine"), env("CHAT_ENGINE"))
	if !slices.Contains(ChatEngines, e.ChatEngine) {
		e.ChatEngine = "auto"
	}
	e.MainLibraryAdders = or(str("mainLibraryAdders"), env("MAIN_LIBRARY_ADDERS"))
	if !slices.Contains(MainLibraryAdderModes, e.MainLibraryAdders) {
		e.MainLibraryAdders = "everyone"
	}
	e.MainLibraryEditors = or(str("mainLibraryEditors"), env("MAIN_LIBRARY_EDITORS"))
	if !slices.Contains(MainLibraryEditorModes, e.MainLibraryEditors) {
		e.MainLibraryEditors = "everyone"
	}
	// A Studio of one allows full exports to its one person; where people
	// sign in they are the administrators' and each library owner's until
	// this setting says everyone.
	e.QueryExporters = or(str("queryExporters"), env("QUERY_EXPORTERS"))
	if !slices.Contains(QueryExporterModes, e.QueryExporters) {
		e.QueryExporters = "admins"
		if !s.authEnabled {
			e.QueryExporters = "everyone"
		}
	}
	e.PWCodeModel = or(str("pwcodeModel"), env("PWCODE_MODEL"))
	e.PWCodePermissionMode = or(str("pwcodePermissionMode"), env("PWCODE_PERMISSION_MODE"))
	if !slices.Contains(PWCodeModes, e.PWCodePermissionMode) {
		e.PWCodePermissionMode = ""
	}
	e.ClaudeCodeAccounts = or(str("claudeCodeAccounts"), claudeCodeEnv(env("CLAUDE_CODE_ACCOUNTS")))
	if !slices.Contains(ClaudeCodeModes, e.ClaudeCodeAccounts) {
		e.ClaudeCodeAccounts = "auto"
	}
	return e
}

// claudeCodeEnv reads CLAUDE_CODE_ACCOUNTS: on or off (also 1 or 0, true
// or false); anything else, or nothing, is auto.
func claudeCodeEnv(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "on", "1", "true":
		return "on"
	case "off", "0", "false":
		return "off"
	}
	return "auto"
}

func asPolicy(raw json.RawMessage) UpdatePolicy {
	p := UpdatePolicy{Check: true, Install: "manual", Channel: "stable"}
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil {
		return p
	}
	if c, ok := v["check"].(bool); ok {
		p.Check = c
	}
	if v["install"] == "auto" {
		p.Install = "auto"
	}
	// stable or preview; the older value prerelease is read as preview
	// (settings.ts asChannel, docs/UPDATES.md).
	if v["channel"] == "preview" || v["channel"] == "prerelease" {
		p.Channel = "preview"
	}
	return p
}

// EnvPrompts is settings.ts's envPrompts(): SUGGESTED_PROMPTS, else the
// defaults for a computer of its own or a deployment.
func (s *Store) EnvPrompts() []string { return s.envPrompts() }

// DefaultMission is settings.ts's defaultMission(): KB_MISSION, else, on a
// computer of its own, the mission written for its owner's files.
func (s *Store) DefaultMission() string {
	if v, ok := s.lookup("KB_MISSION"); ok {
		return v
	}
	if s.PersonalInstall() {
		return PersonalMission
	}
	return ""
}

// defaultSearchTimeLimit is the search time limit before one is saved:
// STUDIO_SEARCH_DEADLINE_MS in seconds when it is a number other than 0,
// else 20.
func defaultSearchTimeLimit(ms string) Number {
	if n := JSNumber(ms); n != 0 && n == n {
		return Number(n / 1000)
	}
	return 20
}

// CustomToolsApprovedKey is where the saved settings keep a digest of the
// custom tools as an administrator (or the one person of a Studio without
// sign-in) last saved them. PUT /api/settings writes it; nothing a request
// sends sets it.
const CustomToolsApprovedKey = "customToolsApproved"

// CustomToolsDigest is the digest of a list of custom tools.
func CustomToolsDigest(tools []json.RawMessage) string {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, t := range tools {
		if i > 0 {
			b.WriteByte(',')
		}
		if json.Compact(&b, t) != nil {
			b.Write(t)
		}
	}
	b.WriteByte(']')
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:])
}

// CustomToolsOff is STUDIO_CUSTOM_TOOLS=0: no custom tool, from Settings
// or a tool file, is offered or run, and Settings takes no change to the
// saved ones, which are kept as they are.
func (s *Store) CustomToolsOff() bool { return s.env("STUDIO_CUSTOM_TOOLS") == "0" }

// CustomToolsApproved says whether e's custom tools may run. Each runs a
// command as the Studio's own account, so on a Studio with sign-in they
// run only as its administrators last saved them: a list that reached the
// settings file any other way (an older release saved by someone else, a
// hand edit) waits until an administrator saves Settings again.
func (s *Store) CustomToolsApproved(e Effective) bool {
	if !s.authEnabled || len(e.CustomTools) == 0 {
		return true
	}
	var d string
	if json.Unmarshal(s.Saved()[CustomToolsApprovedKey], &d) != nil || d == "" {
		return false
	}
	return d == CustomToolsDigest(e.CustomTools)
}
