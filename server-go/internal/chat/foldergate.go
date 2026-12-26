package chat

import (
	"context"
	"encoding/json"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"net/http"
	"slices"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// keepGateRefused keeps the person's message of a send the folder gate
// refused (f) in their own chat, as not sent with the gate's reason, as one
// refused once its reply began is (keepRefused): the chat the page made
// for it is not left empty, and the words are there with Retry when it is
// opened again. Nothing else of the request is read.
func (m *Module) keepGateRefused(r *http.Request, f *foldergate.Refusal) {
	if !m.known() {
		return
	}
	rb, err := reqbody.Read(r)
	if err != nil || !rb.Present {
		return
	}
	var body streamBody
	if json.Unmarshal(rb.Raw, &body) != nil {
		return
	}
	id := deref(body.ConversationID)
	c := m.Conv.Get(id)
	if c == nil {
		return
	}
	if _, err := m.ownChat(r, id); err != nil {
		return
	}
	if c.PWCode != nil && c.PWCode.Session != "" {
		if _, err := m.ownPWChat(r, id); err != nil {
			return
		}
	}
	m.keepRefused(r, id, &body, f.Reason, false)
}

// foldersOn reports whether the shared library follows its folders'
// permissions now; false where nothing has said so.
func (m *Module) foldersOn() bool { return m.A.FolderGateOn() }

// mainGate is nil where r may reach the shared library (foldergate): the
// second line for what reads it with no request of its own.
func (m *Module) mainGate(r *http.Request) error {
	return foldergate.Require(reqCtx(r), m.foldersOn())
}

// folderRefusal is the result of a call of tool name that the shared
// library's folder permissions stop (foldergate), nil where it may run.
// custom and remote are a command from Settings and a tool of an attached
// MCP server.
func (m *Module) folderRefusal(r *http.Request, name string, args map[string]any, ctx ToolCtx, custom, remote bool) *Outcome {
	if !m.foldersOn() {
		return nil
	}
	e, known := foldergate.Tools[name]
	switch {
	case remote:
		e = foldergate.Entry{}
	case custom:
		e = foldergate.CustomTool
	case !known:
		e = foldergate.Unlisted
	}
	admin := false
	if r != nil {
		admin, _ = mainlib.AdminRequest(m.A, r)
	}
	var shared bool
	if e.Target == foldergate.Location {
		// A location may sit inside another argument (a transfer's
		// source); one that is not one of the person's own libraries
		// counts as the shared library's.
		for _, l := range foldergate.LibraryLocations(args) {
			if foldergate.LocationIsShared(r, l) {
				shared = true
			}
		}
	} else {
		shared = m.callTouchesShared(r, name, args, ctx)
	}
	f := foldergate.DecideTool(true, e, shared, admin)
	if !admin && m.A.FolderState() == app.FoldersNotKnown {
		f = foldergate.DecideToolNotKnown(e, shared)
	}
	if f == nil {
		return nil
	}
	return &Outcome{Result: f.Reason, Summary: "folder permissions", Failed: true}
}

// folderMark is r and ctx for a call of tool name that the first line let
// through, marked where the tool is not built to read the shared library,
// so that the place where its library becomes the shared one refuses it all
// the same (foldergate's second line).
func (m *Module) folderMark(r *http.Request, name string, ctx ToolCtx, custom, remote bool) (*http.Request, ToolCtx) {
	if !m.foldersOn() || r == nil {
		return r, ctx
	}
	e, known := foldergate.Tools[name]
	switch {
	case remote:
		return r, ctx
	case custom:
		e = foldergate.CustomTool
	case !known:
		e = foldergate.Unlisted
	}
	admin, _ := mainlib.AdminRequest(m.A, r)
	c := foldergate.ClosedFor(e, admin)
	if !admin && m.A.FolderState() == app.FoldersNotKnown {
		c = foldergate.NotKnownRefusal()
	}
	ctx.closed, ctx.marked = c, true
	if c == nil {
		return r.WithContext(foldergate.Open(r.Context())), ctx
	}
	return r.WithContext(foldergate.Close(r.Context(), c)), ctx
}

// callTouchesShared reports whether a tool call is about the shared
// library: the library it names, at the front of its path or in its library
// argument, else the chat's scope. True where that is not clear.
func (m *Module) callTouchesShared(r *http.Request, name string, args map[string]any, ctx ToolCtx) bool {
	if lib, ok := m.placeOfCall(r, name, args, ctx); ok {
		return lib == libraries.PrimaryID
	}
	var names []string
	if r != nil {
		if v := jsTrim(jsString(m.libraryFromPath(r, args)["library"])); v != "" {
			names = []string{v}
		}
	}
	if names == nil {
		all, asked := libraries.ScopeIDs(libraryArg(args["library"]))
		names = asked
		if all {
			names = []string{libraries.All}
		}
	}
	if len(names) == 0 {
		if len(ctx.Library) == 0 {
			return true
		}
		names = ctx.Library
	}
	if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, libraries.All) }) {
		// "all" is the chat's libraries where the person chose some
		// (withinScope): the shared one only where it is one of them.
		if !scopeChosen(ctx.Library) {
			return true
		}
		names = ctx.Library
	}
	for _, n := range names {
		id := n
		if r != nil {
			id = m.scopeID(n, ctx)
		}
		if id == "" || id == libraries.PrimaryID {
			return true
		}
	}
	return false
}

