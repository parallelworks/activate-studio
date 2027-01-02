package conversations

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
)

// File is one file a tool call returned, and its library (nil for the
// main folder).
type File struct {
	Path    string  `json:"path"`
	Library *string `json:"library"`
	Extra   Extra   `json:"-"`
}

// Listing is the folder listing a call returned, for the call's row in the
// chat to show; the model gets it as text. Entries stop at ListedMax.
type Listing struct {
	Library string      `json:"library,omitempty"` // absent for the main folder
	Total   int         `json:"total"`
	Entries []ListEntry `json:"entries"`
}

type ListEntry struct {
	Path string `json:"path"`
	Dir  bool   `json:"dir,omitempty"`
	Size *int64 `json:"size,omitempty"`
}

// ListedMax is the most entries a Listing keeps.
const ListedMax = 200

// Hits are the files a search call found, for the call's row in the chat
// to show; the model gets them as text.
type Hits struct {
	Entries []Hit `json:"entries"`
}

type Hit struct {
	Path    string   `json:"path"`
	Library string   `json:"library,omitempty"` // absent for the main folder
	Kinds   []string `json:"kinds,omitempty"`   // what matched: name, path, text, meaning
	Snippet string   `json:"snippet,omitempty"`
	// Passages are the file's passages after the snippet, where the search
	// was asked for several of each file (search_kb's passages).
	Passages []string `json:"passages,omitempty"`
}

// HitSnippetMax is the most characters of a hit's snippet the row keeps.
const HitSnippetMax = 300

// HitPassageMax is the most characters the row keeps of each passage of a
// file the search gave several of (its snippet too): more than a passage
// the model is given (a quote of up to 320 characters), so the row shows
// each whole.
const HitPassageMax = 400

type fileFields File

var fileKeys = keys("path", "library")

func (f File) MarshalJSON() ([]byte, error) { return marshalWith(f.Extra, fileFields(f)) }

func (f *File) UnmarshalJSON(b []byte) error {
	var v fileFields
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	x, err := readExtra(b, fileKeys)
	*f, f.Extra = File(v), x
	return err
}

// Decision is a held call's answer.
type Decision struct {
	Status string `json:"status"`
	By     string `json:"by"`
	Name   string `json:"name,omitempty"`
	At     string `json:"at,omitempty"`
	Note   string `json:"note,omitempty"`
	Extra  Extra  `json:"-"`
}

type decisionFields Decision

var decisionKeys = keys("status", "by", "name", "at", "note")

func (d Decision) MarshalJSON() ([]byte, error) { return marshalWith(d.Extra, decisionFields(d)) }

func (d *Decision) UnmarshalJSON(b []byte) error {
	var v decisionFields
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	x, err := readExtra(b, decisionKeys)
	*d, d.Extra = Decision(v), x
	return err
}

