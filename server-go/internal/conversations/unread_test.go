package conversations

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// logged is a store's log lines.
type logged struct {
	mu    sync.Mutex
	lines []string
}

func (l *logged) hooks() Hooks {
	return Hooks{Log: func(m string) { l.mu.Lock(); l.lines = append(l.lines, m); l.mu.Unlock() }}
}

func (l *logged) has(words ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.lines, func(m string) bool {
		for _, w := range words {
			if !strings.Contains(m, w) {
				return false
			}
		}
		return true
	})
}

// earlier is a chats file of three chats in a new index folder, and its
// content.
func earlier(t *testing.T) (ix string, b []byte) {
	t.Helper()
	ix = t.TempDir()
	s := New(ix, t.TempDir(), Hooks{})
	for _, title := range []string{"keep 0", "keep 1", "keep 2"} {
		s.Create(strp(title), "bob")
	}
	b, err := os.ReadFile(filepath.Join(ix, "conversations.json"))
	if err != nil || !bytes.Contains(b, []byte("keep 2")) {
		t.Fatalf("the earlier chats: %v %s", err, b)
	}
	return ix, b
}

func titles(cs []*Conversation) []string {
	var out []string
	for _, c := range cs {
		if c.Title != nil {
			out = append(out, *c.Title)
		}
	}
	slices.Sort(out)
	return out
}

// onDisc is the titles of the chats file as written.
func onDisc(t *testing.T, ix string) []string {
	t.Helper()
	s := New(ix, t.TempDir(), Hooks{})
	return titles(s.List())
}

// setAside is the files set aside in ix, by name.
func setAside(ix string) []string {
	got, _ := filepath.Glob(filepath.Join(ix, "conversations.json.unread", "*"))
	return got
}

func noRoot(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("modes")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 000")
	}
}

// keptAside checks that the one file set aside holds b, is the Studio
// account's alone, and that the log says the file, why and where.
func keptAside(t *testing.T, ix string, b []byte, log *logged, why string) string {
	t.Helper()
	aside := setAside(ix)
	if len(aside) != 1 {
		t.Fatalf("set aside: %v", aside)
	}
	st, err := os.Lstat(aside[0])
	if err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Errorf("the file set aside is open to others: %v %v", st.Mode(), err)
	}
	if dir, err := os.Stat(filepath.Dir(aside[0])); err != nil || dir.Mode().Perm() != 0o700 {
		t.Errorf("the folder of files set aside: %v %v", dir.Mode(), err)
	}
	if b != nil {
		os.Chmod(aside[0], 0o600)
		got, _ := os.ReadFile(aside[0])
		os.Chmod(aside[0], st.Mode().Perm())
		if !bytes.Equal(got, b) {
			t.Errorf("the file set aside is not the earlier file: %q", got)
		}
	}
	if !log.has(filepath.Join(ix, "conversations.json"), why, aside[0]) {
		t.Errorf("no log line with the file, %q and %s: %q", why, aside[0], log.lines)
	}
	return aside[0]
}

// A chats file the Studio cannot read as it starts is not written over:
// it is set aside before the first write, and the earlier chats are in it.
func TestAChatsFileNotReadableIsSetAside(t *testing.T) {
	noRoot(t)
	ix, b := earlier(t)
	file := filepath.Join(ix, "conversations.json")
	os.Chmod(file, 0)
	log := &logged{}
	s := New(ix, t.TempDir(), log.hooks())
	if got := s.List(); len(got) != 0 {
		t.Fatalf("read a file of mode 000: %v", titles(got))
	}
	if !log.has(file, "permission denied") {
		t.Errorf("nothing logged as the file could not be read: %q", log.lines)
	}
	s.Create(strp("made meanwhile"), "bob")
	keptAside(t, ix, b, log, "permission denied")
	if got := onDisc(t, ix); !slices.Equal(got, []string{"made meanwhile"}) {
		t.Errorf("the chats file: %v", got)
	}
}

