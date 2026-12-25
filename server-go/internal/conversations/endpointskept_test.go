package conversations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
)

// v1236Link is PWCodeLink as v1.236 has it: no endpoint and no endpointUrl,
// and nothing it does not know kept.
var v1236Link = func() reflect.Type {
	t := reflect.TypeOf(PWCodeLink{})
	var fields []reflect.StructField
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || name == "endpoint" || name == "endpointUrl" {
			continue
		}
		fields = append(fields, reflect.StructField{Name: f.Name, Type: f.Type, Tag: f.Tag})
	}
	return reflect.StructOf(fields)
}()

// writtenByV1236 rewrites the chats file in dir as v1.236 does when it
// writes the chats: each piko link through its own struct, which drops the
// fields it does not know.
func writtenByV1236(t *testing.T, dir string, change func(id string, link map[string]any)) {
	t.Helper()
	file := filepath.Join(dir, "conversations.json")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var all []json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	out := make([]any, 0, len(all))
	for _, raw := range all {
		o, err := jsonobj.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if l := o.Get("pwcode"); len(l) > 0 && string(l) != "null" {
			v := reflect.New(v1236Link)
			if err := json.Unmarshal(l, v.Interface()); err != nil {
				t.Fatal(err)
			}
			nb, _ := json.Marshal(v.Interface())
			if change != nil {
				var id string
				json.Unmarshal(o.Get("id"), &id)
				var m map[string]any
				json.Unmarshal(nb, &m)
				change(id, m)
				nb, _ = json.Marshal(m)
			}
			o.Set("pwcode", nb)
		}
		out = append(out, o)
	}
	nb, err := jsonobj.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(nb), `"endpoint"`) {
		t.Fatalf("v1.236 kept an endpoint: %s", nb)
	}
	if err := os.WriteFile(file, nb, 0o600); err != nil {
		t.Fatal(err)
	}
}

// onEndpoint is a chat of owner's on endpoint lab, its session s.
func onEndpoint(s *Store, owner, session string) string {
	return s.CreateWith(nil, owner, nil, &PWCodeLink{Site: "local", Session: session, Model: "inference-server/lab/coder", Endpoint: "lab", EndpointURL: "https://lab.example.org/v1"}).ID
}

const keptFile = "conversations-endpoints.json"

// A chats file v1.236 wrote after a roll back, read by this version: each
// piko chat on an endpoint has its endpoint and address back, and the next
// write keeps them, in the chats file and beside it.
func TestAChatsFileV1236WroteKeepsTheEndpoints(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	a := onEndpoint(s, "", "s1")
	b := onEndpoint(s, "", "s2")
	plain := s.CreateWith(nil, "", nil, &PWCodeLink{Site: "local", Session: "s3", Model: "platform/gpt-5"}).ID
	writtenByV1236(t, dir, nil)
	again := New(dir, dir, Hooks{})
	for _, id := range []string{a, b} {
		if l := again.Get(id).PWCode; l.Endpoint != "lab" || l.EndpointURL != "https://lab.example.org/v1" {
			t.Errorf("chat %s after v1.236: %+v", id, l)
		}
	}
	if l := again.Get(plain).PWCode; l.Endpoint != "" {
		t.Errorf("a chat on ACTIVATE got an endpoint: %+v", l)
	}
	// The same where the store had read the file before v1.236 wrote it.
	writtenByV1236(t, dir, nil)
	if l := s.Get(a).PWCode; l.Endpoint != "lab" {
		t.Errorf("read again after v1.236: %+v", l)
	}
	// A write after it: both files keep them.
	again.SetTitle(plain, "renamed")
	disk, _ := os.ReadFile(filepath.Join(dir, "conversations.json"))
	if strings.Count(string(disk), `"endpoint": "lab"`) != 2 {
		t.Errorf("the chats file after a write:\n%s", disk)
	}
	writtenByV1236(t, dir, nil)
	if l := New(dir, dir, Hooks{}).Get(b).PWCode; l.Endpoint != "lab" {
		t.Errorf("after a second roll back: %+v", l)
	}
}