// Alternative is a tool the user may run in place of a held call.
type Alternative struct {
	Tool        string `json:"tool"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Extra       Extra  `json:"-"`
}

type alternativeFields Alternative

var alternativeKeys = keys("tool", "label", "description")

func (a Alternative) MarshalJSON() ([]byte, error) { return marshalWith(a.Extra, alternativeFields(a)) }

func (a *Alternative) UnmarshalJSON(b []byte) error {
	var v alternativeFields
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	x, err := readExtra(b, alternativeKeys)
	*a, a.Extra = Alternative(v), x
	return err
}

// Part is StoredToolCallPart or StoredApprovalPart, by Kind.
type Part struct {
	Kind string // "tool_call" or "approval"
	ID   string

	// tool_call
	Name       string
	Args       string
	Status     string
	Result     *string
	Gufi       json.RawMessage
	GufiViewer string
	Files      []File
	Listing    *Listing
	Hits       *Hits
	Decision   *Decision

	// approval
	ApprovalKind      string
	ToolName          string
	Subject           string
	Header            string
	Command           string
	Reason            string
	CanAllowDirectory *bool
	ExpiresAt         string
	Instead           []Alternative
	Resolved          bool
	Answer            string
	WaitingOn         string

	// Extra is the stored part's other fields and key order.
	Extra Extra
}

var (
	toolCallKeys = keys("kind", "id", "name", "args", "status", "result", "gufi", "gufiViewer", "files", "listing", "hits", "decision")
	approvalKeys = keys("kind", "id", "approvalKind", "toolName", "subject", "header", "command", "reason", "canAllowDirectory", "expiresAt", "instead", "resolved", "answer", "waitingOn")
)

// MarshalJSON writes the part's keys in the order Node builds them.
func (p Part) MarshalJSON() ([]byte, error) {
	o := jsonobj.New()
	_ = o.SetValue("kind", p.Kind)
	_ = o.SetValue("id", p.ID)
	if p.Kind == "approval" {
		_ = o.SetValue("approvalKind", p.ApprovalKind)
		if p.ToolName != "" {
			_ = o.SetValue("toolName", p.ToolName)
		}
		if p.Subject != "" {
			_ = o.SetValue("subject", p.Subject)
		}
		if p.Header != "" {
			_ = o.SetValue("header", p.Header)
		}
		if p.Command != "" {
			_ = o.SetValue("command", p.Command)
		}
		if p.Reason != "" {
			_ = o.SetValue("reason", p.Reason)
		}
		if p.CanAllowDirectory != nil {
			_ = o.SetValue("canAllowDirectory", *p.CanAllowDirectory)
		}
		if p.ExpiresAt != "" {
			_ = o.SetValue("expiresAt", p.ExpiresAt)
		}
		if len(p.Instead) > 0 {
			_ = o.SetValue("instead", p.Instead)
		}
		if p.Resolved {
			_ = o.SetValue("resolved", true)
		}
		if p.Answer != "" {
			_ = o.SetValue("answer", p.Answer)
		}
		if p.WaitingOn != "" {
			_ = o.SetValue("waitingOn", p.WaitingOn)
		}
		return jsonobj.Marshal(p.Extra.apply(o))
	}
	_ = o.SetValue("name", p.Name)
	_ = o.SetValue("args", p.Args)
	_ = o.SetValue("status", p.Status)
	if p.Result != nil {
		_ = o.SetValue("result", *p.Result)
	}
	if len(p.Gufi) > 0 {
		o.Set("gufi", p.Gufi)
	}
	if p.GufiViewer != "" {
		_ = o.SetValue("gufiViewer", p.GufiViewer)
	}
	if len(p.Files) > 0 {
		_ = o.SetValue("files", p.Files)
	}
	if p.Listing != nil {
		_ = o.SetValue("listing", p.Listing)
	}
	if p.Hits != nil {
		_ = o.SetValue("hits", p.Hits)
	}
	if p.Decision != nil {
		_ = o.SetValue("decision", p.Decision)
	}
	return jsonobj.Marshal(p.Extra.apply(o))
}

// UnmarshalJSON reads either kind.
func (p *Part) UnmarshalJSON(b []byte) error {
	var raw struct {
		Kind              string          `json:"kind"`
		ID                string          `json:"id"`
		Name              string          `json:"name"`
		Args              string          `json:"args"`
		Status            string          `json:"status"`
		Result            *string         `json:"result"`
		Gufi              json.RawMessage `json:"gufi"`
		GufiViewer        string          `json:"gufiViewer"`
		Files             []File          `json:"files"`
		Listing           *Listing        `json:"listing"`
		Hits              *Hits           `json:"hits"`
		Decision          *Decision       `json:"decision"`
		ApprovalKind      string          `json:"approvalKind"`
		ToolName          string          `json:"toolName"`
		Subject           string          `json:"subject"`
		Header            string          `json:"header"`
		Command           string          `json:"command"`
		Reason            string          `json:"reason"`
		CanAllowDirectory *bool           `json:"canAllowDirectory"`
		ExpiresAt         string          `json:"expiresAt"`
		Instead           []Alternative   `json:"instead"`
		Resolved          bool            `json:"resolved"`
		Answer            string          `json:"answer"`
		WaitingOn         string          `json:"waitingOn"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*p = Part{Kind: raw.Kind, ID: raw.ID, Name: raw.Name, Args: raw.Args, Status: raw.Status, Result: raw.Result, GufiViewer: raw.GufiViewer, Files: raw.Files, Listing: raw.Listing, Hits: raw.Hits, Decision: raw.Decision,
		ApprovalKind: raw.ApprovalKind, ToolName: raw.ToolName, Subject: raw.Subject, Header: raw.Header, Command: raw.Command, Reason: raw.Reason, CanAllowDirectory: raw.CanAllowDirectory,
		ExpiresAt: raw.ExpiresAt, Instead: raw.Instead, Resolved: raw.Resolved, Answer: raw.Answer, WaitingOn: raw.WaitingOn}
	if g := bytes.TrimSpace(raw.Gufi); len(g) > 0 && string(g) != "null" {
		p.Gufi = append(json.RawMessage(nil), g...)
	}
	known := toolCallKeys
	if raw.Kind == "approval" {
		known = approvalKeys
	}
	x, err := readExtra(b, known)
	p.Extra = x
	return err
}

