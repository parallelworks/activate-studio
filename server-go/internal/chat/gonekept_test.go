package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// goneBed is a Studio with sign-in, and a page that sends to a chat.
type goneBed struct {
	t   *testing.T
	m   *Module
	srv *httptest.Server
	gw  *fakeGateway
	dir string
}

func newGoneBed(t *testing.T) *goneBed {
	m, srv, gw, _ := newTestModule(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks", "STUDIO_ADMINS": "cy"})
	return &goneBed{t: t, m: m, srv: srv, gw: gw, dir: filepath.Dir(m.A.Cfg.KBRoot)}
}

// goneAnswer is the answer to a send to a chat the Studio does not have.
type goneAnswer struct {
	Error  string `json:"error"`
	KeptIn string `json:"keptIn"`
}

// send is a message of who's to chat id, as the page sends it: its
// earlier messages, then the new one with its files. more is put in the
// body (retryOf).
func (b *goneBed) send(who, id, msgID, text string, files []string, more map[string]any) (int, goneAnswer, string) {
	b.t.Helper()
	own := map[string]any{"role": "user", "content": text, "id": msgID}
	if len(files) > 0 {
		own["attachment_ids"] = files
	}
	body := map[string]any{
		"conversationId": id, "userMessageId": msgID, "model": "m", "engine": "studio",
		"messages": []any{
			map[string]any{"role": "user", "content": "EARLIER-QUESTION", "id": "e1"},
			map[string]any{"role": "assistant", "content": "EARLIER-ANSWER", "id": "e2"},
			own,
		},
	}
	for k, v := range more {
		body[k] = v
	}
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	r = auth.WithUser(r, &auth.User{ID: who, Username: who})
	return b.serve(r)
}

func (b *goneBed) serve(r *http.Request) (int, goneAnswer, string) {
	w := httptest.NewRecorder()
	b.srv.Config.Handler.ServeHTTP(w, r)
	var a goneAnswer
	_ = json.Unmarshal(w.Body.Bytes(), &a)
	return w.Code, a, w.Body.String()
}

// chatsOf is who's chats, oldest first.
func (b *goneBed) chatsOf(who string) []*conversations.Conversation {
	var out []*conversations.Conversation
	for _, c := range b.m.Conv.List() {
		if c.OwnerName() == who {
			out = append(out, c)
		}
	}
	return out
}

// userTexts is the words of each of the person's messages in chat id.
func (b *goneBed) userTexts(id string) []string {
	c := b.m.Conv.Get(id)
	if c == nil {
		return nil
	}
	var out []string
	for _, x := range c.Messages {
		if x.Role == "user" {
			out = append(out, deref(x.Content))
		}
	}
	return out
}

const goneID = "0d3c5a10-0000-4000-8000-0000000000aa"

// TestAMessageToAChatNoLongerThereIsKeptInANewChat: with sign-in, a
// message sent to a chat the Studio does not have is kept as not sent, with
// Retry, in a new chat of the sender's under an id the Studio makes, with
// none of the page's earlier messages; the answer names that chat and says
// so, and nothing is made under the page's id.
func TestAMessageToAChatNoLongerThereIsKeptInANewChat(t *testing.T) {
	b := newGoneBed(t)
	code, a, raw := b.send("ada", goneID, "u1", "where is the budget?", nil, nil)
	if code != http.StatusNotFound || a.Error != goneKeptSaid || a.KeptIn == "" || a.KeptIn == goneID {
		t.Fatalf("answered %d %s", code, raw)
	}
	if b.m.Conv.Get(goneID) != nil {
		t.Error("a chat was made under the page's id")
	}
	c := b.m.Conv.Get(a.KeptIn)
	if c == nil || c.OwnerName() != "ada" {
		t.Fatalf("the new chat is %+v", c)
	}
	if got := b.userTexts(a.KeptIn); len(got) != 1 || got[0] != "where is the budget?" || len(c.Messages) != 1 {
		t.Fatalf("the new chat holds %+v", c.Messages)
	}
	if x := c.Messages[0]; x.ID != "u1" || !x.Unsent || x.Refused != goneKeptWhy {
		t.Errorf("the message is kept as %+v", x)
	}
	if len(b.gw.requests) != 0 {
		t.Errorf("the model was asked %d times", len(b.gw.requests))
	}
	// Read as the page reads it: not sent, with what it says, and nothing
	// of the page's earlier messages.
	do := asWho(t, b.srv)
	code, out := do("ada", "GET", "/api/chat/conversations/"+a.KeptIn, "")
	if code != http.StatusOK || !strings.Contains(out, "where is the budget?") || !strings.Contains(out, `"unsent":true`) {
		t.Errorf("ada reads %d %s", code, out)
	}
	if strings.Contains(out, "EARLIER") {
		t.Errorf("the page's earlier messages are in the new chat: %s", out)
	}
	if _, list := do("ada", "GET", "/api/chat/conversations", ""); !strings.Contains(list, a.KeptIn) {
		t.Errorf("ada's chats are %s", list)
	}
	// Bob does not see it.
	if code, _ := do("bob", "GET", "/api/chat/conversations/"+a.KeptIn, ""); code != http.StatusNotFound {
		t.Errorf("bob reads ada's new chat: %d", code)
	}
}

// TestSendsAndARetryFromTheSamePageMakeOneNewChat: the same message sent
// again, a Retry of it from the page before it has moved, and a second
// message from the same page all go to the one new chat, each message
// once; sends at the same moment make no second chat; and a new chat the
// person deleted is not written to again.
func TestSendsAndARetryFromTheSamePageMakeOneNewChat(t *testing.T) {
	b := newGoneBed(t)
	_, first, _ := b.send("ada", goneID, "u1", "first", nil, nil)
	_, again, _ := b.send("ada", goneID, "u1", "first", nil, nil)
	_, retry, _ := b.send("ada", goneID, "u2", "first", nil, map[string]any{"retryOf": "u1"})
	code, second, raw := b.send("ada", goneID, "u3", "second", nil, nil)
	if first.KeptIn == "" || again.KeptIn != first.KeptIn || retry.KeptIn != first.KeptIn || second.KeptIn != first.KeptIn {
		t.Fatalf("kept in %q, %q, %q, %q", first.KeptIn, again.KeptIn, retry.KeptIn, second.KeptIn)
	}
	if code != http.StatusNotFound || second.Error != goneKeptSaid {
		t.Errorf("the second answered %d %s", code, raw)
	}
	if got := b.userTexts(first.KeptIn); strings.Join(got, "|") != "first|second" {
		t.Errorf("the new chat holds %q", got)
	}
	if n := len(b.chatsOf("ada")); n != 1 {
		t.Errorf("ada has %d chats", n)
	}
	c := b.m.Conv.Get(first.KeptIn)
	if x := c.Messages[1]; x.ID != "u3" || deref(x.ParentID) != "u1" || !x.Unsent || x.Refused != goneKeptWhy {
		t.Errorf("the second is kept as %+v", x)
	}

	// From another page of hers at the same moment: one chat.
	const other = "0d3c5a10-0000-4000-8000-0000000000bb"
	var wg sync.WaitGroup
	kept := make([]string, 6)
	for i := range kept {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, a, _ := b.send("ada", other, "p"+string(rune('a'+i)), "at once", nil, nil)
			kept[i] = a.KeptIn
		}(i)
	}
	wg.Wait()
	for _, k := range kept {
		if k == "" || k != kept[0] {
			t.Fatalf("kept in %q", kept)
		}
	}
	if n := len(b.chatsOf("ada")); n != 2 {
		t.Errorf("ada has %d chats", n)
	}
	if got := b.userTexts(kept[0]); len(got) != 6 {
		t.Errorf("the chat holds %q", got)
	}

	// Deleted by her: a later send makes another, and the deleted one
	// stays gone.
	do := asWho(t, b.srv)
	if code, out := do("ada", "DELETE", "/api/chat/conversations/"+first.KeptIn, ""); code != http.StatusOK {
		t.Fatalf("delete: %d %s", code, out)
	}
	_, later, _ := b.send("ada", goneID, "u4", "third", nil, nil)
	if later.KeptIn == "" || later.KeptIn == first.KeptIn || b.m.Conv.Get(first.KeptIn) != nil {
		t.Errorf("kept in %q after %q was deleted", later.KeptIn, first.KeptIn)
	}
	if got := b.userTexts(later.KeptIn); strings.Join(got, "|") != "third" {
		t.Errorf("the newer chat holds %q", got)
	}
}

