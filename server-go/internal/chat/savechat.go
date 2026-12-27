package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A chat goes into a library only when someone saves it: Save to library
// in the chat, or save_chat_to_library when the person asks the assistant.
// The transcript goes to chat-sessions/ in a library the person chooses
// among those they may write in: by default their own space, where only
// they can read it, else the main library. The main library of a Studio
// people sign in to is read by everyone there, so the tool saves there
// only when the person asked for it. Saving the chat again replaces the
// copy saved before, except where the person may only add files (the main
// library where Settings leaves it to adding only for those who do not
// administer it, mainLibraryEditors), where a copy already there stays.

func init() {
	goExecutors["save_chat_to_library"] = (*Module).toolSaveChat
}

// maxTranscript is the most a saved transcript may be.
const maxTranscript = 20 << 20

// chatDest is a place a chat is saved.
type chatDest struct {
	Library string `json:"library"`
	Label   string `json:"label"`
	// Path is the transcript's path in the library.
	Path string `json:"path"`
	// Space is the person's own space, closed to other accounts.
	Space bool `json:"space"`
	// Shared: others who use this Studio can read the main library.
	Shared bool `json:"shared"`
	// Readers says who can read the copy there, in a sentence ("" where
	// one person uses the Studio and it is theirs).
	Readers string `json:"readers"`
	// Replaces: saving again replaces the copy there. False where the
	// person may only add files.
	Replaces bool `json:"replaces"`
	lib      kb.Library
	writer   int
}

// How a destination is written.
const (
	writeMain  = iota // the main library, on this server
	writeSpace        // a library written as the person (kb.SpaceFiles)
)

// chatPlaces is where c may be saved for the person r is from, the
// default first, and why the main library is not among them ("" when it
// is, or there is none).
func (m *Module) chatPlaces(r *http.Request, c *conversations.Conversation) ([]chatDest, string, error) {
	rel := conversations.ExportDir + "/" + conversations.TranscriptName(c)
	signIn := m.A.Cfg.AuthEnabled()
	var own, others []chatDest
	if kb.LibraryResolver != nil && (kb.SpaceFiles != nil || kb.BucketFiles != nil || kb.LocalFiles != nil) && (user(r) != nil || !signIn) {
		if libs, err := kb.LibraryResolver.All(r); err == nil {
			for _, l := range libs {
				if l.Primary || !l.Writable || !l.WrittenThrough() || kb.FilesOf(l) == nil {
					continue
				}
				d := chatDest{Library: l.ID, Label: l.Label, Path: rel, Replaces: true, lib: l, writer: writeSpace}
				switch {
				case l.Space && l.SharedFrom == "":
					d.Space = true
					d.Readers = "Only you can read it there."
					own = append(own, d)
					continue
				case l.Bucket:
					d.Readers = "It is written in the bucket as you, and the bucket's permissions say who else can read it."
				case l.Local:
					d.Readers = "It is a folder on this computer, written as the account Studio runs as."
				case l.SharedFrom != "":
					d.Readers = fmt.Sprintf("It is %s's folder: they and the others they share it with can read it.", l.SharedFrom)
				default:
					d.Readers = "It is written as your account there, and that folder's permissions say who else can read it."
				}
				others = append(others, d)
			}
		}
	}
	var main []chatDest
	why := ""
	if kb.Default != nil {
		lib, ok, err := kb.Default.Libs.Get("")
		if err != nil {
			return nil, "", err
		}
		if ok {
			// With sign-in, the main library takes files from its
			// administrators, and from everyone who signs in when Settings
			// lets them add to it (kb.ForRequest, AddOnly).
			lib = kb.ForRequest(r, lib)
			if !lib.Writable && !lib.AddOnly {
				why = lib.ReadOnlyWhy
				if why == "" {
					why = lib.Label + " is read only"
				}
			} else {
				d := chatDest{Library: lib.ID, Label: lib.Label, Path: rel, Shared: signIn, Replaces: lib.Writable, lib: lib, writer: writeMain}
				if signIn {
					d.Readers = "Everyone who uses this Studio can read it there."
				}
				main = append(main, d)
			}
		}
	}
	// For a person signed in, their own space first, then the main
	// library, then the rest; where one person uses the Studio, the main
	// library is theirs and comes first.
	out := append(append(own, main...), others...)
	if user(r) == nil && !signIn {
		out = append(append(main, own...), others...)
	}
	if len(out) == 0 {
		if why != "" {
			return nil, why, apierr.New(403, "%s", why)
		}
		return nil, why, apierr.New(409, "there is no library to save the chat to here")
	}
	return out, why, nil
}