// Usage is the token counts summed over a turn's model calls.
type Usage struct {
	PromptTokens     float64 `json:"prompt_tokens"`
	CompletionTokens float64 `json:"completion_tokens"`
	TotalTokens      float64 `json:"total_tokens"`
}

// Message is StoredMessage.
type Message struct {
	ID        string
	Role      string
	Content   *string
	ParentID  *string
	Timestamp string
	// Model is written (null included) when HasModel.
	Model             *string
	HasModel          bool
	Reasoning         string
	ReasoningDuration *float64
	TokensUsed        json.RawMessage
	Parts             []Part
	FinishReason      string
	// Error is set on read only (withUnanswered); never stored.
	Error string
	// Unsent is a message of the person's that did not reach the pw code
	// it was for: no session is told of it as a turn it missed.
	Unsent bool
	// UnsentIn is the turn an Unsent message was in: the id of that turn's
	// own message (its own id for that message). Only a Retry of that turn
	// sends it again.
	UnsentIn string
	// SentAgainAs is the id of the copy of an Unsent message that a Retry
	// sent at the end of the chat, after the messages that followed it.
	SentAgainAs string
	// Dismissed is an Unsent message the person put away: the session's
	// view offers it no more, on any browser, and it stays in the chat.
	Dismissed bool
	// Queued is an Unsent message of a chat the Studio answers that waited
	// for a reply in the chat's queue, which the reply refused and the page
	// did not send after it: it went to nothing.
	Queued bool
	// NotSent is set on read only (WithUnanswered): an Unsent message sent
	// again at the end of the chat, which stays where it was as history.
	NotSent bool
	// Refused is why the Studio refused the turn an Unsent message began,
	// before it kept it, or why its reply failed before any of it was
	// said: what the page was told then, which it says again on read
	// (WithUnanswered). RefusedInstall: the way on is Install
	// piko (it is not installed here, or gone from this computer).
	Refused        string
	RefusedInstall bool
	// Install is set on read only (WithUnanswered): the message says it
	// was refused for piko not being on this computer, and the chat offers
	// Install piko.
	Install bool
	// Attachments are the files a message of the person's came with, as
	// the page shows them: [{id, filename, contentType, size, uploadedAt}].
	Attachments json.RawMessage
	// PikoTurn is the piko turn a message of the person's began or was
	// part of, by piko's id for it: what the session's history is read
	// against (FillPikoTurn).
	PikoTurn string
	// PikoMessage is piko's id for the message of the person's a turn
	// began with, as the turn's user_message event named it: piko's
	// history names no turn on a message of the person's, so a turn is
	// found there by it.
	PikoMessage string
	// PicturesLeft is how many pictures a message of the person's that was
	// kept as not sent from piko's direction (a steer) had that the Studio
	// does not hold: a Retry sends its words without them, and the chat
	// says so.
	PicturesLeft int

	// Extra is the stored message's other fields and key order.
	Extra Extra
}