// The kept file follows the chats: a deleted chat's entry goes, and so does
// that of a chat moved to an ACTIVATE model, or to another session; none of
// them gets an endpoint back after v1.236.
func TestTheKeptEndpointGoesWithItsChat(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	gone := onEndpoint(s, "", "s1")
	moved := onEndpoint(s, "", "s2")
	other := onEndpoint(s, "", "s3")
	s.Delete(map[string]bool{gone: true}, func(*Conversation) bool { return true })
	s.UpdatePWCode(moved, "s2", func(l *PWCodeLink) { l.Endpoint, l.EndpointURL, l.Model = "", "", "platform/gpt-5" })
	s.UpdatePWCode(other, "s3", func(l *PWCodeLink) { l.Session = "s4" })
	kept, _ := os.ReadFile(filepath.Join(dir, keptFile))
	if strings.Contains(string(kept), gone) || strings.Contains(string(kept), moved) || !strings.Contains(string(kept), `"session":"s4"`) {
		t.Errorf("kept: %s", kept)
	}
	// v1.236 then made the chat on the endpoint another session (s5).
	writtenByV1236(t, dir, func(id string, l map[string]any) {
		if id == other {
			l["session"] = "s5"
		}
	})
	again := New(dir, dir, Hooks{})
	if l := again.Get(moved).PWCode; l.Endpoint != "" || l.Model != "platform/gpt-5" {
		t.Errorf("a chat moved to ACTIVATE: %+v", l)
	}
	if l := again.Get(other).PWCode; l.Endpoint != "" {
		t.Errorf("a chat whose session changed: %+v", l)
	}
	if again.Get(gone) != nil {
		t.Errorf("the deleted chat is back")
	}
}

// A model's name is no proof of an endpoint: a chat on an inference-server
// model with no endpoint on its link and no entry keeps none. A relayed or
// continued link gets nothing, entry or not.
func TestOnlyAChatTheStudioKeptGetsItsEndpointBack(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	own := s.CreateWith(nil, "", nil, &PWCodeLink{Site: "local", Session: "s1", Model: "inference-server/lab/coder"}).ID
	relay := s.CreateWith(nil, "", nil, &PWCodeLink{Site: "relay:m2", Session: "s2", Relay: true}).ID
	cont := s.CreateWith(nil, "", nil, &PWCodeLink{Site: "local", Session: "s3", Continued: true}).ID
	s.SetTitle(own, "x")
	entries := map[string]any{
		relay: map[string]any{"session": "s2", "endpoint": "lab", "endpointUrl": "https://lab.example.org/v1"},
		cont:  map[string]any{"session": "s3", "endpoint": "lab", "endpointUrl": "https://lab.example.org/v1"},
	}
	b, _ := json.Marshal(entries)
	os.WriteFile(filepath.Join(dir, keptFile), b, 0o600)
	writtenByV1236(t, dir, nil)
	again := New(dir, dir, Hooks{})
	for _, id := range []string{own, relay, cont} {
		if l := again.Get(id).PWCode; l.Endpoint != "" {
			t.Errorf("chat %s got an endpoint: %+v", id, l)
		}
	}
}

// On a shared Studio each person's chats keep to their own: an entry is
// taken only for a chat of the same owner.
func TestTwoPeoplesChatsKeepToTheirOwn(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	ann := onEndpoint(s, "ann", "s1")
	bob := s.CreateWith(nil, "bob", nil, &PWCodeLink{Site: "local", Session: "s1", Model: "platform/gpt-5"}).ID
	bobLab := onEndpoint(s, "bob", "s2")
	// An entry for bob's chat that names ann.
	kept := map[string]any{}
	b, _ := os.ReadFile(filepath.Join(dir, keptFile))
	json.Unmarshal(b, &kept)
	kept[bob] = map[string]any{"owner": "ann", "session": "s1", "endpoint": "lab", "endpointUrl": "https://lab.example.org/v1"}
	b, _ = json.Marshal(kept)
	os.WriteFile(filepath.Join(dir, keptFile), b, 0o600)
	writtenByV1236(t, dir, nil)
	again := New(dir, dir, Hooks{})
	if l := again.Get(ann).PWCode; l.Endpoint != "lab" {
		t.Errorf("ann's chat: %+v", l)
	}
	if l := again.Get(bobLab).PWCode; l.Endpoint != "lab" {
		t.Errorf("bob's chat on the endpoint: %+v", l)
	}
	if l := again.Get(bob).PWCode; l.Endpoint != "" {
		t.Errorf("bob's chat took ann's entry: %+v", l)
	}
}

