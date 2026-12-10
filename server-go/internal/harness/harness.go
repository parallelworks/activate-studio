// Package harness is what the Studio asks of an agent harness it does not
// build in: a program of its own that answers a chat (it plans, runs
// commands, writes files), which the Studio starts sessions in, sends the
// person's messages to and follows. A driver implements Harness for one
// such program (internal/harness/ursa); the chat (internal/chat,
// harnesschat.go) knows none of them by name, so another is added by
// registering its driver.
//
// pw code and the Studio assistant answer chats by paths of their own
// (internal/chat): they hold approvals, sign-ins and a session view that
// no other harness has.
package harness

import "context"

// Agent is one way a harness works, which the person chooses for a chat:
// an agent of its own, or one of its modes.
type Agent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Hint string `json:"hint"`
}

// Info is what a harness is, for the chat's menu.
type Info struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Hint string `json:"hint"`
	// Agents are the ways it works, the first the one a chat starts with.
	Agents []Agent `json:"agents"`
}

// Model is the model a session's turns run on: an OpenAI-compatible
// endpoint and the key it takes. The Studio gives a harness its own relay
// (internal/chat, harnessmodel.go), never the person's key.
type Model struct {
	ID      string
	BaseURL string
}

// Tools is the MCP server whose tools a session gets, and its bearer.
type Tools struct {
	URL    string
	Bearer string
}

// Spec is a session to open.
type Spec struct {
	// Session is the one to go on with, "" for a new one. A harness that no
	// longer has it makes another, and the one it opened says so by its id.
	Session string
	// Title names a new session, and Workspace is the folder it works in.
	Title     string
	Workspace string
	Model     Model
	Tools     Tools
}

// Message is the person's message.
type Message struct {
	Text string
	// Agent is the way the person chose for it to work (Info.Agents).
	Agent string
}

// Kind is what an event of a turn says.
type Kind int

const (
	// Text is words of the answer.
	Text Kind = iota
	// Progress is a line on what it is doing.
	Progress
	// ToolCall is a tool it calls, ToolResult how that ended.
	ToolCall
	ToolResult
	// Failed is why the turn ended without an answer.
	Failed
)

// Event is one thing a turn did.
type Event struct {
	Kind Kind
	// Text is the answer's words, the line of progress, the tool's result
	// or the failure.
	Text string
	// CallID, Tool and Args are the tool call's; Bad marks a result that
	// is a failure.
	CallID, Tool, Args string
	Bad                bool
}

// File is a file in a session's workspace, by its path there.
type File struct {
	Path string
	Size int64
	// Version changes when the file does.
	Version string
}

// Session is one open session.
type Session interface {
	ID() string
	// Send starts a turn with the message, and returns its id.
	Send(ctx context.Context, m Message) (string, error)
	// Follow passes on the turn's events until it ends. An error is the
	// harness having gone, not the turn having failed (Failed).
	Follow(ctx context.Context, turn string, on func(Event)) error
	// Cancel ends the turn.
	Cancel(ctx context.Context, turn string) error
	// Files are the files in its workspace.
	Files(ctx context.Context) ([]File, error)
}

// Harness is one outside harness.
type Harness interface {
	Info() Info
	// Unavailable says why it cannot answer here, in a line for the person,
	// "" when it can. It is asked often, so it is cheap and starts nothing.
	Unavailable() string
	// Relays says whether a session takes the model it is given
	// (Spec.Model), rather than one the harness has.
	Relays() bool
	// Check starts the harness where it is not running, and says where it
	// is: its command, or its address.
	Check(ctx context.Context) (string, error)
	// Open opens a session, starting the harness where it is not running.
	Open(ctx context.Context, s Spec) (Session, error)
	// Stop ends what the Studio started.
	Stop()
}

// Changed is the files of after that before does not have, or has at
// another version, in after's order.
func Changed(before, after []File) []File {
	had := make(map[string]string, len(before))
	for _, f := range before {
		had[f.Path] = f.Version
	}
	var out []File
	for _, f := range after {
		if v, ok := had[f.Path]; !ok || v != f.Version {
			out = append(out, f)
		}
	}
	return out
}
