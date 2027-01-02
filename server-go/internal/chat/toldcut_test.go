package chat

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// carriedTyped is a message with the chat's earlier turns in front of what
// the person typed, which the page draws (carried.ts).
const carriedTyped = "Earlier in this conversation, before you joined it:\n\nUser: hello\n\nThe person's new message:\n\nAnd the older survey?"

// told is a message as the Studio sends it: typed, then its own words.
func told(typed string) string {
	return typed + relayInstructionsHead + "The person changed this chat's Scope. Words with \"quotes\", a back\\slash and\nlines."
}

// TestTheCutterLeavesOutOnlyTheStudiosWords: a transcript passed on in
// pieces cut anywhere has the Studio's words left out of the person's
// messages and the Studio's tools' answers only: an assistant's text and
// piko's own tools' answers that hold the same words are as they were.
// JSON without the head is passed on byte for byte.
func TestTheCutterLeavesOutOnlyTheStudiosWords(t *testing.T) {
	m, _, _, _ := newTestModule(t, nil)
	file := "notes.md" + m.studioWords("The person changed this chat's Scope.")
	doc := map[string]any{
		"history": []any{
			map[string]any{"kind": "user", "text": told("Find the survey.")},
			map[string]any{"kind": "assistant", "text": "Found it: \"survey\\2026\"." + relayInstructionsHead + "The person changed this chat's Scope."},
			map[string]any{"kind": "user", "text": carriedTyped + m.studioWords("The user has scoped this conversation to one library: Desktop.")},
			map[string]any{"kind": "tool_call", "callId": "c1", "toolName": "mcp__studio__search_kb"},
			map[string]any{"kind": "tool_result", "callId": "c1", "text": m.studioWordsAbove("The person changed this chat's Scope.", "notes/a.md")},
			map[string]any{"kind": "tool_call", "callId": "c2", "toolName": "read"},
			map[string]any{"kind": "tool_result", "callId": "c2", "text": m.studioWordsAbove("The person changed this chat's Scope.", file)},
		},
		"queued": []any{map[string]any{"text": told("And then?"), "turnId": "tn2"}},
	}
	want := map[string]any{
		"history": []any{
			map[string]any{"kind": "user", "text": "Find the survey."},
			doc["history"].([]any)[1],
			map[string]any{"kind": "user", "text": carriedTyped},
			doc["history"].([]any)[3],
			map[string]any{"kind": "tool_result", "callId": "c1", "text": "notes/a.md"},
			doc["history"].([]any)[5],
			doc["history"].([]any)[6],
		},
		"queued": []any{map[string]any{"text": "And then?", "turnId": "tn2"}},
	}
	raw, _ := json.Marshal(doc)
	plain, _ := json.Marshal(want)
	plain = bytes.ReplaceAll(plain, []byte(toldMark), []byte("From the Studio"))
	for _, c := range []struct {
		in   []byte
		same bool
	}{{raw, false}, {plain, true}} {
		for at := 0; at <= len(c.in); at++ {
			for _, step := range []int{len(c.in) + 1, 7} {
				var out bytes.Buffer
				w := &toldStream{m: m, out: &out}
				w.Write(c.in[:at])
				for i := at; i < len(c.in); i += step {
					w.Write(c.in[i:min(len(c.in), i+step)])
				}
				w.Flush()
				if c.same {
					if !bytes.Equal(out.Bytes(), c.in) {
						t.Fatalf("without the head, cut at %d: %s", at, out.Bytes())
					}
					continue
				}
				var got map[string]any
				if err := json.Unmarshal(out.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("cut at %d by %d: %v\n%s", at, step, err, out.Bytes())
				}
			}
		}
	}
	// A decoded value, cut in a copy that leaves it as it was; a frame, as
	// text.
	v, _ := jsonv.Decode(raw)
	b, _ := jsonv.Marshal(m.cutToldOf(v))
	if was, _ := jsonv.Marshal(v); string(was) != string(raw) {
		t.Errorf("the decoded value was changed: %s", was)
	}
	var got map[string]any
	json.Unmarshal(b, &got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decoded: %s", b)
	}
	frame := `{"seq":5,"type":"user_message","content":` + string(mustJSON(told("Find it."))) + `,"turnId":"tn1"}`
	if got := m.cutToldFrame(frame); got != `{"seq":5,"type":"user_message","content":"Find it.","turnId":"tn1"}` {
		t.Errorf("frame: %s", got)
	}
	for _, plain := range []string{
		`{"seq":6,"type":"chunk","content":"From ACTIVATE Studio is a name.","turnId":"tn1"}`,
		`{"seq":7,"type":"chunk","content":` + string(mustJSON(told("Quoted."))) + `,"turnId":"tn1"}`,
		`{"seq":8,"type":"tool_end","name":"read","callId":"c2","result":` + string(mustJSON(m.studioWordsAbove("The person changed this chat's Scope.", file))) + `}`,
	} {
		if m.cutToldFrame(plain) != plain {
			t.Errorf("a frame changed: %s", plain)
		}
	}
}