// chatDest is where c is saved for the person r is from: the library
// named by want (its id or its name), or by default the first place.
func (m *Module) chatDest(r *http.Request, c *conversations.Conversation, want string) (chatDest, []chatDest, error) {
	places, why, err := m.chatPlaces(r, c)
	if err != nil {
		return chatDest{}, nil, err
	}
	want = strings.TrimSpace(want)
	if want == "" {
		return places[0], places, nil
	}
	for _, d := range places {
		if d.Library == want {
			return d, places, nil
		}
	}
	for _, d := range places {
		if strings.EqualFold(d.Label, want) {
			return d, places, nil
		}
	}
	if (want == kb.PrimaryID || strings.EqualFold(want, m.mainLabel())) && why != "" {
		return chatDest{}, places, apierr.New(403, "%s", why)
	}
	return chatDest{}, places, apierr.New(404, "%s is not a library you can save this chat to", want)
}

// mainLabel is the main library's name, "" where there is none.
func (m *Module) mainLabel() string {
	if kb.Default == nil {
		return ""
	}
	lib, ok, err := kb.Default.Libs.Get("")
	if err != nil || !ok {
		return ""
	}
	return lib.Label
}

// saveChat writes c's transcript where d says.
func (m *Module) saveChat(r *http.Request, c *conversations.Conversation, d chatDest) error {
	body := conversations.Transcript(c)
	if len(body) > maxTranscript {
		return apierr.New(413, "this chat is over %d MB as a transcript", maxTranscript>>20)
	}
	if d.writer == writeSpace {
		// An error here is a folder already there; Put says if it is not.
		if !d.lib.Bucket {
			_ = kb.SpaceFiles.Mkdir(r, d.lib, conversations.ExportDir)
		}
		if err := kb.FilesOf(d.lib).Put(r, d.lib, d.Path, strings.NewReader(body), maxTranscript); err != nil {
			return err
		}
		kb.FilesOf(d.lib).Changed(r, d.lib, []string{d.Path})
		return nil
	}
	err := m.saveChatHere(r.Context(), c, d.Path, body, d.Replaces)
	if err == nil && d.lib.Primary {
		mainlib.Changed(m.A.Log, r, "save chat", d.Path)
	}
	if errors.Is(err, fs.ErrExist) {
		return apierr.New(409, "a copy of this chat is already in %s as %s, and only an administrator can replace a file there", d.Label, d.Path)
	}
	return err
}

// placeChat puts a transcript at abs, its folder there.
func placeChat(abs, body string, replace bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".chat-*.part")
	if err != nil {
		return err
	}
	_, werr := tmp.WriteString(body)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o644)
	}
	if werr == nil {
		if replace {
			werr = os.Rename(tmp.Name(), abs)
		} else if werr = os.Link(tmp.Name(), abs); werr == nil {
			// Linked in only where nothing is: a file there stays.
			os.Remove(tmp.Name())
		}
	}
	if werr != nil {
		os.Remove(tmp.Name())
	}
	return werr
}