// One that is not JSON is set aside the same way; once it reads, its
// chats are back with those begun meanwhile.
func TestAChatsFileNotJSONIsSetAside(t *testing.T) {
	ix, b := earlier(t)
	file := filepath.Join(ix, "conversations.json")
	os.WriteFile(file, b[:len(b)/2], 0o600)
	log := &logged{}
	s := New(ix, t.TempDir(), log.hooks())
	if got := s.List(); len(got) != 0 {
		t.Fatalf("read half a file: %v", titles(got))
	}
	s.Create(strp("made meanwhile"), "bob")
	aside := keptAside(t, ix, b[:len(b)/2], log, "not JSON")
	// Put right: the chats are back, with the one made meanwhile.
	os.WriteFile(aside, b, 0o600)
	want := []string{"keep 0", "keep 1", "keep 2", "made meanwhile"}
	if got := titles(s.List()); !slices.Equal(got, want) {
		t.Errorf("once it reads: %v", got)
	}
	if got := onDisc(t, ix); !slices.Equal(got, want) {
		t.Errorf("the chats file once it reads: %v", got)
	}
	if left := setAside(ix); len(left) != 0 {
		t.Errorf("the file set aside is still there once its chats are written: %v", left)
	}
}

// A folder in its place is set aside too.
func TestAFolderInPlaceOfTheChatsFileIsSetAside(t *testing.T) {
	ix := t.TempDir()
	file := filepath.Join(ix, "conversations.json")
	os.MkdirAll(filepath.Join(file, "inside"), 0o700)
	log := &logged{}
	s := New(ix, t.TempDir(), log.hooks())
	s.Create(strp("made meanwhile"), "bob")
	aside := keptAside(t, ix, nil, log, "")
	if _, err := os.Stat(filepath.Join(aside, "inside")); err != nil {
		t.Errorf("the folder set aside: %v", err)
	}
	if got := onDisc(t, ix); !slices.Equal(got, []string{"made meanwhile"}) {
		t.Errorf("the chats file: %v", got)
	}
}

// Where it cannot be set aside nothing is written over it; the chats of
// the run are kept in memory, and the log says so. Once it reads, its
// chats are back with those begun meanwhile.
func TestAChatsFileThatCannotBeSetAsideIsNotWritten(t *testing.T) {
	noRoot(t)
	ix, b := earlier(t)
	file := filepath.Join(ix, "conversations.json")
	os.Chmod(file, 0)
	// A file where the folder of files set aside would be.
	os.WriteFile(filepath.Join(ix, "conversations.json.unread"), nil, 0o600)
	log := &logged{}
	s := New(ix, t.TempDir(), log.hooks())
	s.Create(strp("made meanwhile"), "bob")
	if got := titles(s.List()); !slices.Equal(got, []string{"made meanwhile"}) {
		t.Errorf("in memory: %v", got)
	}
	os.Chmod(file, 0o600)
	got, _ := os.ReadFile(file)
	os.Chmod(file, 0)
	if !bytes.Equal(got, b) {
		t.Errorf("written over: %q", got)
	}
	if !log.has(file, "memory") {
		t.Errorf("the log does not say the chats are kept in memory: %q", log.lines)
	}
	os.Chmod(file, 0o600)
	want := []string{"keep 0", "keep 1", "keep 2", "made meanwhile"}
	if got := titles(s.List()); !slices.Equal(got, want) {
		t.Errorf("once it reads: %v", got)
	}
	if got := onDisc(t, ix); !slices.Equal(got, want) {
		t.Errorf("the chats file once it reads: %v", got)
	}
}

// A file set aside is tried again, by a later start too, and once its mode
// is put right its chats are back, with those begun meanwhile.
func TestAChatsFileSetAsideIsReadOnceItsModeIsPutRight(t *testing.T) {
	noRoot(t)
	ix, _ := earlier(t)
	os.Chmod(filepath.Join(ix, "conversations.json"), 0)
	s := New(ix, t.TempDir(), Hooks{})
	s.Create(strp("made meanwhile"), "bob")
	aside := setAsideOne(ix)
	if aside == "" {
		t.Fatalf("not set aside: %v", setAside(ix))
	}
	if got := titles(s.List()); !slices.Equal(got, []string{"made meanwhile"}) {
		t.Fatalf("before its mode is put right: %v", got)
	}
	os.Chmod(aside, 0o600)
	want := []string{"keep 0", "keep 1", "keep 2", "made meanwhile"}
	if got := titles(s.List()); !slices.Equal(got, want) {
		t.Errorf("once its mode is put right: %v", got)
	}

	// A later start finds one set aside before.
	ix, _ = earlier(t)
	os.Chmod(filepath.Join(ix, "conversations.json"), 0)
	New(ix, t.TempDir(), Hooks{}).Create(strp("made meanwhile"), "bob")
	aside = setAsideOne(ix)
	s = New(ix, t.TempDir(), Hooks{})
	s.Create(strp("made after a restart"), "bob")
	os.Chmod(aside, 0o600)
	want = []string{"keep 0", "keep 1", "keep 2", "made after a restart", "made meanwhile"}
	if got := titles(s.List()); !slices.Equal(got, want) {
		t.Errorf("after a restart, once its mode is put right: %v", got)
	}
	if got := onDisc(t, ix); !slices.Equal(got, want) {
		t.Errorf("the chats file: %v", got)
	}
}

