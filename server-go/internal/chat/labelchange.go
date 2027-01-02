package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A chat's labels hold for the tools that change files too. Such a tool
// works on the files the chat may read (chatLabels); for any other it
// answers as read_kb_file does, the same for one that is not there, and it
// does the rest of the call. What would bring files the chat may not read
// into the limit (one of the chat's labels put on them, or a folder that
// holds them moved or copied to where such a label covers it) is not done
// by the call: the Studio's own assistant asks the person with a card
// (labelAsk), and elsewhere, such as in piko, the answer says what the
// person can do.

// labelsHoldChanges is what the model is told of it.
const labelsHoldChanges = " The tools that change files, and show_in_viewer, take only those files too."

// toChange is how the person can have a file left out changed.
const toChange = "The person can name it in a message, or set the label in the Library, to have it read and changed."

// holdsLabels are the tools held here to a chat's labels. delete_kb_files,
// which always asks, is held before it does (deleteLimited).
var holdsLabels = map[string]func(*Module, *http.Request, map[string]any, ToolCtx) *labelPlan{
	"apply_labels":   (*Module).labelingPlan,
	"move_kb_files":  (*Module).planMove,
	"copy_kb_files":  (*Module).planCopy,
	"rename_kb_file": (*Module).planRename,
	"edit_kb_file":   (*Module).planEdit,
	"write_kb_file":  (*Module).planWrite,
}

// labelPlan is what of a call may be done: run with args where run says
// so, and left, the lines for the paths that are not. ask is the part the
// person may allow.
type labelPlan struct {
	run  bool
	args map[string]any
	left []string
	ask  *labelAsk
}

// labelAsk is the part of a call that would bring files the chat may not
// read into its labels, for the person to allow.
type labelAsk struct {
	args    map[string]any
	items   []labelItem
	lines   []string // of left, those a yes does
	target  string   // the folder, for a move or a copy
	labels  []string // of the chat's, those added
	library string   // its name, where the chat names libraries
	done    bool     // the rest of the call is done, which a no leaves
}

// heldToLabels is a tool's run with the chat's labels held.
func (m *Module) heldToLabels(name string, fn func(*Module, *http.Request, map[string]any, ToolCtx) (*Outcome, error)) func(*Module, *http.Request, map[string]any, ToolCtx) (*Outcome, error) {
	plan := holdsLabels[name]
	if plan == nil {
		return fn
	}
	return func(m *Module, r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
		if len(ctx.LabelScope) == 0 || ctx.labelsAllowed || m.Corpus == nil {
			return fn(m, r, args, ctx)
		}
		p := plan(m, r, args, ctx)
		if p == nil {
			return fn(m, r, args, ctx)
		}
		if !p.run {
			return &Outcome{Result: strings.Join(p.left, "\n"), Summary: "outside this chat's labels", Failed: true, ask: p.ask}, nil
		}
		o, err := fn(m, r, p.args, ctx)
		if len(p.left) == 0 {
			return o, err
		}
		if err != nil {
			// What the rest of the call came to, with what was left out.
			o = &Outcome{Result: "Tool error: " + err.Error(), Summary: "error", Failed: true}
		}
		o.Result = strings.TrimSpace(o.Result + "\n" + strings.Join(p.left, "\n"))
		o.Summary += ", " + itoaInt(len(p.left)) + " outside this chat's labels"
		if o.ask = p.ask; o.ask != nil {
			o.ask.done = !o.Failed
		}
		return o, nil
	}
}

/* ---- what a path holds ---- */

// labelItem is a path of a call, as the chat may reach it.
type labelItem struct {
	rel string
	// may: the chat may read the file, or the person named the folder, or
	// the chat may read all there is in it. why is why not.
	may bool
	why string
	// dir, there: a folder; something is at rel.
	dir, there bool
	// unread is how many files at rel the chat may not read; more, that
	// there may be others, not counted.
	unread int
	more   bool
}

func (i labelItem) opens() bool { return i.unread > 0 || i.more }

// shown is the item on the card.
func (i labelItem) shown() string {
	switch {
	case !i.dir:
		return i.rel
	case i.unread == 0:
		return i.rel + "/ (a folder)"
	case i.more:
		return i.rel + "/ (a folder, more than " + countOf(i.unread, "file", "files") + ")"
	}
	return i.rel + "/ (a folder, " + countOf(i.unread, "file", "files") + ")"
}

