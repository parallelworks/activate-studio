package chat

import (
	"context"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/jsval"
)

// Files the user picked with @ in the composer. The picker writes each as
// @[path], or @[library:path] for a library other than the main one, by
// the library's name as the person sees it (its id where the name would
// not read back as one; messages written before name it by id), which
// reads plainly in the message and which the web app draws as a link to
// the file. A pasted citation link, [name](#open=file:path&lib=id), counts
// the same. Before the first model call the server reads the index's text
// of each file, as read_kb_file would for this user, and puts it in the
// system prompt, so the model starts from the files the user named and
// does not have to find them first.

var (
	// mentionLinkRe is a pasted citation link. Its path may hold
	// parentheses that balance, as a Markdown link's may, "(v2).txt"
	// (group 1); where the link does not end so, it is read as before, to
	// the first ")" (group 2). The page reads it the same way (citedPaths).
	mentionLinkRe = regexp.MustCompile(`\]\(#open=file:(?:((?:[^()\s&]|\([^()\s&]*\))+)|([^)\s&]+))(?:&q=[^)\s&]*)?(?:&lib=([a-z0-9][a-z0-9_-]{0,39}))?\)`)
	mentionLibRe  = regexp.MustCompile(`^([a-z0-9][a-z0-9_-]{0,39}):(.+)$`)
)

const (
	maxMentions     = 8
	mentionBudget   = 16000 // characters of file text across every linked file
	minMentionChars = 1500
)

type mention struct{ path, lib string }

// mentionsIn is the files text links to, in order, each once, at most
// maxMentions. names is the libraries' names the person sees, by id, which
// an @[name:path] may use.
func mentionsIn(text string, names map[string][]string) []mention {
	return mentionsUpTo(text, names, maxMentions)
}

// mentionsUpTo is mentionsIn with at most most of them, all for -1.
func mentionsUpTo(text string, names map[string][]string, most int) []mention {
	type found struct {
		at        int
		path, lib string
	}
	var all []found
	for _, sp := range mentionSpans(text) {
		body := strings.TrimSpace(sp.body)
		lib := ""
		if id, rest, ok := namedIn(body, names); ok {
			lib, body = id, rest
		} else if m := mentionLibRe.FindStringSubmatch(body); m != nil {
			lib, body = m[1], m[2]
		}
		all = append(all, found{sp.start, body, lib})
	}
	for _, ix := range mentionLinkRe.FindAllStringSubmatchIndex(text, -1) {
		lib := ""
		if ix[6] >= 0 {
			lib = text[ix[6]:ix[7]]
		}
		p := ix[2:4]
		if p[0] < 0 {
			p = ix[4:6]
		}
		all = append(all, found{ix[0], decodeURI(text[p[0]:p[1]]), lib})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].at < all[j].at })
	var out []mention
	seen := map[string]bool{}
	for _, f := range all {
		p := strings.Trim(f.path, "/ ")
		if p == "" || strings.Contains("/"+p+"/", "/../") {
			continue
		}
		k := f.lib + "\x00" + p
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, mention{path: p, lib: f.lib})
		if len(out) == most {
			break
		}
	}
	return out
}

// namedIn: body is name:path for one library's name in names (by id),
// ignoring case; a name two libraries share names neither.
func namedIn(body string, names map[string][]string) (id, rest string, ok bool) {
	low := strings.ToLower(body)
	best, n := "", 0
	for lid, list := range names {
		for _, name := range list {
			name = strings.ToLower(strings.TrimSpace(name))
			if name == "" || !strings.HasPrefix(low, name+":") {
				continue
			}
			switch {
			case len(name) > n:
				best, n = lid, len(name)
			case len(name) == n && best != lid:
				best = ""
			}
		}
	}
	if best == "" {
		return "", "", false
	}
	return best, strings.TrimSpace(body[n+1:]), true
}

// libraryNames is the names of the libraries ctx's person sees, by id: the
// one shown first, then the others it is known by (libraries.Library.Names:
// the one everyone else sees, the one it had before it was renamed), so a
// message written before a rename still names it.
func (m *Module) libraryNames(ctx ToolCtx) map[string][]string {
	if m.Corpus == nil || m.Corpus.Reg == nil {
		return nil
	}
	out := map[string][]string{}
	for _, l := range m.Corpus.Reg.List(m.primaryLabel(), viewerOfCtx(ctx)) {
		out[l.ID] = l.Names()
	}
	return out
}