// TestFilesOfAMessageToAChatNoLongerThere: a file the person may still read
// goes with the message; one that is not there, or that they may not read,
// is left out, and the message and the answer say it is not there.
func TestFilesOfAMessageToAChatNoLongerThere(t *testing.T) {
	b := newGoneBed(t)
	up := filepath.Join(b.m.A.Cfg.KBRoot, attachDir)
	if err := os.MkdirAll(up, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up, "plan.txt"), []byte("the plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	here := encodeAttachID(attachDir + "/plan.txt")
	gone := encodeAttachID(attachDir + "/notes.txt")
	others := encodeSpaceAttachID("bob-space", attachDir+"/salary.txt")

	_, a, raw := b.send("ada", goneID, "u1", "see these", []string{here, gone, others}, nil)
	const files = "The files notes.txt, salary.txt are not there."
	if a.KeptIn == "" || a.Error != goneKeptSaid+" "+files {
		t.Fatalf("answered %s", raw)
	}
	c := b.m.Conv.Get(a.KeptIn)
	if c == nil || len(c.Messages) != 1 {
		t.Fatalf("the new chat is %+v", c)
	}
	x := c.Messages[0]
	if x.Refused != goneKeptWhy+" "+files {
		t.Errorf("the message says %q", x.Refused)
	}
	got := string(x.Attachments)
	if !strings.Contains(got, here) || strings.Contains(got, gone) || strings.Contains(got, others) {
		t.Errorf("the message keeps %s", got)
	}

	// One file only.
	_, one, _ := b.send("ada", "0d3c5a10-0000-4000-8000-0000000000cc", "v1", "and this", []string{gone}, nil)
	if one.Error != goneKeptSaid+" The file notes.txt is not there." {
		t.Errorf("answered %q", one.Error)
	}
	// A message of files alone, none of them there, is still kept.
	_, none, _ := b.send("ada", "0d3c5a10-0000-4000-8000-0000000000dd", "w1", "", []string{gone}, nil)
	if none.KeptIn == "" || len(b.userTexts(none.KeptIn)) != 1 {
		t.Errorf("a message of files is kept in %q", none.KeptIn)
	}
}

// TestAnotherPersonsChatIsAnsweredAsAChatNeverThere: a send to a chat of
// someone else's is answered as one to a chat that never was, in the same
// shape, and their chat is not touched.
func TestAnotherPersonsChatIsAnsweredAsAChatNeverThere(t *testing.T) {
	b := newGoneBed(t)
	const there = "0d3c5a10-0000-4000-8000-000000000011"
	b.m.Conv.RecordUserTurn(there, "a1", "ADA-ONLY", nil, "ada")
	b.m.Conv.SetTitle(there, "ADA-TITLE")

	for _, who := range []string{"bob", "cy"} {
		code, a, raw := b.send(who, there, "b1", "hello", nil, nil)
		wantCode, w, wantRaw := b.send(who, goneID, "b1", "hello", nil, nil)
		same := func(s, id string) string { return strings.ReplaceAll(s, id, "KEPT") }
		if code != wantCode || same(raw, a.KeptIn) != same(wantRaw, w.KeptIn) || a.KeptIn == "" || a.KeptIn == w.KeptIn {
			t.Errorf("%s: %d %s, and for none %d %s", who, code, raw, wantCode, wantRaw)
		}
		if strings.Contains(raw, "ADA") {
			t.Errorf("%s: %s", who, raw)
		}
		if got := b.userTexts(a.KeptIn); strings.Join(got, "|") != "hello" {
			t.Errorf("%s's new chat holds %q", who, got)
		}
		if c := b.m.Conv.Get(a.KeptIn); c == nil || c.OwnerName() != who {
			t.Errorf("%s's new chat is %+v", who, c)
		}
	}
	if got := b.userTexts(there); strings.Join(got, "|") != "ADA-ONLY" {
		t.Errorf("ada's chat now holds %q", got)
	}
	if n := len(b.chatsOf("ada")); n != 1 {
		t.Errorf("ada has %d chats", n)
	}
}

// TestWhileTheChatsFileCannotBeReadTheNewChatFollowsItsRule: with the
// chats file not read, the new chat is saved as any chat is then; where
// nothing can be saved, the answer says the new chat is kept only until
// the Studio stops.
func TestWhileTheChatsFileCannotBeReadTheNewChatFollowsItsRule(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	t.Run("set aside", func(t *testing.T) {
		b := newGoneBed(t)
		file := filepath.Join(b.m.A.Cfg.IndexBase, "conversations.json")
		if err := os.WriteFile(file, []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, a, raw := b.send("ada", goneID, "u1", "kept?", nil, nil)
		if a.KeptIn == "" || a.Error != goneKeptSaid {
			t.Fatalf("answered %s", raw)
		}
		saved, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(saved), a.KeptIn) || !strings.Contains(string(saved), "kept?") {
			t.Errorf("the chats file holds %s (%v)", saved, err)
		}
		if aside, _ := filepath.Glob(filepath.Join(b.m.A.Cfg.IndexBase, "conversations.json.unread", "conversations.json.*")); len(aside) != 1 {
			t.Errorf("set aside: %v", aside)
		}
	})
	t.Run("held in memory", func(t *testing.T) {
		b := newGoneBed(t)
		base := b.m.A.Cfg.IndexBase
		file := filepath.Join(base, "conversations.json")
		if err := os.WriteFile(file, []byte("[]"), 0o000); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(base, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(base, 0o755); os.Chmod(file, 0o600) })
		_, a, raw := b.send("ada", goneID, "u1", "kept?", nil, nil)
		if a.KeptIn == "" || a.Error != goneHeldSaid {
			t.Fatalf("answered %s", raw)
		}
		if got := b.userTexts(a.KeptIn); strings.Join(got, "|") != "kept?" {
			t.Errorf("the new chat holds %q", got)
		}
		os.Chmod(file, 0o600)
		if saved, _ := os.ReadFile(file); strings.Contains(string(saved), "kept?") {
			t.Errorf("written over the chats file not read: %s", saved)
		}
	})
}