// What a look through a folder stops at.
const maxLooked, maxLookedDirs = 5000, 500

var lookedFor = 10 * time.Second

// labelItems looks at each of rels in lib.
func (m *Module) labelItems(c context.Context, l *chatLabels, rels []string) []labelItem {
	out := make([]labelItem, len(rels))
	c, cancel := context.WithTimeout(c, lookedFor)
	defer cancel()
	above := map[string][]kb.Entry{}
	for i, rel := range rels {
		it := labelItem{rel: rel}
		clean := cleanRel(rel)
		it.why = l.refuses(clean)
		it.may = it.why == ""
		if it.may && l.covers(clean) {
			it.there = true
			out[i] = it
			continue
		}
		if clean == "" {
			it.dir, it.there = true, true
		} else {
			dir := parentOf(clean)
			list, ok := above[dir]
			if !ok {
				list, _ = m.folderEntries(c, l.lib, dir)
				above[dir] = list
			}
			for _, e := range list {
				if e.Name == path.Base(clean) {
					it.there, it.dir = true, e.Type == "dir"
				}
			}
		}
		switch {
		case !it.dir:
			if it.there && !it.may {
				it.unread = 1
			}
		default:
			var some bool
			it.unread, it.more, some = m.unreadIn(c, l, clean)
			if !it.may && (some && !it.opens() || clean != "" && l.said().namesFolder(l.lib, clean)) {
				it.may, it.why = true, ""
			}
		}
		out[i] = it
	}
	return out
}

// unreadIn counts the files under dir the chat may not read. more is that
// not all was looked at; some, that there is a file in it.
func (m *Module) unreadIn(c context.Context, l *chatLabels, dir string) (n int, more, some bool) {
	queue, files := []string{dir}, 0
	for at := 0; at < len(queue); at++ {
		if at >= maxLookedDirs || files >= maxLooked || c.Err() != nil {
			return n, true, some
		}
		list, err := m.folderEntries(c, l.lib, queue[at])
		if err != nil {
			more = true
			continue
		}
		for _, e := range list {
			if e.Type == "dir" {
				queue = append(queue, e.Path)
				continue
			}
			files++
			some = true
			if l.refuses(cleanRel(e.Path)) != "" {
				n++
			}
		}
	}
	return n, more, some
}

/* ---- the plans ---- */

func withPaths(args map[string]any, lib string, rels []string) map[string]any {
	list := make([]any, len(rels))
	for i, s := range rels {
		list[i] = s
	}
	return withArg(withArg(args, "library", lib), "paths", list)
}

// notDone is a path's line where the call did not take it.
func notDone(shown, did, why string) string { return shown + " was not " + did + ": " + why }

// holdsOthers is why i is not brought into the limit by the call itself. A
// file, or a folder the person did not name, gets the words of one that is
// not there.
func holdsOthers(i labelItem, ctx ToolCtx) string {
	if !i.may {
		return i.why
	}
	return "this chat's Scope is limited to files " + search.WithLabels(ctx.LabelScope) + ", and this folder holds files that are not, which would then be read. The person can name those files in a message, or set the label in the Library."
}

// labelingPlan is apply_labels: labels change on the files the chat may
// read. One of the chat's labels on any other is the person's to allow.
func (m *Module) labelingPlan(r *http.Request, args map[string]any, ctx ToolCtx) *labelPlan {
	args = m.libraryFromPath(r, args)
	want := jsTrim(argString(args, "library"))
	if want == "" && len(ctx.Library) > 0 {
		d, err := defaultLibrary(ctx)
		if err != nil {
			return nil // said by the tool, which changes nothing then
		}
		want = d
	}
	lib, err := m.namedLibrary(want, ctx)
	if err != nil {
		return nil
	}
	if lib.Primary && mainLibraryWritable(r) != nil {
		return nil
	}
	l := m.chatLabels(reqCtx(r), lib, ctx)
	l.how = toChange
	var into []string
	scope := kb.WantedLabels(ctx.LabelScope)
	for _, a := range kb.WantedLabels(csvList(args, "add")) {
		if contains(scope, a) {
			into = append(into, a)
		}
	}
	rels := []string{}
	for _, p := range csvList(args, "paths") {
		rels = append(rels, edgeSlashes.ReplaceAllString(p, ""))
	}
	p := &labelPlan{}
	var do []string
	ask := &labelAsk{labels: into}
	for _, i := range m.labelItems(reqCtx(r), l, rels) {
		switch {
		case i.may && (len(into) == 0 || !i.opens()):
			do = append(do, i.rel)
		case len(into) > 0 && i.there && i.opens():
			line := notDone(orStr(i.rel, lib.Label), "changed", holdsOthers(i, ctx))
			ask.items, ask.lines = append(ask.items, i), append(ask.lines, line)
			p.left = append(p.left, line)
		default:
			p.left = append(p.left, notDone(i.rel, "changed", i.why))
		}
	}
	return m.planned(p, ask, args, lib.ID, do, len(rels))
}

