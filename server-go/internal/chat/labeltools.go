package chat

import (
	"context"
	"encoding/json"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A chat's labels (Scope) hold for the tools that look in the libraries:
// search_kb and query_corpus find and count only files that carry one,
// list_kb_dir lists those and the folders that lead to them, and
// read_kb_file and read_original read no other. They limit what the
// assistant looks for by itself: a file the person named in the chat,
// linked with @ or attached is read all the same (personNamed). Where a
// library's labels cannot be read, no file of it is taken to carry one.

// labelsHold is what the model is told a chat's labels limit.
const labelsHold = "search_kb, read_kb_file, read_original, list_kb_dir and query_corpus give only files with one of those labels, their own or a folder's, in every library. A file the person names in a message, links with @ or attaches is read too."

// labelRefusals is why each of paths, files of lib, may not be read in a
// chat limited to labels: nothing for one that may be.
func (m *Module) labelRefusals(c context.Context, lib libraries.Library, paths []string, ctx ToolCtx) map[string]string {
	if len(ctx.LabelScope) == 0 {
		return nil
	}
	out := map[string]string{}
	var named *personSaid
	var reach *search.LabelReach
	var unread error
	for _, rel := range paths {
		clean := strings.Join(pathParts(rel), "/")
		if named == nil {
			named = m.personSaid(ctx)
		}
		if named.names(lib, clean) {
			continue
		}
		if reach == nil && unread == nil {
			reach, unread = m.Corpus.Search.LabelReach(c, lib, ctx.LabelScope)
		}
		with := search.WithLabels(ctx.LabelScope)
		switch {
		case unread != nil:
			out[rel] = "this chat's Scope is limited to files " + with + ", and " + lib.Label + " cannot be held to that: " + unread.Error() + ". The person can name the file in a message to have it read."
		case !reach.Has(clean):
			out[rel] = "this chat's Scope is limited to files " + with + ", and this is not one of them. The person can name the file in a message to have it read."
			if reach.Part != "" {
				out[rel] += " (" + upperFirst(reach.Part) + ".)"
			}
		}
	}
	return out
}

// personSaid is what the person wrote, linked and attached in a chat.
type personSaid struct {
	texts []string // lower case
	links map[[2]string]bool
}

// personSaid gathers it from the chat as the Studio keeps it, with the
// message this turn answers (ToolCtx.said), which a chat not kept has alone.
func (m *Module) personSaid(ctx ToolCtx) *personSaid {
	p := &personSaid{links: map[[2]string]bool{}}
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
		if strings.Contains(at, "/") || strings.Contains(strings.TrimLeft(at, "."), ".") {
			for _, t := range p.texts {
				if nameIn(t, at, at == rel, root) {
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