func setAsideOne(ix string) string {
	if a := setAside(ix); len(a) == 1 {
		return a[0]
	}
	return ""
}

// Two bad starts in a row keep both files.
func TestTwoBadStartsKeepBothFiles(t *testing.T) {
	ix, b := earlier(t)
	file := filepath.Join(ix, "conversations.json")
	os.WriteFile(file, []byte("not JSON 1"), 0o600)
	New(ix, t.TempDir(), Hooks{}).Create(strp("first"), "bob")
	os.WriteFile(file, []byte("not JSON 2"), 0o600)
	New(ix, t.TempDir(), Hooks{}).Create(strp("second"), "bob")
	aside := setAside(ix)
	var got []string
	for _, a := range aside {
		c, _ := os.ReadFile(a)
		got = append(got, string(c))
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"not JSON 1", "not JSON 2"}) {
		t.Errorf("set aside: %v %q", aside, got)
	}
	_ = b
}

// The file going bad while the Studio runs: what is in memory is written,
// and the bad file is set aside first.
func TestAChatsFileGoneBadWhileRunningIsSetAside(t *testing.T) {
	ix, _ := earlier(t)
	file := filepath.Join(ix, "conversations.json")
	log := &logged{}
	s := New(ix, t.TempDir(), log.hooks())
	if len(s.List()) != 3 {
		t.Fatal("the earlier chats")
	}
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(file, []byte("{ not the chats"), 0o600)
	s.Create(strp("made meanwhile"), "bob")
	keptAside(t, ix, []byte("{ not the chats"), log, "not JSON")
	if got := onDisc(t, ix); !slices.Equal(got, []string{"keep 0", "keep 1", "keep 2", "made meanwhile"}) {
		t.Errorf("the chats file: %v", got)
	}
}

// The chats' endpoints file keeps the entries of the chats in a file that
// could not be read, and they are put back with those chats.
func TestTheEndpointsOfChatsNotReadAreKept(t *testing.T) {
	ix := t.TempDir()
	s := New(ix, t.TempDir(), Hooks{})
	c := s.Create(strp("on an endpoint"), "bob")
	s.SetPWCode(c.ID, &PWCodeLink{Session: "s1", Endpoint: "epa", EndpointURL: "http://127.0.0.1:1/v1"})
	kept := filepath.Join(ix, keptName)
	before, err := os.ReadFile(kept)
	if err != nil || !bytes.Contains(before, []byte("epa")) {
		t.Fatalf("the endpoints file: %v %s", err, before)
	}
	file := filepath.Join(ix, "conversations.json")
	good, _ := os.ReadFile(file)
	// An older version's write: the endpoint dropped from the link.
	old := bytes.ReplaceAll(good, []byte(`"endpoint": "epa"`), []byte(`"endpointX": "epa"`))
	os.WriteFile(file, old[:len(old)-2], 0o600)
	s = New(ix, t.TempDir(), Hooks{})
	s.Create(strp("made meanwhile"), "bob")
	if after, _ := os.ReadFile(kept); !bytes.Contains(after, []byte(c.ID)) || !bytes.Contains(after, []byte("epa")) {
		t.Errorf("the endpoints file lost the chat not read: %s", after)
	}
	os.WriteFile(setAsideOne(ix), old, 0o600)
	got := s.Get(c.ID)
	if got == nil || got.PWCode == nil || got.PWCode.Endpoint != "epa" {
		t.Errorf("once it reads: %+v", got)
	}
}

// A file set aside stays where the log says through an update's snapshot
// and its roll back: it is not state they take or remove.
func TestAChatsFileSetAsideIsNotState(t *testing.T) {
	ix := t.TempDir()
	os.WriteFile(filepath.Join(ix, "conversations.json"), []byte("not JSON"), 0o600)
	New(ix, t.TempDir(), Hooks{}).Create(strp("made meanwhile"), "bob")
	aside := setAsideOne(ix)
	if aside == "" {
		t.Fatal("not set aside")
	}
	files := state.Dir{Base: ix}.Files()
	if !slices.Contains(files, "conversations.json") || slices.ContainsFunc(files, func(f string) bool { return strings.Contains(f, "unread") }) {
		t.Errorf("the state's files: %v", files)
	}
}