// planned completes a plan for a call on a list of paths.
func (m *Module) planned(p *labelPlan, ask *labelAsk, args map[string]any, lib string, do []string, all int) *labelPlan {
	p.run, p.args = len(do) > 0 || all == 0, args
	if len(do) < all {
		p.args = withPaths(args, lib, do)
	}
	if len(ask.items) > 0 {
		rels := make([]string, len(ask.items))
		for i, it := range ask.items {
			rels[i] = it.rel
		}
		ask.args = withPaths(args, lib, rels)
		p.ask = ask
	}
	return p
}

// labelPlace is the library a move or a copy works in and its paths there,
// without those it cannot tell a library for and the chat may not read:
// they are left, as one that is there and not labeled is.
func (m *Module) labelPlace(r *http.Request, ctx ToolCtx, args map[string]any, paths []string, did string) (p place, rels, left []string, err error) {
	for {
		p, rels, err = m.fromPlace(r, ctx, args, paths)
		if err == nil || len(paths) == 0 || !m.notFoundQuietly(r, ctx, args, paths[0]) {
			return p, rels, left, err
		}
		left = append(left, notDone(paths[0], did, outsideLabels(ctx, toChange)))
		if paths = paths[1:]; len(paths) == 0 {
			return place{}, nil, left, nil
		}
	}
}

// notFoundQuietly is whether a path that names no library is in none the
// tool looks in (or in two), which is not said of one the person did not
// name.
func (m *Module) notFoundQuietly(r *http.Request, ctx ToolCtx, args map[string]any, rel string) bool {
	if _, _, named, err := m.namedPlace(r, argString(args, "library"), rel); err != nil || named {
		return false
	}
	if _, _, _, _, err := m.toolPlace(r, ctx, args, rel, false); err == nil {
		return false
	}
	return !m.personNamed(ctx, rel)
}

// personNamed is whether the person named rel, or a tool of the chat wrote
// it, in any of the chat's libraries.
func (m *Module) personNamed(ctx ToolCtx, rel string) bool {
	said, rel := m.personSaid(ctx), cleanRel(rel)
	for _, l := range m.viewerLibraries(ctx) {
		if said.reads(l, rel) || said.namesFolder(l, rel) {
			return true
		}
	}
	return false
}

// limitOf is the chat's labels in p.
func (m *Module) limitOf(r *http.Request, p place, ctx ToolCtx) *chatLabels {
	lib, err := m.namedLibrary(p.id(), ctx)
	if err != nil {
		// Its labels cannot be read then; what was named or written counts.
		lib = libraries.Library{ID: p.id(), Label: p.label()}
	}
	l := m.chatLabels(reqCtx(r), lib, ctx)
	l.how = toChange
	return l
}

func (m *Module) planMove(r *http.Request, args map[string]any, ctx ToolCtx) *labelPlan {
	return m.planInto(r, args, ctx, true)
}

func (m *Module) planCopy(r *http.Request, args map[string]any, ctx ToolCtx) *labelPlan {
	return m.planInto(r, args, ctx, false)
}