// reqCtx is r's context, or the background one where there is no request.
func reqCtx(r *http.Request) context.Context {
	if r == nil {
		return context.Background()
	}
	return r.Context()
}

// gate is the context a call carries to the places where a library becomes
// the shared one (libraries.Registry.Get): closed where folderMark closed
// the call, open where it let it through, and unmarked, so refused while
// the setting is on, where it never saw it.
func (c ToolCtx) gate() context.Context {
	switch {
	case c.closed != nil:
		return foldergate.Close(context.Background(), c.closed)
	case c.marked:
		return foldergate.Open(context.Background())
	}
	return context.Background()
}

// placeOfCall is the library a tool that works in one place (writes, edits,
// moves, copies, renames, deletes) will work in, found the way the tool
// finds it (toolPlace, opPlace, a delete's bucket or the main library), so
// the first line decides on what the call will do, the chat's scope and
// the fallback to the main library included. It is found on a request
// already closed to the shared library, so finding it reads nothing
// there. ok is false for a tool that does not work in one place, and where
// the place is not found: the names in the call decide then.
func (m *Module) placeOfCall(r *http.Request, name string, args map[string]any, ctx ToolCtx) (string, bool) {
	if r == nil {
		return "", false
	}
	closed := r.WithContext(foldergate.Close(r.Context(), foldergate.NotKnownRefusal()))
	switch name {
	case "write_kb_file", "edit_kb_file":
		rel := edgeSlashes.ReplaceAllString(jsTrim(argString(args, "path")), "")
		creating := name == "write_kb_file" && !argTrue(args, "append") && !argTrue(args, "overwrite")
		p, _, _, ask, err := m.toolPlace(closed, ctx, args, rel, creating)
		switch {
		case err != nil:
			// Not found: decided by the names in the call, as for any tool.
			return "", false
		case ask != nil:
			// Asks the person where: nothing is written.
			return "", true
		}
		return p.id(), true
	case "copy_kb_files", "move_kb_files", "rename_kb_file":
		key := "paths"
		if name == "rename_kb_file" {
			key = "path"
		}
		p, _, err := m.opPlace(closed, ctx, args, pathArgs(args[key]))
		if err != nil {
			return "", false
		}
		return p.id(), true
	case "delete_kb_files":
		if p, _, ok, _ := m.bucketDeletePlace(closed, pathArgs(args["paths"])); ok {
			return p.id(), true
		}
		return libraries.PrimaryID, true
	}
	return "", false
}