// msgIDs is the ids of a chat's messages, in order.
func msgIDs(c *Conversation) []string {
	var out []string
	if c != nil {
		for _, m := range c.Messages {
			out = append(out, m.ID)
		}
	}
	return out
}

// earlierChat is a chats file with bob's chat-x of two messages, and the
// time it began.
func earlierChat(t *testing.T) (ix, began string) {
	t.Helper()
	ix = t.TempDir()
	s := New(ix, t.TempDir(), Hooks{})
	s.RecordUserTurn("chat-x", "m1", "the first words", nil, "bob")
	s.RecordUserTurn("chat-x", "m2", "more words", strp("m1"), "bob")
	s.Rename("chat-x", strp("the chat"))
	return ix, s.Get("chat-x").CreatedAt
}

// A page open on a chat while the Studio restarts with the file unread
// sends on: once the file set aside reads, the chat has its earlier
// messages and the new one, begins when it began, and the file is removed
// only then. The log counts the messages put back.
func TestAChatContinuedWhileItsFileIsUnreadIsPutTogether(t *testing.T) {
	noRoot(t)
	ix, began := earlierChat(t)
	os.Chmod(filepath.Join(ix, "conversations.json"), 0)
	log := &logged{}
	s := New(ix, t.TempDir(), log.hooks())
	s.List()
	s.RecordUserTurn("chat-x", "m3", "sent after the restart", strp("m2"), "bob")
	aside := setAsideOne(ix)
	os.Chmod(aside, 0o600)
	s.List()
	c := s.Get("chat-x")
	if got := msgIDs(c); !slices.Equal(got, []string{"m1", "m2", "m3"}) {
		t.Fatalf("messages %v", got)
	}
	if c.CreatedAt != began || c.Title == nil || *c.Title != "the chat" || c.OwnerName() != "bob" {
		t.Errorf("began %s (not %s), title %v, owner %s", c.CreatedAt, began, c.Title, c.OwnerName())
	}
	if p := c.Messages[2].ParentID; p == nil || *p != "m2" {
		t.Errorf("m3's parent %v", p)
	}
	if left := setAside(ix); len(left) != 0 {
		t.Errorf("left aside %v", left)
	}
	if !log.has("0 chats and 2 messages of it are back") {
		t.Errorf("the log does not count the messages: %q", log.lines)
	}
	if got := msgIDs(New(ix, t.TempDir(), Hooks{}).Get("chat-x")); !slices.Equal(got, []string{"m1", "m2", "m3"}) {
		t.Errorf("written %v", got)
	}
}

// The same where the chats file itself reads at last, never moved aside.
func TestAChatContinuedWhileTheFileCannotBeMovedIsPutTogether(t *testing.T) {
	noRoot(t)
	ix, began := earlierChat(t)
	file := filepath.Join(ix, "conversations.json")
	os.Chmod(file, 0)
	os.WriteFile(filepath.Join(ix, "conversations.json.unread"), nil, 0o600)
	s := New(ix, t.TempDir(), Hooks{})
	s.List()
	s.RecordUserTurn("chat-x", "m3", "sent after the restart", strp("m2"), "bob")
	os.Chmod(file, 0o600)
	c := s.Get("chat-x")
	if got := msgIDs(c); !slices.Equal(got, []string{"m1", "m2", "m3"}) || c.CreatedAt != began {
		t.Fatalf("messages %v, began %s", got, c.CreatedAt)
	}
	if got := msgIDs(New(ix, t.TempDir(), Hooks{}).Get("chat-x")); !slices.Equal(got, []string{"m1", "m2", "m3"}) {
		t.Errorf("written %v", got)
	}
}

// Two files set aside that both hold the same chat, each continued after a
// bad start: once both read, the chat has every message, in order.
func TestTwoFilesSetAsideWithTheSameChatArePutTogether(t *testing.T) {
	noRoot(t)
	ix, began := earlierChat(t)
	file := filepath.Join(ix, "conversations.json")
	os.Chmod(file, 0)
	s := New(ix, t.TempDir(), Hooks{})
	s.RecordUserTurn("chat-x", "m3", "after the first bad start", strp("m2"), "bob")
	os.Chmod(file, 0)
	s = New(ix, t.TempDir(), Hooks{})
	s.RecordUserTurn("chat-x", "m4", "after the second", strp("m3"), "bob")
	aside := setAside(ix)
	if len(aside) != 2 {
		t.Fatalf("set aside %v", aside)
	}
	os.Chmod(aside[1], 0o600)
	s.List()
	os.Chmod(aside[0], 0o600)
	c := s.Get("chat-x")
	if got := msgIDs(c); !slices.Equal(got, []string{"m1", "m2", "m3", "m4"}) || c.CreatedAt != began {
		t.Errorf("messages %v, began %s", got, c.CreatedAt)
	}
	if left := setAside(ix); len(left) != 0 {
		t.Errorf("left aside %v", left)
	}
}