// planInto is a move or a copy: of what the chat may read, and where a
// folder that holds more goes to where one of its labels covers it, that
// is the person's to allow.
func (m *Module) planInto(r *http.Request, args map[string]any, ctx ToolCtx, move bool) *labelPlan {
	did := map[bool]string{true: "moved", false: "copied"}[move]
	paths := pathArgs(args["paths"])
	if len(paths) == 0 || len(paths) > maxFileOps {
		return nil
	}
	p, rels, left, err := m.labelPlace(r, ctx, args, paths, did)
	if err != nil {
		return nil
	}
	if len(rels) == 0 {
		return &labelPlan{left: left}
	}
	raw, _ := args["dest"].(string)
	if m.refusal(r, p, raw, move) != nil {
		return nil // nothing is done: the tool says why
	}
	dest, name := "", jsTrim(argString(args, "name"))
	stays := jsTrim(raw) == ""
	if !stays {
		d, err := m.destIn(r, p, raw)
		if err != nil {
			return nil
		}
		dest = folderArg(d)
	}
	l := m.limitOf(r, p, ctx)
	plan := &labelPlan{left: left}
	ask := &labelAsk{target: orStr(dest, p.label())}
	if m.spacesFor(r) {
		ask.library = p.label()
	}
	var do []string
	for _, i := range m.labelItems(reqCtx(r), l, rels) {
		switch {
		case !i.may:
			plan.left = append(plan.left, notDone(p.shown(i.rel), did, i.why))
		case i.dir && i.opens():
			to := dest
			if stays {
				to = parentOf(cleanRel(i.rel))
			}
			if !l.covers(to) && !l.covers(path2(to, orStr(name, path.Base(i.rel)))) {
				do = append(do, i.rel)
				continue
			}
			line := notDone(p.shown(i.rel), did, holdsOthers(i, ctx))
			ask.items, ask.lines = append(ask.items, i), append(ask.lines, line)
			plan.left = append(plan.left, line)
		default:
			do = append(do, i.rel)
		}
	}
	return m.planned(plan, ask, args, p.id(), do, len(paths))
}

// planRename is rename_kb_file, a move of one path where it is.
func (m *Module) planRename(r *http.Request, args map[string]any, ctx ToolCtx) *labelPlan {
	one := pathArgs(args["path"])
	if len(one) != 1 || jsTrim(argString(args, "name")) == "" {
		return nil
	}
	p := m.planInto(r, map[string]any{"paths": []any{one[0]}, "name": args["name"], "library": args["library"]}, ctx, true)
	if p == nil {
		return nil
	}
	p.args = args
	for i := range p.left {
		p.left[i] = strings.Replace(p.left[i], " was not moved: ", " was not renamed: ", 1)
	}
	if p.ask != nil {
		for i := range p.ask.lines {
			p.ask.lines[i] = strings.Replace(p.ask.lines[i], " was not moved: ", " was not renamed: ", 1)
		}
		p.ask.args = withArg(withArg(args, "library", p.ask.args["library"]), "path", p.ask.items[0].rel)
	}
	return p
}

func refusedPlan(shown, did, why string) *labelPlan {
	return &labelPlan{left: []string{notDone(shown, did, why)}}
}

// planEdit is edit_kb_file: a file the chat may not read is not looked in,
// as the answer to an edit tells what is in it.
func (m *Module) planEdit(r *http.Request, args map[string]any, ctx ToolCtx) *labelPlan {
	rel := edgeSlashes.ReplaceAllString(jsTrim(argString(args, "path")), "")
	if rel == "" {
		return nil
	}
	p, in, _, _, err := m.toolPlace(r, ctx, args, rel, false)
	if err != nil {
		if m.notFoundQuietly(r, ctx, args, rel) {
			return refusedPlan(rel, "changed", outsideLabels(ctx, toChange))
		}
		return nil
	}
	if why := m.limitOf(r, p, ctx).refuses(cleanRel(in)); why != "" {
		return refusedPlan(p.shown(in), "changed", why)
	}
	return &labelPlan{run: true, args: args}
}

// planWrite is write_kb_file: a new file is the chat's own; one that is
// there is added to or replaced, and a document is made from one, only
// where the chat may read it.
func (m *Module) planWrite(r *http.Request, args map[string]any, ctx ToolCtx) *labelPlan {
	rel := edgeSlashes.ReplaceAllString(argString(args, "path"), "")
	changes := argTrue(args, "append") || argTrue(args, "overwrite")
	source := edgeSlashes.ReplaceAllString(jsTrim(argString(args, "source")), "")
	if rel == "" || !changes && source == "" {
		return nil
	}
	p, in, _, ask, err := m.toolPlace(r, ctx, args, rel, !changes)
	if err != nil || ask != nil {
		if err != nil && changes && m.notFoundQuietly(r, ctx, args, rel) {
			return refusedPlan(rel, "written", outsideLabels(ctx, toChange))
		}
		return nil
	}
	l := m.limitOf(r, p, ctx)
	if source != "" {
		if q, rest, ok := m.splitNamed(r, source); ok && q.id() == p.id() {
			source = rest
		}
		if why := l.refuses(cleanRel(source)); why != "" {
			return refusedPlan(p.shown(in), "made from "+p.shown(source), why)
		}
	}
	if !changes {
		return nil
	}
	files := []string{in}
	if also, bad := alsoFormats(args["also"]); bad == "" {
		for _, f := range also {
			files = append(files, strings.TrimSuffix(in, path.Ext(in))+"."+f)
		}
	}
	for _, f := range files {
		if why := l.refuses(cleanRel(f)); why != "" && p.check(f) == nil && p.exists(f) {
			return refusedPlan(p.shown(f), "changed", why)
		}
	}
	return nil
}