// TestASendTheFolderPermissionsStopKeepsItsOwnRefusal: a send to a chat the
// Studio does not have that the folder permissions refuse is answered with
// their refusal, and no chat is made for it.
func TestASendTheFolderPermissionsStopKeepsItsOwnRefusal(t *testing.T) {
	b := newGoneBed(t)
	f := &foldergate.Refusal{Status: http.StatusForbidden, Reason: "Not available while the shared library follows its folders' permissions."}
	raw, _ := json.Marshal(map[string]any{"conversationId": goneID, "userMessageId": "u1", "model": "m", "messages": []any{map[string]any{"role": "user", "content": "what is in the team files?", "id": "u1"}}})
	r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	r = auth.WithUser(r, &auth.User{ID: "ada", Username: "ada"})
	r = r.WithContext(foldergate.Refusing(r.Context(), f))
	code, a, out := b.serve(r)
	if code != http.StatusForbidden || a.Error != f.Reason || a.KeptIn != "" || !strings.Contains(out, `"folderPermissions":true`) {
		t.Errorf("answered %d %s", code, out)
	}
	if n := len(b.chatsOf("ada")); n != 0 {
		t.Errorf("ada has %d chats", n)
	}
}

var keptInRe = regexp.MustCompile(`"keptIn":"[^"]*"`)

