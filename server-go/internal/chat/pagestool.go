package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/pagesrest"
)

// read_remaining_pages: the assistant asks, with a card judged again at
// the answer, for what the file's button asks (kb.PagesFileOf); a note is
// added to the chat when the reading ends (pagesNoted).

const readPagesTool = "read_remaining_pages"

func isPagesAsksFirst(name string) bool { return name == readPagesTool }

func init() {
	goExecutors[readPagesTool] = func(*Module, *http.Request, map[string]any, ToolCtx) (*Outcome, error) {
		return &Outcome{Result: readPagesTool + " runs only after the user approves the call in the Studio chat. Nothing ran.", Summary: "needs the user's approval"}, nil
	}
}

// kbLibrary is lib as the kb track judges a press on its files.
func kbLibrary(lib libraries.Library) kb.Library {
	return kb.Library{ID: lib.ID, Label: lib.Label, SourceRoot: lib.SourceRoot, CacheRoot: lib.CacheRoot, Primary: lib.Primary, Site: lib.Site, ReadThrough: lib.ReadThrough != nil}
}

// chatCtxKey carries the chat's ToolCtx to a held call's card and answer.
type chatCtxKey struct{}

func withChatCtx(r *http.Request, ctx ToolCtx) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), chatCtxKey{}, ctx))
}

// pagesFile is the file a call names in the chat's library (as read_kb_file
// takes it) for the person in r, as a press would read it, within the
// chat's labels: an error in the person's words where it cannot be.
func (m *Module) pagesFile(r *http.Request, library any, rel string) (libraries.Library, kb.PagesFile, error) {
	if m.Corpus == nil || kb.PagesReader == nil {
		return libraries.Library{}, kb.PagesFile{}, errors.New("this Studio reads no remaining pages")
	}
	ctx, ok := r.Context().Value(chatCtxKey{}).(ToolCtx)
	if !ok {
		ctx = ToolCtx{UserID: strOrNil(userID(r))}
	}
	lib, err := m.namedLibrary(library, ctx)
	var several *severalLibraries
	if errors.As(err, &several) {
		several.said = calledList(m.called(ctx, several.ids))
		return lib, kb.PagesFile{}, errors.New("Tool error: " + err.Error())
	}
	if err != nil {
		return lib, kb.PagesFile{}, err
	}
	if why := m.labelRefusals(r.Context(), lib, []string{rel}, ctx)[rel]; why != "" {
		return lib, kb.PagesFile{}, errors.New(rel + " is not asked: " + why)
	}
	f, err := kb.PagesFileOf(r, kbLibrary(lib), rel, m.pagesCache(lib))
	if err == nil {
		err = f.Refused()
	}
	return lib, f, err
}

// pagesBeingRead is what a call for a file already asked answers.
func pagesBeingRead(file string, st kb.PagesState) string {
	return "The remaining pages of " + file + " are already asked. " + beingRead(st) + " Nothing more was asked."
}

// beingRead is how far the reading of an asked file is.
func beingRead(st kb.PagesState) string {
	switch {
	case st.Reading && st.Left > 0:
		return fmt.Sprintf("They are being read now: %d read, %d left; the text grows as they are read.", st.Read, st.Left)
	case st.Reading:
		return "They are being read now; the text grows as they are read."
	}
	return "They are asked and wait to be read."
}

// fileNamed is rel as the person reads it: with its library's name where that
// is not the main one.
func fileNamed(rel string, lib libraries.Library) string {
	if lib.Primary || lib.Label == "" {
		return rel
	}
	return rel + " in " + lib.Label
}

// preparePages is the card's call: the library's id, the file as the
// press reads it, its pages and the time; or an answer at once where no
// card is to be held.
func (m *Module) preparePages(r *http.Request, args string) *Prepared {
	var a struct {
		Path    string `json:"path"`
		Library any    `json:"library"`
	}
	if json.Unmarshal([]byte(args), &a) != nil || strings.TrimSpace(a.Path) == "" {
		return &Prepared{Problem: "read_remaining_pages needs the path of one file. Nothing ran."}
	}
	lib, f, err := m.pagesFile(r, a.Library, a.Path)
	if err != nil {
		return &Prepared{Problem: err.Error() + " Nothing ran."}
	}
	st := kb.PagesReader.State(lib.ID, f.Rel)
	if st.Asked {
		return &Prepared{Answer: pagesBeingRead(fileNamed(f.Rel, lib), st)}
	}
	b, _ := json.Marshal(map[string]any{"library": lib.ID, "path": f.Rel, "file": fileNamed(f.Rel, lib), "pages": f.Readable, "time": pagesTime(f.Readable, st.SecondsPerPage)})
	return &Prepared{Args: b, Canonical: string(b)}
}

// pagesTime is the time n pages take at secondsPerPage, as the file's
// button says it (web pagesTime); "" before any pace.
func pagesTime(n int, secondsPerPage float64) string {
	if secondsPerPage <= 0 || n <= 0 {
		return ""
	}
	s := float64(n) * secondsPerPage
	if s < 90 {
		return "about a minute"
	}
	mins := math.Round(s / 60)
	if mins < 90 {
		return fmt.Sprintf("about %d minutes", int(mins))
	}
	return "about " + strconv.FormatFloat(math.Round(mins/6)/10, 'f', -1, 64) + " hours"
}