// mentionNote is the system prompt's section for the files the user's
// message links, or "" when it links none. Each file is read with the
// reader's own access, through the library the link names (the
// conversation's library when it names none), and a file that cannot be
// read says why in its place.
func (m *Module) mentionNote(r *http.Request, text string, ctx ToolCtx) string {
	if m.Corpus == nil || !strings.Contains(text, "@[") && !strings.Contains(text, "#open=file:") {
		return ""
	}
	ms := mentionsIn(text, m.libraryNames(ctx))
	if len(ms) == 0 {
		return ""
	}
	each := max(minMentionChars, mentionBudget/len(ms))
	blocks := make([]string, len(ms))
	c := m.mentionsTogether(withPerson(r.Context(), r), ms, ctx)
	var wg sync.WaitGroup
	for i, mn := range ms {
		wg.Add(1)
		go func(i int, mn mention) {
			defer wg.Done()
			blocks[i] = m.mentionBlock(c, mn, ctx, each)
		}(i, mn)
	}
	wg.Wait()
	return "\n\n--- FILES THE USER LINKED ---\nThe user's latest message names these library files with @[path] (or @[library:path]), chosen from the library. Their text as the index holds it follows, so start from them and do not search for them again. A file cut short here can be read further with read_kb_file (path, library and offset), or read_original for the file itself. Cite them as you cite any file, with #open=file: links.\n\n" + strings.Join(blocks, "\n\n")
}

// linkedFiles is what a session is told of the person's words where an
// @[...] of them is written with backslashes: the files the links name, by
// their paths as the library has them, so the backslashes are not taken
// for part of a name. "" where none is. A session reads the person's words
// as they are, and a token without backslashes holds its path as it is.
// The names are the call's own (the person's libraries).
func (m *Module) linkedFiles(r *http.Request, conv, text string) string {
	escaped := false
	for _, sp := range mentionSpans(text) {
		escaped = escaped || text[sp.start+2:sp.end-1] != sp.body
	}
	if !escaped {
		return ""
	}
	tc, _ := m.chatToolCtx(r, conv)
	names := m.libraryNames(tc)
	var each []string
	for _, mn := range mentionsUpTo(text, names, -1) {
		s := strconv.Quote(mn.path)
		if mn.lib != "" {
			in := mn.lib
			if n := names[mn.lib]; len(n) > 0 {
				in = n[0]
			}
			s += " in " + in
		}
		each = append(each, s)
	}
	if len(each) == 0 {
		return ""
	}
	return "(The files the @[...] links above name, as the library has them: " + strings.Join(each, "; ") + ".)"
}

// linkedNote is linkedFiles after an outside harness's message, which
// carries no words of the Studio's own.
func (m *Module) linkedNote(r *http.Request, conv, text string) string {
	if s := m.linkedFiles(r, conv, text); s != "" {
		return "\n\n" + s
	}
	return ""
}

// linkedWords is linkedFiles for the Studio's words to piko (studioWords),
// with the other words of the message: there the page leaves them out, as
// it does the rest. A line piko reads as a command is sent as it is.
func (m *Module) linkedWords(r *http.Request, conv, text string) string {
	if slashLine.MatchString(strings.TrimSpace(text)) {
		return ""
	}
	return m.linkedFiles(r, conv, text)
}

// withStudioWords is text with the Studio's words at its end, those of
// words that are not empty, one paragraph each; text itself where none is.
func (m *Module) withStudioWords(text string, words ...string) string {
	if w := strings.Join(nonEmpty(words...), "\n\n"); w != "" {
		return text + m.studioWords(w)
	}
	return text
}

// mentionsTogether is c for reading ms, those of one folder with one query.
func (m *Module) mentionsTogether(c context.Context, ms []mention, ctx ToolCtx) context.Context {
	together := folderTexts{}
	for _, mn := range ms {
		var want any
		if mn.lib != "" {
			want = mn.lib
		}
		if lib, err := m.namedLibrary(want, ctx); err == nil && len(ms) > 1 {
			together.add(lib, mn.path)
		}
	}
	return together.in(c)
}

func (m *Module) mentionBlock(c context.Context, mn mention, ctx ToolCtx, each int) string {
	head := "### " + mn.path
	var want any
	if mn.lib != "" {
		l := libraries.Library{ID: mn.lib}
		if names := m.libraryNames(ctx)[mn.lib]; len(names) > 0 {
			l.Label = names[0]
		}
		head += " " + libraryMark(l)
		want = mn.lib
	}
	lib, err := m.namedLibrary(want, ctx)
	if err != nil && mn.lib != "" {
		// "notes:2024/plan.md" may be a path whose first folder ends in a
		// colon, not a library id; try it as one in the chat's library.
		if l2, err2 := m.namedLibrary(nil, ctx); err2 == nil {
			if t, err3 := m.indexTextForTool(c, l2, mn.lib+":"+mn.path, ctx); err3 == nil && t.has {
				lib, err, mn = l2, nil, mention{path: mn.lib + ":" + mn.path}
				head = "### " + mn.path
			}
		}
	}
	if err != nil {
		return head + "\nnot read: " + err.Error()
	}
	if lib.Primary && m.foldersOn() {
		return head + "\nleft out: the shared library follows its folders' permissions (Preview), and a linked file of it is not read for the assistant yet."
	}
	t, err := m.kbFileText(c, lib, mn.path, ctx)
	if err != nil {
		return head + "\nnot read: " + err.Error()
	}
	if !t.has {
		return head + "\n" + t.why
	}
	more := ""
	if n := jsval.Len(t.text); n > each {
		more = "\n[first " + strconv.Itoa(each) + " of " + strconv.Itoa(n) + " characters]"
	}
	return head + "\n" + t.label + "\n" + utf16Slice(t.text, 0, each) + more
}