// keptInAs is an answer with the id of the new chat a message was kept in
// as KEPT: each chat not there that a person sends to makes its own.
func keptInAs(s string) string { return keptInRe.ReplaceAllString(s, `"keptIn":"KEPT"`) }

// forgetKept checks that each of who's chats holds only what who sent
// (text), and deletes them: they are the new chats their sends to chats
// not theirs were kept in.
func forgetKept(t *testing.T, m *Module, who, text string) {
	t.Helper()
	ids := map[string]bool{}
	for _, c := range m.Conv.List() {
		if c.OwnerName() != who {
			continue
		}
		ids[c.ID] = true
		for _, x := range c.Messages {
			if x.Role != "user" || deref(x.Content) != text {
				t.Errorf("%s's new chat holds %+v", who, x)
			}
		}
	}
	m.Conv.Delete(ids, func(*conversations.Conversation) bool { return true })
}

// sendTurn is a turn of who's to chat id with these messages, as the page
// sends it, the last being its own.
func (b *goneBed) sendTurn(who, id, msgID string, msgs []any) (int, goneAnswer, string) {
	b.t.Helper()
	raw, _ := json.Marshal(map[string]any{"conversationId": id, "userMessageId": msgID, "model": "m", "engine": "studio", "messages": msgs})
	r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	r = auth.WithUser(r, &auth.User{ID: who, Username: who})
	return b.serve(r)
}