// deleteLimited takes the files a chat may not read off a delete before
// its card is made: the arguments for the rest, whether any is left, and
// the lines for those taken off.
func (m *Module) deleteLimited(r *http.Request, raw string, ctx ToolCtx) (string, bool, []string) {
	if len(ctx.LabelScope) == 0 || m.Corpus == nil {
		return raw, true, nil
	}
	// The paths as the run will take them (computerpath.go).
	text, wrong := m.libraryPathsJSON(r, "delete_kb_files", raw, ctx)
	args := callArgs(text)
	paths := pathArgs(args["paths"])
	if wrong != nil || len(paths) == 0 {
		return raw, true, nil
	}
	limits := map[string]*chatLabels{}
	var keep []any
	var left []string
	for _, s := range paths {
		p, rel, ok := m.splitNamed(r, s)
		if !ok {
			p, rel = m.mainPlace(r), s
		}
		if limits[p.id()] == nil {
			limits[p.id()] = m.limitOf(r, p, ctx)
		}
		if why := limits[p.id()].refuses(cleanRel(rel)); why != "" {
			left = append(left, notDone(s, "deleted", why))
			continue
		}
		keep = append(keep, s)
	}
	if len(left) == 0 {
		return raw, true, nil
	}
	b, err := json.Marshal(withArg(args, "paths", keep))
	return string(b), err == nil && len(keep) > 0, left
}

/* ---- asking the person ---- */

// labelHold is what a held call keeps of a labelAsk for the answer.
type labelHold struct {
	Scope []string `json:"scope"`
}

// without is the outcome's text with the lines a yes does taken out: what
// was done already, and what stays left out.
func (a *labelAsk) without(result string) string {
	for _, l := range a.lines {
		result = strings.Replace(result, l, "", 1)
	}
	var out []string
	for _, l := range strings.Split(result, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// part is the card that asks.
func (a *labelAsk) part(tool, toolCallID, expiresAt string, scope []string) *jsonobj.Object {
	lines := make([]string, len(a.items))
	for i, it := range a.items {
		lines[i] = it.shown()
		if it.rel == "" {
			lines[i] = "The whole library"
		}
		if a.library != "" {
			lines[i] = a.library + "/" + lines[i]
		}
	}
	what := orStr(a.items[0].rel, "the whole library")
	if n := len(a.items); n > 1 {
		what = itoaInt(n) + " items"
	}
	header := ""
	switch tool {
	case "apply_labels":
		header = "Add the label " + strings.Join(a.labels, ", ") + " to " + what + "?"
	case "copy_kb_files":
		header = "Copy " + what + " into " + a.target + "?"
	case "rename_kb_file":
		header = "Rename " + what + "?"
	default:
		header = "Move " + what + " into " + a.target + "?"
	}
	reason := "This chat is limited to files " + search.WithLabels(scope) + ". These files would then be read in it."
	if a.done {
		reason += " The rest of the call is done already."
	}
	o := reqbody.O("kind", "approval", "id", toolCallID, "approvalKind", "confirm", "toolName", tool, "subject", "call",
		"header", header, "command", strings.Join(lines, "\n"),
		"reason", reason)
	o.SetValue("canAllowDirectory", false)
	o.SetValue("expiresAt", expiresAt)
	return o
}

// answerLabels runs a held labelAsk the person allowed, as them.
func (m *Module) answerLabels(r *http.Request, rec *HeldCall) (string, string, bool) {
	ctx := ToolCtx{ConversationID: &rec.ConversationID, LabelScope: rec.Labels.Scope, labelsAllowed: true}
	if id := userID(r); id != "" {
		ctx.UserID = &id
	}
	o, ok := m.executeInGo(r, rec.Tool, rec.Args, ctx)
	if !ok || o == nil {
		return "The " + rec.Tool + " tool is not available here; nothing ran.", "not run", true
	}
	return o.Result, o.Summary, o.Failed
}