// A file set aside whose messages are not all in the chats file once it is
// read is kept, and the log says so: here the chat in memory is the whole
// chat (the file went bad while the Studio ran), and a copy of it holds a
// message the chat no longer has.
func TestAFileSetAsideIsKeptWhereSomethingInItIsMissing(t *testing.T) {
	ix, _ := earlierChat(t)
	file := filepath.Join(ix, "conversations.json")
	good, _ := os.ReadFile(file)
	log := &logged{}
	s := New(ix, t.TempDir(), log.hooks())
	s.List()
	time.Sleep(5 * time.Millisecond)
	os.WriteFile(file, []byte("not JSON"), 0o600)
	s.Create(strp("made meanwhile"), "bob")
	aside := setAsideOne(ix)
	withMore := bytes.Replace(good, []byte(`"id": "m2"`), []byte(`"id": "m9"`), 1)
	os.WriteFile(aside, withMore, 0o600)
	if got := msgIDs(s.Get("chat-x")); !slices.Equal(got, []string{"m1", "m2"}) {
		t.Errorf("the chat in memory changed: %v", got)
	}
	if setAsideOne(ix) != aside {
		t.Errorf("removed with a message in it missing: %v", setAside(ix))
	}
	if !log.has(aside, "1 messages of it are not in the chats file, so it is kept") {
		t.Errorf("the log: %q", log.lines)
	}
}

// On a Studio with accounts, a chat of the same id made meanwhile by
// another person is never put with the one read, nor hides it: the one
// read keeps its id and owner, the other its words under an id of its own,
// and neither person reads the other's words through the routes.
func TestAChatOfAnotherOwnerIsNeverPutTogether(t *testing.T) {
	noRoot(t)
	ix, _ := earlierChat(t)
	os.Chmod(filepath.Join(ix, "conversations.json"), 0)
	s := New(ix, t.TempDir(), Hooks{})
	s.RecordUserTurn("chat-x", "e1", "eve's own words", nil, "eve")
	os.Chmod(setAsideOne(ix), 0o600)
	s.List()
	rt := &Routes{Store: s, AuthEnabled: func() bool { return true }, SharedHistory: func() bool { return false },
		Who: func(r *http.Request) (Who, bool) {
			u := r.Header.Get("X-As")
			return Who{UserID: u, Username: u, ViewerID: u}, true
		},
		ToNode: func(http.ResponseWriter, *http.Request, string) { t.Fatal("handed to Node") }}
	mux := http.NewServeMux()
	rt.Register(mux, func(p string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.Handle(p, apierr.Handler(slog.New(slog.DiscardHandler), fn))
	})
	as := func(who, path string) string {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("X-As", who)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Body.String()
	}
	bob, eve := as("bob", "/api/chat/conversations/chat-x"), as("eve", "/api/chat/conversations/chat-x")
	if !strings.Contains(bob, "more words") || strings.Contains(bob, "eve's own words") {
		t.Errorf("bob's chat: %s", bob)
	}
	if strings.Contains(eve, "words") {
		t.Errorf("eve reads bob's chat: %s", eve)
	}
	var mine []map[string]any
	json.Unmarshal([]byte(as("eve", "/api/chat/conversations")), &mine)
	if len(mine) != 1 || mine[0]["id"] == "chat-x" {
		t.Fatalf("eve's list: %v", mine)
	}
	id := mine[0]["id"].(string)
	if got := as("eve", "/api/chat/conversations/"+id); !strings.Contains(got, "eve's own words") || strings.Contains(got, "more words") {
		t.Errorf("eve's chat: %s", got)
	}
	if got := as("bob", "/api/chat/conversations/"+id); strings.Contains(got, "words") {
		t.Errorf("bob reads eve's chat: %s", got)
	}
	if strings.Contains(as("bob", "/api/chat/conversations"), id) {
		t.Error("eve's chat in bob's list")
	}
	if left := setAside(ix); len(left) != 0 {
		t.Errorf("left aside %v", left)
	}
}