// TestMessagesQueuedWithTheLastAreKeptWithIt: the messages queued while a
// reply was written, which the page sends before its own in the same turn,
// are kept in the new chat in order, each once and not sent, in that turn,
// with their files under the same rule; one from the page's history (no
// id of its own) stays out, though nothing answered it.
func TestMessagesQueuedWithTheLastAreKeptWithIt(t *testing.T) {
	b := newGoneBed(t)
	up := filepath.Join(b.m.A.Cfg.KBRoot, attachDir)
	if err := os.MkdirAll(up, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up, "plan.txt"), []byte("the plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	here := encodeAttachID(attachDir + "/plan.txt")
	gone := encodeAttachID(attachDir + "/notes.txt")
	msgs := []any{
		map[string]any{"role": "assistant", "content": "EARLIER-ANSWER", "id": "e0"},
		map[string]any{"role": "user", "content": "HISTORY-UNANSWERED", "history_id": "h1"},
		map[string]any{"role": "user", "content": "queued one", "id": "q1", "parent_id": nil, "attachment_ids": []string{here}},
		map[string]any{"role": "user", "content": "queued two", "id": "q2", "parent_id": "q1", "attachment_ids": []string{gone}},
		map[string]any{"role": "user", "content": "the last", "id": "u1"},
	}
	_, a, raw := b.sendTurn("ada", goneID, "u1", msgs)
	_, again, _ := b.sendTurn("ada", goneID, "u1", msgs)
	if a.KeptIn == "" || again.KeptIn != a.KeptIn || a.Error != goneKeptSaid+" The file notes.txt is not there." {
		t.Fatalf("answered %s, then kept in %q", raw, again.KeptIn)
	}
	if got := b.userTexts(a.KeptIn); strings.Join(got, "|") != "queued one|queued two|the last" {
		t.Fatalf("the new chat holds %q", got)
	}
	if n := len(b.chatsOf("ada")); n != 1 {
		t.Errorf("ada has %d chats", n)
	}
	c := b.m.Conv.Get(a.KeptIn)
	want := []struct {
		id, parent, refused string
		file                bool
	}{
		{"q1", "", "", true},
		{"q2", "q1", "", false},
		{"u1", "q2", goneKeptWhy + " The file notes.txt is not there.", false},
	}
	for i, w := range want {
		x := c.Messages[i]
		if x.ID != w.id || deref(x.ParentID) != w.parent || !x.Unsent || x.UnsentIn != "u1" || x.Refused != w.refused {
			t.Errorf("message %d is kept as %+v", i, x)
		}
		if has := strings.Contains(string(x.Attachments), here); has != w.file || strings.Contains(string(x.Attachments), gone) {
			t.Errorf("message %d keeps %s", i, x.Attachments)
		}
	}
}

// TestTheSameMessageWithOtherWordsTakesItsPlace: a message there already,
// sent again with other words and files, is kept with those, as not sent
// with why, where nothing answered it.
func TestTheSameMessageWithOtherWordsTakesItsPlace(t *testing.T) {
	b := newGoneBed(t)
	up := filepath.Join(b.m.A.Cfg.KBRoot, attachDir)
	if err := os.MkdirAll(up, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up, "plan.txt"), []byte("the plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	here := encodeAttachID(attachDir + "/plan.txt")
	_, a, _ := b.send("ada", goneID, "u1", "first words", nil, nil)
	_, again, raw := b.send("ada", goneID, "u1", "other words", []string{here}, nil)
	if a.KeptIn == "" || again.KeptIn != a.KeptIn || again.Error != goneKeptSaid {
		t.Fatalf("answered %s", raw)
	}
	c := b.m.Conv.Get(a.KeptIn)
	if c == nil || len(c.Messages) != 1 {
		t.Fatalf("the new chat is %+v", c)
	}
	x := c.Messages[0]
	if deref(x.Content) != "other words" || !strings.Contains(string(x.Attachments), here) || !x.Unsent || x.Refused != goneKeptWhy {
		t.Errorf("the message is kept as %+v", x)
	}
}

// TestAMessageThatWentSinceStaysSent: a message kept in the new chat that
// was sent there since and answered is left as it is when the old page
// sends it again, and one queued with it that is new is still kept.
func TestAMessageThatWentSinceStaysSent(t *testing.T) {
	b := newGoneBed(t)
	_, a, _ := b.send("ada", goneID, "u1", "first", nil, nil)
	b.m.Conv.RecordUserTurnWith(a.KeptIn, "u1", "first", nil, "ada", nil)
	answer, to := "the answer", "u1"
	b.m.Conv.RecordAssistantTurn(a.KeptIn, conversations.Message{ID: "r1", Role: "assistant", Content: &answer, ParentID: &to})
	_, again, _ := b.sendTurn("ada", goneID, "u1", []any{
		map[string]any{"role": "user", "content": "queued", "id": "q1", "parent_id": nil},
		map[string]any{"role": "user", "content": "first", "id": "u1"},
	})
	if a.KeptIn == "" || again.KeptIn != a.KeptIn {
		t.Fatalf("kept in %q, then %q", a.KeptIn, again.KeptIn)
	}
	if got := b.userTexts(a.KeptIn); strings.Join(got, "|") != "first|queued" {
		t.Errorf("the new chat holds %q", got)
	}
	for _, x := range b.m.Conv.Get(a.KeptIn).Messages {
		if x.Role == "user" && (x.Unsent != (x.ID == "q1") || x.Refused != "") {
			t.Errorf("%s is kept as %+v", x.ID, x)
		}
	}
}