// saveChatHere writes a transcript into the main library, labels it
// chat-session and with its owner, and indexes the folder. Unless replace,
// a file already at rel stays and the error is fs.ErrExist.
func (m *Module) saveChatHere(ctx context.Context, c *conversations.Conversation, rel, body string, replace bool) error {
	abs, err := kb.ResolveShared(ctx, m.foldersOn(), rel, m.A.Cfg.KBRoot)
	if err != nil {
		return err
	}
	if err := reach.MkdirAll(m.A.Cfg.KBRoot, filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	rewrote := kb.RewritingMain(rel, abs)
	if err := reach.Change(m.A.Cfg.KBRoot, abs, func(p string) error { return placeChat(p, body, replace) }); err != nil {
		return err
	}
	rewrote()
	if label := m.A.Providers.ApplyLabels; label != nil {
		if err := label(ctx, nil, []string{conversations.ExportDir}, []string{"chat-session"}, nil); err != nil {
			m.A.Log.Warn("labeling chat-sessions: " + err.Error())
		}
		if tag := conversations.OwnerTag(c); tag != "" {
			if err := label(ctx, nil, []string{rel}, []string{tag}, nil); err != nil {
				m.A.Log.Warn("labeling a saved chat: " + err.Error())
			}
		}
	}
	if index := m.A.Providers.IndexDirMS; index != nil {
		if _, err := index(ctx, conversations.ExportDir); err != nil {
			// The sweep indexes it later.
			m.A.Log.Warn("indexing a saved chat: " + err.Error())
		}
	}
	return nil
}

// visibleChat is conversation id as the person r is from may see it.
func (m *Module) visibleChat(r *http.Request, id string) (*conversations.Conversation, error) {
	who, _ := m.Convs.Who(r)
	return m.Convs.FindVisible(id, who)
}

// ownChat is conversation id to be changed by the person r is from: not
// found where they may not see it, refused where they may only read it.
func (m *Module) ownChat(r *http.Request, id string) (*conversations.Conversation, error) {
	who, _ := m.Convs.Who(r)
	return m.Convs.FindOwn(id, who)
}

// chatSaveTo is the library a save request names, "" for the default: the
// query's library, or the body's ({"library": "..."}), which may be empty.
func chatSaveTo(r *http.Request) (string, error) {
	if v := r.URL.Query().Get("library"); v != "" {
		return v, nil
	}
	if r.Body == nil {
		return "", nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return "", err
	}
	var b struct {
		Library *string `json:"library"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return "", apierr.New(400, "the body is not JSON")
	}
	if b.Library == nil {
		return "", nil
	}
	return *b.Library, nil
}

// chatSaveReply is a save route's answer: the place (the one chosen, or
// the default) with every place the person may choose.
type chatSaveReply struct {
	chatDest
	Choices []chatDest `json:"choices"`
}

// chatSaveRoutes: GET says where the chat would go and where else it may,
// POST saves it; both take ?library= (an id or a name), POST also
// {"library": ...}.
func (m *Module) chatSaveRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	h("GET /api/chat/conversations/{id}/save", func(w http.ResponseWriter, r *http.Request) error {
		c, err := m.ownChat(r, r.PathValue("id"))
		if err != nil {
			return err
		}
		d, places, err := m.chatDest(r, c, r.URL.Query().Get("library"))
		if err != nil {
			return err
		}
		return reqbody.OK(w, chatSaveReply{d, places})
	})
	h("POST /api/chat/conversations/{id}/save", func(w http.ResponseWriter, r *http.Request) error {
		// A piko chat saved as soon as it is opened has what it lacked.
		m.awaitFill(r.PathValue("id"))
		c, err := m.ownChat(r, r.PathValue("id"))
		if err != nil {
			return err
		}
		want, err := chatSaveTo(r)
		if err != nil {
			return err
		}
		d, places, err := m.chatDest(r, c, want)
		if err != nil {
			return err
		}
		// A save names the shared library to go there, even where it is the
		// only place: nothing lands where everyone reads it by default.
		if d.Shared && want == "" {
			return apierr.New(409, "you have no library of your own here; choose %s, which everyone who uses this Studio can read, to save the chat there", d.Label)
		}
		if err := m.saveChat(r, c, d); err != nil {
			return err
		}
		return reqbody.OK(w, chatSaveReply{d, places})
	})
}

// toolSaveChat is save_chat_to_library.
func (m *Module) toolSaveChat(r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	if ctx.ConversationID == nil || *ctx.ConversationID == "" {
		return &Outcome{Result: "This chat is not stored in the Studio, so there is no conversation to save.", Summary: "no conversation"}, nil
	}
	m.awaitFill(*ctx.ConversationID)
	c, err := m.ownChat(r, *ctx.ConversationID)
	if err != nil {
		return &Outcome{Result: "Not saved: " + err.Error(), Summary: "not saved"}, nil
	}
	want := argString(args, "library")
	d, places, err := m.chatDest(r, c, want)
	if err != nil {
		return &Outcome{Result: "Not saved: " + err.Error() + ". " + placesLine(places), Summary: "not saved"}, nil
	}
	// The shared library is read by everyone here: the model saves there
	// only when the person asked for it.
	if d.Shared && !askedFor(c, d.Label) {
		res := fmt.Sprintf("Not saved. %s is the shared library: everyone who uses this Studio can read it, so save there only when the user asks for it. ", d.Label)
		if want == "" {
			res += "The user has no library of their own to save to. "
		}
		res += placesLine(places) + " Ask the user where to save it; when they choose " + d.Label + ", call this tool again with library set to it."
		return &Outcome{Result: res, Summary: "asked where"}, nil
	}
	if err := m.saveChat(r, c, d); err != nil {
		return &Outcome{Result: "Not saved: " + err.Error() + ".", Summary: "not saved"}, nil
	}
	res := fmt.Sprintf("Saved this conversation, up to the user's last message, to %s as %s.", d.Label, d.Path)
	switch {
	case d.Space:
		res += " That is the user's own library, which only they can read."
	case d.Shared:
		res += " Everyone who uses this Studio can read that library."
	case d.lib.SharedFrom != "":
		res += fmt.Sprintf(" That is %s's folder: they and the others they share it with can read it.", d.lib.SharedFrom)
	case d.lib.Local:
		res += " That library is a folder on this computer."
	case d.writer == writeSpace:
		res += " It is written as the user's account there, and that folder's permissions say who else can read it."
	}
	if d.Replaces {
		res += " Saving it again replaces that copy."
	} else {
		res += " Saving it again there leaves that copy as it is, since only an administrator can replace a file in it."
	}
	res += " Tell the user where it is."
	return &Outcome{Result: res, Summary: "saved to " + d.Label}, nil
}

// placesLine names the places a chat may be saved, in a sentence.
func placesLine(places []chatDest) string {
	if len(places) == 0 {
		return "There is no library this user can save it to."
	}
	parts := make([]string, len(places))
	for i, d := range places {
		parts[i] = d.Label
		switch {
		case d.Space:
			parts[i] += " (the user's own, private)"
		case d.Shared:
			parts[i] += " (shared, read by everyone here)"
		}
	}
	return "It can be saved to: " + strings.Join(parts, ", ") + "."
}

// sharedWords are what a person says to mean the shared main library.
var sharedWords = []string{"shared library", "main library", "shared one", "the shared", "for everyone", "everyone can"}

// yesWords answer a question the assistant asked.
var yesWords = regexp.MustCompile(`(?i)\b(yes|yeah|yep|sure|ok|okay|please|go ahead|do it|that one|there|fine)\b`)

// askedFor: the person asked for the library named label, in their last
// message, by its name or as the shared or main library, or by saying yes
// to the assistant's message before it, which named it.
func askedFor(c *conversations.Conversation, label string) bool {
	var lastUser, before string
	for i := len(c.Messages) - 1; i >= 0; i-- {
		msg := &c.Messages[i]
		if lastUser == "" {
			if msg.Role == "user" {
				lastUser = strings.ToLower(msg.Text())
			}
			continue
		}
		if msg.Role == "assistant" {
			before = strings.ToLower(msg.Text())
			break
		}
		if msg.Role == "user" {
			break
		}
	}
	label = strings.ToLower(strings.TrimSpace(label))
	names := func(t string) bool {
		if label != "" && strings.Contains(t, label) {
			return true
		}
		for _, w := range sharedWords {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	if names(lastUser) {
		return true
	}
	return before != "" && names(before) && yesWords.MatchString(lastUser)
}