var messageKeys = keys("id", "role", "content", "parentId", "timestamp", "model", "reasoning", "reasoningDuration", "tokensUsed", "parts", "finishReason", "error", "unsent", "unsentIn", "sentAgainAs", "dismissed", "refused", "refusedInstall", "queued", "notSent", "install", "attachments", "pikoTurn", "pikoMessage", "picturesLeft")

// Text is the content, ” for null.
func (m *Message) Text() string {
	if m.Content == nil {
		return ""
	}
	return *m.Content
}

// MarshalJSON writes the message in Node's key order.
func (m Message) MarshalJSON() ([]byte, error) {
	o := jsonobj.New()
	_ = o.SetValue("id", m.ID)
	_ = o.SetValue("role", m.Role)
	if m.Content == nil {
		o.Set("content", json.RawMessage("null"))
	} else {
		_ = o.SetValue("content", *m.Content)
	}
	if m.ParentID == nil {
		o.Set("parentId", json.RawMessage("null"))
	} else {
		_ = o.SetValue("parentId", *m.ParentID)
	}
	_ = o.SetValue("timestamp", m.Timestamp)
	if m.HasModel {
		if m.Model == nil {
			o.Set("model", json.RawMessage("null"))
		} else {
			_ = o.SetValue("model", *m.Model)
		}
	}
	if m.Reasoning != "" {
		_ = o.SetValue("reasoning", m.Reasoning)
	}
	if m.ReasoningDuration != nil {
		_ = o.SetValue("reasoningDuration", *m.ReasoningDuration)
	}
	if len(m.TokensUsed) > 0 {
		o.Set("tokensUsed", m.TokensUsed)
	}
	if len(m.Parts) > 0 {
		_ = o.SetValue("parts", m.Parts)
	}
	if m.FinishReason != "" {
		_ = o.SetValue("finishReason", m.FinishReason)
	}
	if m.Error != "" {
		_ = o.SetValue("error", m.Error)
	}
	if m.Unsent {
		_ = o.SetValue("unsent", true)
		if m.UnsentIn != "" {
			_ = o.SetValue("unsentIn", m.UnsentIn)
		}
		if m.SentAgainAs != "" {
			_ = o.SetValue("sentAgainAs", m.SentAgainAs)
		}
		if m.Dismissed {
			_ = o.SetValue("dismissed", true)
		}
		if m.Refused != "" {
			_ = o.SetValue("refused", m.Refused)
			if m.RefusedInstall {
				_ = o.SetValue("refusedInstall", true)
			}
		}
		if m.Queued {
			_ = o.SetValue("queued", true)
		}
	}
	if m.NotSent {
		_ = o.SetValue("notSent", true)
	}
	if m.Install {
		_ = o.SetValue("install", true)
	}
	if len(m.Attachments) > 0 {
		o.Set("attachments", m.Attachments)
	}
	if m.PikoTurn != "" {
		_ = o.SetValue("pikoTurn", m.PikoTurn)
	}
	if m.PikoMessage != "" {
		_ = o.SetValue("pikoMessage", m.PikoMessage)
	}
	if m.PicturesLeft > 0 {
		_ = o.SetValue("picturesLeft", m.PicturesLeft)
	}
	return jsonobj.Marshal(m.Extra.apply(o))
}