// A kept file that is missing or cannot be read is an empty one: the chats
// load as they are, and the next write makes it again from them.
func TestABrokenKeptFileNeverStopsTheChats(t *testing.T) {
	for name, content := range map[string]string{"missing": "", "broken": "{not json", "wrong shape": `["a"]`} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := New(dir, dir, Hooks{})
			a := onEndpoint(s, "", "s1")
			os.Remove(filepath.Join(dir, keptFile))
			if content != "" {
				os.WriteFile(filepath.Join(dir, keptFile), []byte(content), 0o600)
			}
			writtenByV1236(t, dir, nil)
			again := New(dir, dir, Hooks{})
			c := again.Get(a)
			if c == nil || c.PWCode == nil || c.PWCode.Session != "s1" || len(again.List()) != 1 {
				t.Fatalf("the chats did not load: %+v", c)
			}
			if c.PWCode.Endpoint != "" {
				t.Errorf("an endpoint from nowhere: %+v", c.PWCode)
			}
			// Put right by the person, then written: the file is made again.
			again.UpdatePWCode(a, "s1", func(l *PWCodeLink) { l.Endpoint, l.EndpointURL = "lab", "https://lab.example.org/v1" })
			b, _ := os.ReadFile(filepath.Join(dir, keptFile))
			if !strings.Contains(string(b), `"endpoint":"lab"`) {
				t.Errorf("kept after a write: %s", b)
			}
			if st, err := os.Stat(filepath.Join(dir, keptFile)); err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("kept file mode: %v %v", st, err)
			}
		})
	}
}

// A field of a piko link that this version does not know, as a later one
// adds, survives this version's writes.
func TestALinkKeepsWhatALaterVersionAdds(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	id := onEndpoint(s, "", "s1")
	file := filepath.Join(dir, "conversations.json")
	b, _ := os.ReadFile(file)
	b = []byte(strings.Replace(string(b), `"session": "s1",`, `"session": "s1", "later": {"x": 1},`, 1))
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	again := New(dir, dir, Hooks{})
	again.UpdatePWCode(id, "s1", func(l *PWCodeLink) { l.LastMessage = "a1" })
	disk, _ := os.ReadFile(file)
	if !strings.Contains(string(disk), `"later": {`) || !strings.Contains(string(disk), `"lastMessage": "a1"`) {
		t.Errorf("after a write:\n%s", disk)
	}
}

// A chats file as v1.236.1 left it, with no kept file: the first read
// writes it, so a roll back before any chat is written keeps the endpoints.
func TestTheFirstReadKeepsTheEndpoints(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	a := onEndpoint(s, "", "s1")
	os.Remove(filepath.Join(dir, keptFile))
	if New(dir, dir, Hooks{}).Get(a) == nil {
		t.Fatal("the chat did not load")
	}
	writtenByV1236(t, dir, nil)
	if l := New(dir, dir, Hooks{}).Get(a).PWCode; l.Endpoint != "lab" || l.EndpointURL != "https://lab.example.org/v1" {
		t.Errorf("after a roll back with no write before it: %+v", l)
	}
}

// A chats file that cannot be read leaves the kept file as it is.
func TestAnUnreadableChatsFileLeavesTheKeptFile(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	onEndpoint(s, "", "s1")
	before, _ := os.ReadFile(filepath.Join(dir, keptFile))
	if !strings.Contains(string(before), `"endpoint":"lab"`) {
		t.Fatalf("kept: %s", before)
	}
	for _, broken := range []string{"{not json", "", "[]"} {
		os.WriteFile(filepath.Join(dir, "conversations.json"), []byte(broken), 0o600)
		New(dir, dir, Hooks{}).List()
		if after, _ := os.ReadFile(filepath.Join(dir, keptFile)); string(after) != string(before) {
			t.Errorf("chats file %q: the kept file became %s", broken, after)
		}
	}
}