// pagesReason is the card's line under its title.
func pagesReason(a *jsonobj.Object) string {
	var n int
	_ = json.Unmarshal(a.Get("pages"), &n)
	said := countOf(n, "page", "pages")
	if t, _ := jsonobj.String(a.Get("time")); t != "" {
		said += ", " + t + " at this computer's pace"
	}
	return said + ". They are read in the background, one file at a time. The chat does not wait, and a note is added here when it ends."
}

// runPages is the card's yes: judged again, as the person may have lost
// the right, the file may be gone or read since, then asked as a press.
func (m *Module) runPages(r *http.Request, rec *HeldCall, args *jsonobj.Object) (string, bool) {
	rel, _ := jsonobj.String(args.Get("path"))
	id, _ := jsonobj.String(args.Get("library"))
	lib, f, err := m.pagesFile(r, id, rel)
	if err != nil {
		return "Nothing was asked: " + err.Error(), true
	}
	if st := kb.PagesReader.State(lib.ID, f.Rel); st.Asked {
		return pagesBeingRead(fileNamed(f.Rel, lib), st), false
	}
	err = kb.PagesReader.Ask(lib.ID, f.Rel, kb.PagesAsk{Failed: true, Chat: rec.ConversationID, By: rec.Viewer, AttachedHere: m.attachedIn(rec.ConversationID, lib, f.Rel)})
	if err != nil {
		return "Nothing was asked: " + err.Error(), true
	}
	st := kb.PagesReader.State(lib.ID, f.Rel)
	said := fmt.Sprintf("Asked: the remaining %s of %s are read in the background", countOf(f.Readable, "page", "pages"), fileNamed(f.Rel, lib))
	if t := pagesTime(f.Readable, st.SecondsPerPage); t != "" {
		said += ", " + t + " at this computer's pace"
	}
	if st.Ahead > 0 {
		said += fmt.Sprintf(" (%s before it)", countOf(st.Ahead, "file", "files"))
	}
	return said + ". Do not wait or call again; a note is added to this chat when it ends, and the pages are found by search once read.", false
}

// attachedIn says whether rel of lib is a file attached in the chat conv.
func (m *Module) attachedIn(conv string, lib libraries.Library, rel string) bool {
	want := encodeSpaceAttachID(lib.ID, rel)
	if lib.Primary {
		want = encodeAttachID(rel)
	}
	if c := m.Conv.Get(conv); c != nil {
		for _, msg := range c.Messages {
			if bytes.Contains(msg.Attachments, []byte(`"id":"`+want+`"`)) {
				return true
			}
		}
	}
	return false
}

// pagesSaid is the line on a file read in part for the person in r: the
// record's sentence, then, while its pages are asked, how far; where the
// person may press, how to read them.
func pagesSaid(r *http.Request, id string, primary bool, rel string, rec pagesread.Record) string {
	said := rec.Sentence()
	if kb.PagesReader != nil && kb.PagesReader.Has(id) {
		if st := kb.PagesReader.State(id, rel); st.Asked {
			return said + " " + beingRead(st)
		}
	}
	if rec.Readable() > 0 && kb.PressHere(r, id, primary) {
		said += " " + pagesread.HowToReadRest
	}
	return said
}

// pagesNoted writes in the chat a file was asked from how its reading
// ended, once: a note already there (a restart between the note and its
// mark) is not written again. A chat deleted since needs none.
func (m *Module) pagesNoted(n kb.PagesNote, done func()) {
	sum := sha256.Sum256([]byte(n.Library + "\x00" + n.Path + "\x00" + n.At.UTC().Format("2006-01-02T15:04:05.000000000Z")))
	kind := "pages-" + hex.EncodeToString(sum[:6])
	if n.Library != libraries.PrimaryID {
		// The name the person sees, where they still see the library.
		if lib, err := m.namedLibrary(n.Library, ToolCtx{UserID: &n.By}); err == nil {
			n.Path = fileNamed(n.Path, lib)
		}
	}
	m.notes.add(n.Chat, pagesNote(n), func(conv, text string) {
		defer done()
		c := m.Conv.Get(conv)
		if c == nil {
			return
		}
		for _, msg := range c.Messages {
			if strings.HasPrefix(msg.ID, "note-"+kind+"-") {
				return
			}
		}
		m.Conv.AppendNoteKind(conv, kind, text)
	})
}

// pagesNote is the note's words: what came of the reading, and what to
// do next, as the assistant does not go on by itself.
func pagesNote(n kb.PagesNote) string {
	of := "The remaining pages of " + n.Path
	switch {
	case n.Why == pagesrest.EndedWhole:
		return of + " are read. Ask again to have them used."
	case n.Why == pagesrest.EndedFailedPages:
		return fmt.Sprintf("%s are read, but for %s that could not be read. Ask again to have them used.", of, countOf(n.Failed, "page", "pages"))
	case n.Why == pagesrest.EndedText:
		return of + " are read as far as the most the Studio keeps of a file. Ask again to have them used."
	case n.Why == pagesrest.EndedStopped:
		return fmt.Sprintf("The reading of the remaining pages of %s was stopped; %s read.", n.Path, readCount(n.Read))
	}
	said := of + ": " + n.Why + "."
	if n.Read > 0 {
		said += " " + upperFirst(readCount(n.Read)) + " read and kept."
	}
	return said
}

func readCount(n int) string {
	if n == 1 {
		return "one page was"
	}
	return fmt.Sprintf("%d pages were", n)
}

// hearPagesEnded has the notes of files asked from a chat written here.
func (m *Module) hearPagesEnded() {
	f := m.pagesNoted
	kb.PagesNoted.Store(&f)
}