// UnmarshalJSON reads a stored message.
func (m *Message) UnmarshalJSON(b []byte) error {
	o, err := jsonobj.Parse(b)
	if err != nil {
		return err
	}
	var raw struct {
		ID                string          `json:"id"`
		Role              string          `json:"role"`
		Content           *string         `json:"content"`
		ParentID          *string         `json:"parentId"`
		Timestamp         string          `json:"timestamp"`
		Model             *string         `json:"model"`
		Reasoning         string          `json:"reasoning"`
		ReasoningDuration *float64        `json:"reasoningDuration"`
		TokensUsed        json.RawMessage `json:"tokensUsed"`
		Parts             []Part          `json:"parts"`
		FinishReason      string          `json:"finishReason"`
		Unsent            bool            `json:"unsent"`
		UnsentIn          string          `json:"unsentIn"`
		SentAgainAs       string          `json:"sentAgainAs"`
		Dismissed         bool            `json:"dismissed"`
		Refused           string          `json:"refused"`
		RefusedInstall    bool            `json:"refusedInstall"`
		Queued            bool            `json:"queued"`
		Attachments       json.RawMessage `json:"attachments"`
		PikoTurn          string          `json:"pikoTurn"`
		PikoMessage       string          `json:"pikoMessage"`
		PicturesLeft      int             `json:"picturesLeft"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*m = Message{ID: raw.ID, Role: raw.Role, Content: raw.Content, ParentID: raw.ParentID, Timestamp: raw.Timestamp, Model: raw.Model, HasModel: o.Has("model"),
		Reasoning: raw.Reasoning, ReasoningDuration: raw.ReasoningDuration, Parts: raw.Parts, FinishReason: raw.FinishReason, Unsent: raw.Unsent, UnsentIn: raw.UnsentIn, SentAgainAs: raw.SentAgainAs, Dismissed: raw.Unsent && raw.Dismissed, Refused: refusedIf(raw.Unsent, raw.Refused), RefusedInstall: raw.Unsent && raw.Refused != "" && raw.RefusedInstall, Queued: raw.Unsent && raw.Queued, PikoTurn: raw.PikoTurn, PikoMessage: raw.PikoMessage, PicturesLeft: raw.PicturesLeft}
	if t := bytes.TrimSpace(raw.TokensUsed); len(t) > 0 && string(t) != "null" {
		m.TokensUsed = append(json.RawMessage(nil), t...)
	}
	if a := bytes.TrimSpace(raw.Attachments); len(a) > 0 && string(a) != "null" {
		m.Attachments = append(json.RawMessage(nil), a...)
	}
	if m.Model != nil {
		// What answered, by its name since the rename.
		if rest, ok := strings.CutPrefix(*m.Model, "pw code"); ok && (rest == "" || strings.HasPrefix(rest, " · ")) {
			now := "piko" + rest
			m.Model = &now
		}
	}
	x, err := readExtra(b, messageKeys)
	m.Extra = x
	return err
}

// refusedIf is why a message was refused, kept only on one not sent.
func refusedIf(unsent bool, why string) string {
	if !unsent {
		return ""
	}
	return why
}

// Conversation is StoredConversation.
type Conversation struct {
	ID        string  `json:"id"`
	Title     *string `json:"title"`
	Owner     *string `json:"owner"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
	// LastTurnAt is when the chat's last turn was kept: a message of the
	// person's sent or a reply kept, or a message its piko session took
	// elsewhere, seen on its page (PikoTurnSeen). A rename or a note does not move it,
	// as they move UpdatedAt. "" for a chat with no turn since it was
	// kept (LastTurn).
	LastTurnAt     string    `json:"lastTurnAt,omitempty"`
	ActiveBranchID *string   `json:"activeBranchId"`
	Messages       []Message `json:"messages"`
	// PWCode is the pw code session this conversation runs in, when its
	// replies come from pw code.
	PWCode *PWCodeLink `json:"pwcode,omitempty"`
	// Harness is the session an outside harness (internal/harness) has for
	// this conversation, when one has answered it.
	Harness *HarnessLink `json:"harness,omitempty"`
	// Engine is what answers the conversation ("pwcode", "studio", or an
	// outside harness's id): the engine that answered it last, or the one
	// the person switched it to.
	// "" for a conversation stored before it was kept.
	Engine string `json:"engine,omitempty"`
	// SessionName is its pw code session's name as this chat knows it, so
	// the two keep one name.
	SessionName *SessionName `json:"sessionName,omitempty"`
	// Wrote is the files the chat's own tools wrote, where they are now
	// (KeepWrote, MoveWrote): its labels do not keep it from reading them.
	Wrote []WroteFile `json:"wrote,omitempty"`
	// Steered is the words of the person's steers that piko took into a
	// turn, as the person sent them (KeepSteered): a name in them counts as
	// the person's before the session's history brings the steer into the
	// chat.
	Steered []string `json:"steered,omitempty"`
	// Extra is the stored conversation's other fields and key order.
	Extra Extra `json:"-"`
}

// SessionName is what a chat knows of its pw code session's name: the
// session it is the name of, the name last seen there, and a title given
// here that has not reached the session yet. Given is that the name was
// given from here, and Was the name before it, which a listing may have for
// a moment yet.
type SessionName struct {
	Session string `json:"session"`
	Seen    string `json:"seen,omitempty"`
	Rename  string `json:"rename,omitempty"`
	Given   bool   `json:"given,omitempty"`
	Was     string `json:"was,omitempty"`
}

// HarnessLink is the session an outside harness has for a conversation.
type HarnessLink struct {
	// ID is the harness, Session its session and Agent the way the person
	// chose for it to work ("" for its first).
	ID      string `json:"id"`
	Session string `json:"session,omitempty"`
	Agent   string `json:"agent,omitempty"`
	// Folder is where it works; Path is that folder in the main library,
	// "" for one outside it.
	Folder string `json:"folder,omitempty"`
	Path   string `json:"path,omitempty"`
	// LastMessage is the id of the last reply it gave here, so a later turn
	// tells it what came after.
	LastMessage string `json:"lastMessage,omitempty"`
	// Library and LabelScope are the conversation's scope as of its latest
	// message, which its Studio tool calls run in; Tools is the kinds of
	// tools the person left on (nil for all); ScopeNote is what it was last
	// told of the scope, and ScopeTold that scope by id.
	Library    []string   `json:"library,omitempty"`
	LabelScope []string   `json:"labelScope,omitempty"`
	Tools      *[]string  `json:"tools,omitempty"`
	ScopeNote  string     `json:"scopeNote,omitempty"`
	ScopeTold  *ScopeTold `json:"scopeTold,omitempty"`
}

// ScopeTold is the Scope a session was last told of, by id: its libraries
// (none where the Scope does not limit them), the name each was called by,
// and its labels. Note is the ScopeNote it goes with: where a link's
// ScopeNote is another, a version without ScopeTold wrote it since, and
// the record is not the session's. Before: what the session was told is
// not known by id (a link from before ScopeTold), and Names is empty.
type ScopeTold struct {
	Library []string `json:"library,omitempty"`
	Names   []string `json:"names,omitempty"`
	Labels  []string `json:"labels,omitempty"`
	Note    string   `json:"note,omitempty"`
	Before  bool     `json:"before,omitempty"`
}

// PWCodeLink is a conversation's pw code session: the site whose daemon
// holds it ("local" for this host's), its id, the folder it works in,
// its PW Code on the web address, and when the Studio made it.
type PWCodeLink struct {
	// Extra is the stored link's other fields and key order (linkextra.go).
	Extra     Extra  `json:"-"`
	Site      string `json:"site"`
	Session   string `json:"session"`
	Workspace string `json:"workspace,omitempty"`
	URL       string `json:"url,omitempty"`
	Model     string `json:"model,omitempty"`
	CreatedAt string `json:"createdAt"`
	// LastMessage is the id of the last reply the session gave here, so
	// a later turn tells it what came after (a reply from the Studio
	// assistant, say).
	LastMessage string `json:"lastMessage,omitempty"`
	// MCPURL is where the session reaches this Studio's MCP server.
	MCPURL string `json:"mcpUrl,omitempty"`
	// Library and LabelScope are the conversation's scope as of its latest
	// message, which the session's Studio tool calls run in; Tools is the
	// kinds of tools the person left on (nil for all); ScopeNote is what
	// the session was last told of the scope, and ScopeTold that scope by
	// id.
	Library    []string   `json:"library,omitempty"`
	LabelScope []string   `json:"labelScope,omitempty"`
	Tools      *[]string  `json:"tools,omitempty"`
	ScopeNote  string     `json:"scopeNote,omitempty"`
	ScopeTold  *ScopeTold `json:"scopeTold,omitempty"`
	// Continued: the session began outside this Studio (in a terminal, or
	// in PW Code on the web) and the person continued it here from the
	// Code page. The Studio never archives or replaces such a session.
	// Machine and MachineName are its machine as the platform lists it.
	Continued bool `json:"continued,omitempty"`
	// ModelNote says why the session runs on Model when the Studio moved
	// it there from pw code's own model, which the AI connection does not
	// offer.
	ModelNote string `json:"modelNote,omitempty"`
	// ModelFrom is the model the session was moved off, with ModelNote.
	ModelFrom string `json:"modelFrom,omitempty"`
	// Relay: the session runs on another of the person's machines and
	// the chat drives it through the platform's relay as them, so it
	// stays where it is (Site is then pwcode.RelaySite(Machine)).
	Relay bool `json:"relay,omitempty"`
	// Endpoint is the endpoint of piko's list the session is on, by name,
	// where the Studio's endpoint daemon holds it: the chat stays there,
	// whatever the Studio's sign-in becomes, until the person picks
	// another model in it.
	Endpoint string `json:"endpoint,omitempty"`
	// EndpointURL is the endpoint's address the chat is sent to: where its
	// session was made, or where the person said to go on.
	EndpointURL string `json:"endpointUrl,omitempty"`
	Machine     string `json:"machine,omitempty"`
	MachineName string `json:"machineName,omitempty"`
	// HostOf is the machine a relayed chat started on, a resource, when the
	// chat moved to the pw code daemon on that resource's host that had its
	// session open (chat/pwcodehost.go); Machine is then that daemon's.
	HostOf string `json:"hostOf,omitempty"`
	// HeldOn is the host where another pw code has the session open, which
	// is none of the person's machines the Studio could move the chat to;
	// empty once the session is free.
	HeldOn string `json:"heldOn,omitempty"`
	// ToolsError is why the session lacked the Studio's tools at the last
	// message, after a retry; empty when it had them.
	ToolsError string `json:"toolsError,omitempty"`
	// Persona is the agent instructions the conversation chose when its
	// session was made, "" for none: a session with instructions works in
	// agents/<persona>/, whose AGENTS.md carries them.
	Persona string `json:"persona,omitempty"`
	// Picked: Workspace is a folder the person chose as the chat started,
	// so a later session of the chat works there too, and instructions go
	// into its session rather than into the folder.
	Picked bool `json:"picked,omitempty"`
	// Gone: what the chat's view was told when pw code no longer had its
	// session (a cloud cluster destroyed, say). The chat shows its own
	// thread until its next message starts a session, with a new link.
	Gone string `json:"gone,omitempty"`
	// Moved: Gone says that the chat goes on in the Studio's own pw code,
	// its session still in the computer's.
	Moved bool `json:"moved,omitempty"`
	// Replaced: the chat started Session itself, in place of the one it
	// continued.
	Replaced bool `json:"replaced,omitempty"`
	// HasTools: a session on another machine that started with this
	// Studio's tools in pw code there. Untold: it has not been given the
	// Studio's instructions yet, which its first message brings.
	HasTools bool `json:"hasTools,omitempty"`
	Untold   bool `json:"untold,omitempty"`
	// Owed: the chat's turns the session has not seen, which a command run
	// in it did not bring and the next message there does.
	Owed *PWCodeOwed `json:"owed,omitempty"`
	// Filled is the session and the chat's last message, as a read of the
	// session's history last found every turn ended and the chat filled
	// from it (MarkFilled). piko adds to a chat's turns only before they
	// end, and a new turn of the chat's is a new message of the chat's
	// first: while that message is still the chat's last, the chat lacks
	// nothing the history has (PikoFilled).
	Filled string `json:"filled,omitempty"`
	// RepliesRead is the session and the chat's last message, as a read of
	// the session found no reply for a message of the chat's that lacks
	// one (LacksPikoReply): not read for it again before another.
	RepliesRead string `json:"repliesRead,omitempty"`
}

// MarkFilled marks the chat filled from its session as of tip, the chat's
// last message.
func (l *PWCodeLink) MarkFilled(tip string) { l.Filled = l.Session + " " + tip }

// PikoFilled: the chat lacks nothing its session's history has, as of the
// last read of it (PWCodeLink.Filled).
func (c *Conversation) PikoFilled() bool {
	if c == nil || c.PWCode == nil || c.PWCode.Filled == "" {
		return false
	}
	tip := c.pikoTip()
	return tip != "" && c.PWCode.Filled == c.PWCode.Session+" "+tip
}

// pikoTip is the chat's last message: the end of the thread it shows.
func (c *Conversation) pikoTip() string {
	if c.ActiveBranchID != nil && *c.ActiveBranchID != "" {
		return *c.ActiveBranchID
	}
	if n := len(c.Messages); n > 0 {
		return c.Messages[n-1].ID
	}
	return ""
}

// clone is a copy for one holder to change; nil for nil. What its fields
// point to is replaced, never changed in place.
func (l *PWCodeLink) clone() *PWCodeLink {
	if l == nil {
		return nil
	}
	d := *l
	return &d
}

// BegunElsewhere: the session is one the chat continued, and not one the
// Studio started for it (Picked, Replaced).
func (l *PWCodeLink) BegunElsewhere() bool { return l.Continued && !l.Picked && !l.Replaced }

// PWCodeOwed is a chat's turns after one message ("" for its start), up to
// another.
type PWCodeOwed struct {
	After string `json:"after,omitempty"`
	Upto  string `json:"upto"`
}

type conversationFields Conversation

var conversationKeys = keys("id", "title", "owner", "createdAt", "updatedAt", "lastTurnAt", "activeBranchId", "messages", "pwcode", "harness", "engine", "sessionName", "wrote")

// MarshalJSON writes the fields in their declared order over the stored object.
func (c Conversation) MarshalJSON() ([]byte, error) {
	return marshalWith(c.Extra, conversationFields(c))
}

// UnmarshalJSON reads a stored conversation.
func (c *Conversation) UnmarshalJSON(b []byte) error {
	var v conversationFields
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	x, err := readExtra(b, conversationKeys)
	*c, c.Extra = Conversation(v), x
	return err
}

// AnsweredBy is what answers the conversation when nothing is picked for
// a message: the engine it keeps (the last to answer it, or the one the
// person switched it to); for one stored before that was kept, the engine
// of its last reply (pw code's are pwc- and pwh- messages, notes are not
// replies), or "pwcode" for a chat that continues a session; "" for a chat
// nothing has answered yet, which a new chat's default answers.
func (c *Conversation) AnsweredBy() string {
	if c.Engine != "" {
		return c.Engine
	}
	for i := len(c.Messages) - 1; i >= 0; i-- {
		m := c.Messages[i]
		if m.Role != "assistant" || strings.HasPrefix(m.ID, "note-") {
			continue
		}
		if strings.HasPrefix(m.ID, "pwc-") || strings.HasPrefix(m.ID, "pwh-") || (m.Model != nil && PikoReply(*m.Model)) {
			return "pwcode"
		}
		return "studio"
	}
	if c.PWCode != nil && c.PWCode.Continued {
		return "pwcode"
	}
	return ""
}

// OwnerName is the owner, ” for none.
func (c *Conversation) OwnerName() string {
	if c.Owner == nil {
		return ""
	}
	return *c.Owner
}

// Clone is a deep enough copy for the read-time decorations.
func (c *Conversation) Clone() *Conversation {
	d := *c
	d.PWCode = c.PWCode.clone()
	if c.Harness != nil {
		l := *c.Harness
		d.Harness = &l
	}
	if c.SessionName != nil {
		n := *c.SessionName
		d.SessionName = &n
	}
	d.Wrote = append([]WroteFile(nil), c.Wrote...)
	d.Steered = append([]string(nil), c.Steered...)
	d.Messages = make([]Message, len(c.Messages))
	for i, m := range c.Messages {
		d.Messages[i] = m
		if m.Parts != nil {
			d.Messages[i].Parts = append([]Part(nil), m.Parts...)
		}
	}
	return &d
}
