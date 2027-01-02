package chat

import (
	"context"
	"encoding/json"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A chat's labels (Scope) hold for the tools that look in the libraries:
// search_kb and query_corpus find and count only files that carry one,
// list_kb_dir lists those and the folders that lead to them, and
// read_kb_file and read_original read no other. They limit what the
// assistant looks for by itself: a file the person named in the chat,
// linked with @ or attached is read all the same (personSaid), and so is
// one the chat's own tools wrote (wrote). Where a library's labels cannot
// be read, no file of it is taken to carry one.

// labelsHold is what the model is told a chat's labels limit.
const labelsHold = "search_kb, read_kb_file, read_original, list_kb_dir and query_corpus give only files with one of those labels, their own or a folder's, in every library. A file the person names in a message, links with @ or attaches is read too, and so is one these tools wrote in this chat." + labelsHoldChanges

// toRead is how the person can have a file left out read.
const toRead = "The person can name the file in a message to have it read."

// outsideLabels is why a file is not read in a chat limited to labels, one
// that is not there included; how is what the person can do.
func outsideLabels(ctx ToolCtx, how string) string {
	return "this chat's Scope is limited to files " + search.WithLabels(ctx.LabelScope) + ", and this is not one of them. " + how
}

// chatLabels is which files of a library a chat limited to labels may
// read. The labels are read once, when first asked for.
type chatLabels struct {
	m      *Module
	c      context.Context
	lib    libraries.Library
	ctx    ToolCtx
	how    string // what the person can do, for a refusal
	named  *personSaid
	reach  *search.LabelReach
	unread error
}

func (m *Module) chatLabels(c context.Context, lib libraries.Library, ctx ToolCtx) *chatLabels {
	return &chatLabels{m: m, c: c, lib: lib, ctx: ctx, how: toRead}
}

func (l *chatLabels) said() *personSaid {
	if l.named == nil {
		l.named = l.m.personSaid(l.ctx)
	}
	return l.named
}

func (l *chatLabels) labels() *search.LabelReach {
	if l.reach == nil && l.unread == nil {
		l.reach, l.unread = l.m.Corpus.Search.LabelReach(l.c, l.lib, l.ctx.LabelScope)
	}
	return l.reach
}

// covers is whether one of the chat's labels holds at rel, its own or a
// folder's; where the labels cannot be read it is taken to.
func (l *chatLabels) covers(rel string) bool {
	r := l.labels()
	return r == nil || r.Has(rel)
}

// refuses is why rel (cleanRel) may not be read, "" where it may.
func (l *chatLabels) refuses(rel string) string {
	if l.said().reads(l.lib, rel) {
		return ""
	}
	r := l.labels()
	switch {
	case r == nil:
		return "this chat's Scope is limited to files " + search.WithLabels(l.ctx.LabelScope) + ", and " + l.lib.Label + " cannot be held to that: " + l.unread.Error() + ". " + l.how
	case !r.Has(rel):
		why := outsideLabels(l.ctx, l.how)
		if r.Part != "" {
			why += " (" + upperFirst(r.Part) + ".)"
		}
		return why
	}
	return ""
}

// labelRefusals is why each of paths, files of lib, may not be read in a
// chat limited to labels: nothing for one that may be.
func (m *Module) labelRefusals(c context.Context, lib libraries.Library, paths []string, ctx ToolCtx) map[string]string {
	if len(ctx.LabelScope) == 0 {
		return nil
	}
	l := m.chatLabels(c, lib, ctx)
	out := map[string]string{}
	for _, rel := range paths {
		if why := l.refuses(cleanRel(rel)); why != "" {
			out[rel] = why
		}
	}
	return out
}

// cleanRel is a path of a library as the index has it.
func cleanRel(rel string) string { return strings.Join(pathParts(rel), "/") }

// reachable is which of rels, files of p, this chat may read by what the
// person named, what its tools wrote and, where it has labels, those, by cleanRel. It
// is asked before a call changes them, for what it makes of them.
func (m *Module) reachable(ctx ToolCtx, p place, rels ...string) map[string]bool {
	out := map[string]bool{}
	if deref(ctx.ConversationID) == "" || m.Corpus == nil {
		return out
	}
	lib, err := m.namedLibrary(p.id(), ctx)
	if err != nil {
		// Its labels cannot be read then; what was named or written counts.
		lib = libraries.Library{ID: p.id(), Label: p.label()}
	}
	if len(ctx.LabelScope) > 0 {
		refused := m.labelRefusals(reqCtx(p.r), lib, rels, ctx)
		for _, rel := range rels {
			out[cleanRel(rel)] = refused[rel] == ""
		}
		return out
	}
	// Labels chosen later are to hold for what it makes of any other.
	said := m.personSaid(ctx)
	for _, rel := range rels {
		out[cleanRel(rel)] = said.reads(lib, cleanRel(rel))
	}
	return out
}

// wrote keeps rel, which a call just wrote in p, as a file of the chat's
// own where own says so: its content is the call's, or of a file the chat
// may read. Any other is forgotten, as another's content is there now.
func (m *Module) wrote(ctx ToolCtx, p place, rel string, own bool) {
	id := deref(ctx.ConversationID)
	if id == "" {
		return
	}
	rels := []string{cleanRel(rel)}
	if own {
		m.Conv.KeepWrote(id, p.id(), rels, nil)
	} else {
		m.Conv.KeepWrote(id, p.id(), nil, rels)
	}
}

// movedOwn keeps what a move, a rename or a copy made of the files the
// chat may read (may, from reachable before it): each is its own where it
// is now. One of a file the chat may not read opens nothing.
func (m *Module) movedOwn(ctx ToolCtx, p place, moved []kb.Moved, may map[string]bool, copied bool) {
	id := deref(ctx.ConversationID)
	if id == "" {
		return
	}
	for _, mv := range moved {
		from, to := cleanRel(mv.From), cleanRel(mv.To)
		m.Conv.MoveWrote(id, p.id(), from, to, copied)
		if may[from] {
			m.Conv.KeepWrote(id, p.id(), []string{to}, nil)
		}
	}
}

// personSaid is what the person wrote, linked and attached in a chat, and
// the files its tools wrote.
type personSaid struct {
	texts []string // lower case
	links map[[2]string]bool
	wrote map[[2]string]bool
}

// reads is whether the file rel of lib is read whatever its labels: the
// person named it, or the chat's tools wrote it.
func (p *personSaid) reads(lib libraries.Library, rel string) bool {
	return p.wrote[[2]string{lib.ID, rel}] || p.names(lib, rel)
}

// personSaid gathers it from the chat as the Studio keeps it, with the
// message this turn answers (ToolCtx.said), which a chat not kept has alone.
func (m *Module) personSaid(ctx ToolCtx) *personSaid {
	p := &personSaid{links: map[[2]string]bool{}, wrote: map[[2]string]bool{}}
	home, _ := defaultLibrary(ctx)
	names := m.libraryNames(ctx)
	said := func(text string) {
		if text == "" {
			return
		}
		p.texts = append(p.texts, foldName(text))
		for _, mn := range mentionsUpTo(text, names, -1) {
			lib := mn.lib
			if lib == "" {
				lib = home
			}
			p.links[[2]string{lib, foldName(path.Clean(mn.path))}] = true
		}
	}
	attached := func(raw json.RawMessage) {
		var list []struct {
			ID string `json:"id"`
		}
		if len(raw) == 0 || json.Unmarshal(raw, &list) != nil {
			return
		}
		for _, a := range list {
			if lib, rel, err := decodeAttachID(a.ID); err == nil {
				if lib == "" {
					lib = libraries.PrimaryID
				}
				p.links[[2]string{lib, foldName(path.Clean(rel))}] = true
			}
		}
	}
	for _, t := range ctx.said {
		said(t)
	}
	if id := deref(ctx.ConversationID); id != "" {
		if c := m.Conv.Get(id); c != nil {
			for _, f := range c.Wrote {
				p.wrote[[2]string{f.Library, f.Path}] = true
			}
			// Steers piko took into a turn, as the person sent them.
			for _, t := range c.Steered {
				said(t)
			}
			for _, msg := range c.Messages {
				if msg.Role == "user" {
					said(deref(msg.Content))
					attached(msg.Attachments)
				}
			}
		}
		for _, s := range m.Conv.PikoSteers(id) {
			said(s.Text)
			attached(s.Attachments)
		}
	}
	return p
}

// foldName is a name or a text as they are compared: one form of each
// letter, whatever its case.
func foldName(s string) string { return strings.ToLower(norm.NFC.String(s)) }

// names is whether the person named the file rel of lib: linked or attached
// it, or wrote its name with its extension, or the end of its path from any
// folder on.
func (p *personSaid) names(lib libraries.Library, rel string) bool {
	return p.namesAs(lib, rel, false)
}

// namesFolder is names for a folder, whose name alone counts too: it opens
// none of its files, only lets the folder be worked on.
func (p *personSaid) namesFolder(lib libraries.Library, rel string) bool {
	return p.namesAs(lib, rel, true)
}

func (p *personSaid) namesAs(lib libraries.Library, rel string, folder bool) bool {
	rel = foldName(rel)
	if rel == "" {
		return false
	}
	if p.links[[2]string{lib.ID, rel}] {
		return true
	}
	root := foldName(strings.TrimRight(lib.SourceRoot, "/"))
	for at := rel; ; {
		// A name alone with no extension, such as notes, is a word as
		// often as a file.
		if folder || strings.Contains(at, "/") || strings.Contains(strings.TrimLeft(at, "."), ".") {
			for _, t := range p.texts {
				if nameIn(t, at, at == rel, root) || folder && nameIn(t, at+"/", at == rel, root) {
					return true
				}
			}
		}
		_, rest, ok := strings.Cut(at, "/")
		if !ok {
			return false
		}
		at = rest
	}
}

// nameIn is whether text has name as a name of its own: not the end of a
// longer name, nor of a path through other folders. whole is that name is
// the file's whole path, which may follow a slash or the library's folder
// (root).
func nameIn(text, name string, whole bool, root string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		i += j
		before, after := text[:i], text[i+len(name):]
		if whole {
			if root != "" && strings.HasSuffix(before, root+"/") {
				before = ""
			} else {
				before = strings.TrimSuffix(strings.TrimSuffix(before, "/"), ".")
			}
		}
		if last, _ := utf8.DecodeLastRuneInString(before); before == "" || !inName(last) && last != '/' && last != '\\' && last != '.' {
			next, n := utf8.DecodeRuneInString(after)
			then, _ := utf8.DecodeRuneInString(after[n:])
			if after == "" || !inName(next) && next != '/' && next != '\\' && !(next == '.' && len(after) > n && inName(then)) {
				return true
			}
		}
		_, n := utf8.DecodeRuneInString(text[i:])
		i += n
	}
}

// inName is whether r is part of a name rather than beside it.
func inName(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_' || r == '-'
}