// feedOf is the frames the page's feed of the bed's session gives from
// after, within a moment.
func (b *scopeBed) feedOf(after string) []string {
	b.t.Helper()
	u := "ws" + strings.TrimPrefix(b.base, "http") + "/api/pwcode-feed/machines/" + directMachine + "/sessions/" + b.sess + "/events?after=" + after
	cfg, _ := websocket.NewConfig(u, b.base)
	ws, err := websocket.DialConfig(cfg)
	if err != nil {
		b.t.Fatal(err)
	}
	defer ws.Close()
	var got []string
	for {
		_ = ws.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		var s string
		if websocket.Message.Receive(ws, &s) != nil {
			return got
		}
		got = append(got, s)
	}
}

// pageGet is a GET from piko's view of the bed's session: its body.
func (b *scopeBed) pageGet(rest string) string {
	b.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, b.base+"/api/code/machines/"+directMachine+"/sessions/"+b.sess+rest, nil)
	req.Header.Set(chatHeader, b.chat)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		b.t.Fatalf("GET %s: %d %s", rest, res.StatusCode, out)
	}
	return string(out)
}

// TestThePageGetsAMessageAsItWasTyped: after a change of Scope the session
// gets the Studio's words after what the person typed; everything the
// page reads of the session has the person's words only, as its own copy
// of the message has them: the live feed and one opened again from the
// start, the session's detail (its history and queue), its transcript as
// it streams and as built from its detail, and what a request answers.
// The turns carried in front stay. The session still has the whole.
func TestThePageGetsAMessageAsItWasTyped(t *testing.T) {
	b := newScopeBed(t)
	typed := "And the older survey?"
	if code, out := b.viewPost("/messages", `{"text":"`+typed+`","sendId":"snd-2"}`, scopeOf(allBut("papers"), nil, nil)); code != 200 {
		t.Fatalf("send: %d %s", code, out)
	}
	if sent := b.lastSent(); !strings.HasPrefix(sent, typed+relayInstructionsHead+"The person changed this chat's Scope") {
		t.Fatalf("the session got: %q", sent)
	}
	time.Sleep(100 * time.Millisecond)
	echo := func(frames []string) string {
		for _, f := range frames {
			if strings.Contains(f, `"user_message"`) && strings.Contains(f, "older survey") {
				return f
			}
		}
		return ""
	}
	for _, after := range []string{"0", "0"} {
		f := echo(b.feedOf(after))
		if f == "" || strings.Contains(f, toldMark) || jsonv.String(jsonv.Path(decodeOf(t, f), "content")) != typed {
			t.Errorf("the feed's echo: %q", f)
		}
	}
	// The detail, with the message in its history and another queued.
	b.f.mu.Lock()
	b.f.detail = map[string]any{
		"history": []any{map[string]any{"kind": "user", "text": told(carriedTyped), "turnId": "tn2"}, map[string]any{"kind": "assistant", "text": "Done."}},
		"queued":  []any{map[string]any{"text": told("And then?"), "turnId": "tn3"}},
	}
	b.f.routes = map[string]http.HandlerFunc{
		"GET /v1/sessions/s1/transcript": serveAs("application/json", `{"tail":{"id":"s1","history":[{"kind":"user","text":`+string(mustJSON(told(typed)))+`}]},"older":[{"kind":"user","text":`+string(mustJSON(told("First.")))+`}]}`),
	}
	b.f.mu.Unlock()
	d := decodeOf(t, b.pageGet(""))
	if got := jsonv.String(jsonv.Path(jsonv.Arr(jsonv.Path(d, "history"))[0], "text")); got != carriedTyped {
		t.Errorf("the detail's history: %q", got)
	}
	if got := jsonv.String(jsonv.Path(jsonv.Arr(jsonv.Path(d, "queued"))[0], "text")); got != "And then?" {
		t.Errorf("the detail's queue: %q", got)
	}
	if tr := b.pageGet("/transcript?tail=20"); tr != `{"tail":{"id":"s1","history":[{"kind":"user","text":"And the older survey?"}]},"older":[{"kind":"user","text":"First."}]}` {
		t.Errorf("the transcript: %s", tr)
	}
	// From the detail, where the machine has no transcript route.
	b.f.mu.Lock()
	b.f.routes["GET /v1/sessions/s1/transcript"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(404)
		w.Write([]byte(`{"title":"Not Found","status":404}`))
	}
	b.f.mu.Unlock()
	if tr := b.pageGet("/transcript?tail=20"); strings.Contains(tr, toldMark) || !strings.Contains(tr, "And then?") {
		t.Errorf("the transcript from the detail: %s", tr)
	}
	// What a request answers.
	b.f.mu.Lock()
	b.f.routes["POST /v1/sessions/s1/direction"] = serveAs("application/json", `{"ok":true,"text":`+string(mustJSON(told("Ran it.")))+`}`)
	b.f.mu.Unlock()
	if code, out := b.viewPost("/direction", `{"text":"only the recent ones","sendId":"snd-9"}`, ""); code != 200 || strings.Contains(out, toldMark) || !strings.Contains(out, `"text":"Ran it."`) {
		t.Errorf("a request's answer: %d %s", code, out)
	}
}

func decodeOf(t *testing.T, s string) any {
	t.Helper()
	v, err := jsonv.DecodeString(s)
	if err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return v
}

// TestARelayedSessionsFirstMessageIsReadAsTyped: a session on another
// computer over the relay gets the Studio's instructions behind the same
// head with its first message from the view; its feed and its detail, as
// the page reads them, have the person's words only.
func TestARelayedSessionsFirstMessageIsReadAsTyped(t *testing.T) {
	local, remote := &fakePW{}, &fakePW{script: helloTurn}
	m, base, _, _ := relayModule(t, local, remote)
	id := relayedChat(t, base)
	m.changeLink(m.Conv.Get(id), func(l *conversations.PWCodeLink) { l.Untold = true })
	req, _ := http.NewRequest(http.MethodPost, base+"/api/code/machines/m2/sessions/s1/messages", strings.NewReader(`{"text":"try a finer mesh","sendId":"r-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(chatHeader, id)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	remote.mu.Lock()
	sent := strings.Join(remote.messages, "|")
	remote.mu.Unlock()
	if res.StatusCode != 200 || !strings.HasPrefix(sent, "try a finer mesh"+relayInstructionsHead) {
		t.Fatalf("sent: %d %q", res.StatusCode, sent)
	}
	time.Sleep(100 * time.Millisecond)
	cfg, _ := websocket.NewConfig("ws"+strings.TrimPrefix(base, "http")+"/api/pwcode-feed/machines/m2/sessions/s1/events?after=0", base)
	ws, err := websocket.DialConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	echo := ""
	for echo == "" {
		_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		var s string
		if websocket.Message.Receive(ws, &s) != nil {
			break
		}
		if strings.Contains(s, `"user_message"`) {
			echo = s
		}
	}
	if jsonv.String(jsonv.Path(decodeOf(t, echo), "content")) != "try a finer mesh" {
		t.Errorf("the relayed feed's echo: %q", echo)
	}
	remote.mu.Lock()
	remote.detail = map[string]any{"history": []any{map[string]any{"kind": "user", "text": sent}}}
	remote.mu.Unlock()
	if code, out, _ := send(t, http.MethodGet, base+"/api/code/machines/m2/sessions/s1", ""); code != 200 || strings.Contains(mustJSON(out), toldMark) || !strings.Contains(mustJSON(out), "try a finer mesh") {
		t.Errorf("the relayed detail: %d %v", code, out)
	}
}

// TestAnUnnamedSessionsTitleHasNoCutStudioWords: what the page's list of
// sessions and a session's detail give as its preview, where piko cut it
// inside the opening of the Studio's words.
func TestAnUnnamedSessionsTitleHasNoCutStudioWords(t *testing.T) {
	line, own := "Count the meshes of the wing and of the two tail parts then", "Ask about From ACTIVATE Studio..."
	short := (line + " " + pwcode.StudioHead)[:80] + "..."
	// Cut two characters into the head: " F" is there of it, and goes.
	long := "Count the meshes of the wing and of the two tail parts, then the fuselage more"
	shortest := (long + " " + pwcode.StudioHead)[:80] + "..."
	list := func(rows ...string) *fakePW {
		var js []string
		for i := 0; i < len(rows); i += 2 {
			js = append(js, `{"id":"`+rows[i]+`","status":"idle","preview":"`+rows[i+1]+`"}`)
		}
		return &fakePW{model: "inference-server/lab/coder", routes: map[string]http.HandlerFunc{"GET /v1/sessions": serveAs("application/json", "["+strings.Join(js, ",")+"]")}}
	}
	m, base := endpointModule(t, list("s2", short, "s3", shortest), list("s1", own))
	endpointChats(m)
	c3 := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(c3.ID, &conversations.PWCodeLink{Session: "s3", Site: "local"})
	if rows := listedRows(t, base); rows["s2"]["preview"] != line || rows["s1"]["preview"] != own || rows["s3"]["preview"] != long {
		t.Errorf("%v", rows)
	}
	for cut, want := range map[string]string{short: line, shortest: long} {
		if got := jsonv.Path(m.cutToldOf(jsonv.NewObject("id", "s2", "preview", cut)), "preview"); got != want {
			t.Errorf("%q", got)
		}
	}
}
