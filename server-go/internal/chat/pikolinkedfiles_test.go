package chat

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// TestPikoIsToldTheFilesOfLinksWrittenWithBackslashes: where an @[...] of
// the person's words in a piko chat is written with backslashes, piko gets
// the files by their paths in the Studio's words after the message: with
// the first message, a message into a running turn, a steer and a later
// one, by each way a message reaches it. The page has the words as typed, once,
// in the chat, the feed and the session's detail read again. A message
// with no such token reaches piko byte for byte.
func TestPikoIsToldTheFilesOfLinksWrittenWithBackslashes(t *testing.T) {
	env, _ := eightFolders(t, "")
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, env)
	c := m.Conv.Create(nil, "")
	first := `Open @[a\]b.txt] first.`
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "library": "all",
		"messages": []any{map[string]any{"role": "user", "content": first}}})
	link := m.Conv.Get(c.ID).PWCode
	if !strings.Contains(sse, "event: done") || link == nil || link.Session == "" {
		t.Fatalf("first message: %+v\n%s", link, sse)
	}
	b := &scopeBed{t: t, m: m, f: f, base: base, chat: c.ID, sess: link.Session}
	toldOf := func(typed string, files ...string) {
		t.Helper()
		sent := b.lastSent()
		got, note, _ := strings.Cut(sent, relayInstructionsHead)
		if got != typed || m.cutMessage(sent) != typed {
			t.Errorf("typed %q, sent %q", typed, sent)
		}
		for _, file := range files {
			if !strings.Contains(note, file) {
				t.Errorf("%q not told: %q", file, sent)
			}
		}
	}
	toldOf(first, `"a]b.txt".`)

	// Into a running turn, from piko's view (a steer, Send now).
	f.mu.Lock()
	f.detail = map[string]any{"status": "running"}
	f.mu.Unlock()
	during := `And @[papers:r\[1.txt] too.`
	if code, out := b.viewPost("/messages", mustJSON(map[string]any{"text": during, "sendId": "snd-2"}), ""); code != 200 {
		t.Fatalf("during the turn: %d %s", code, out)
	}
	toldOf(during, `"r[1.txt" in Papers`)
	// A steer at once (Enter while it runs): piko gets the paths too; the
	// feed's echo of it and the chat have the words as typed.
	steer := `Then @[a\]b.txt] as well.`
	var steered string
	f.mu.Lock()
	f.routes = map[string]http.HandlerFunc{"POST /v1/sessions/s1/direction": func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		steered = jsonv.String(jsonv.Path(decodeOf(t, string(raw)), "text"))
		f.mu.Lock()
		f.add(map[string]any{"type": "user_note", "noteId": "note-7", "messageId": "msg-7", "turnId": "tn9", "content": steered})
		f.mu.Unlock()
		serveAs("application/json", `{"delivered":true,"id":"note-7"}`)(w, r)
	}}
	f.mu.Unlock()
	if code, out := b.viewPost("/direction", mustJSON(map[string]any{"text": steer, "sendId": "snd-3"}), ""); code != 200 {
		t.Fatalf("the steer: %d %s", code, out)
	}
	if got, note, _ := strings.Cut(steered, relayInstructionsHead); got != steer || !strings.Contains(note, `"a]b.txt".`) || m.cutMessage(steered) != steer {
		t.Errorf("the steer reached piko as %q", steered)
	}
	if ps := m.Conv.PikoSteers(c.ID); len(ps) != 1 || ps[0].Text != steer {
		t.Errorf("the chat's steer: %+v", ps)
	}
	var notes []string
	for _, fr := range b.feedOf("0") {
		if strings.Contains(fr, `"user_note"`) {
			notes = append(notes, jsonv.String(jsonv.Path(decodeOf(t, fr), "content")))
		}
	}
	if len(notes) != 1 || notes[0] != steer {
		t.Errorf("the feed's echo of the steer: %q", notes)
	}
	f.mu.Lock()
	f.routes = nil
	f.mu.Unlock()
	f.mu.Lock()
	f.detail = map[string]any{"status": "idle"}
	f.mu.Unlock()
	time.Sleep(100 * time.Millisecond)

	// A later message from the chat.
	later := `Now @[x\\\]y.txt] please.`
	at := m.Conv.Get(c.ID).ActiveBranchID
	if at == nil {
		t.Fatal("no reply to the first message")
	}
	sse = post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u3", "parentMessageId": *at,
		"messages": []any{map[string]any{"role": "user", "content": later}}})
	if !strings.Contains(sse, "event: done") {
		t.Fatalf("later message: %s", sse)
	}
	toldOf(later, `"x\\]y.txt"`)

	// Without backslashes, as it is sent now.
	plain := "Plain @[notes/o'neil's [draft] (v2).txt] here."
	if code, out := b.viewPost("/messages", mustJSON(map[string]any{"text": plain, "sendId": "snd-4"}), ""); code != 200 || b.lastSent() != plain {
		t.Errorf("plain: %d %s %q", code, out, b.lastSent())
	}
	// A line piko reads as a command is sent as it is.
	command := `/review @[a\]b.txt]`
	if code, out := b.viewPost("/messages", mustJSON(map[string]any{"text": command, "sendId": "snd-5"}), ""); code != 200 || b.lastSent() != command {
		t.Errorf("command: %d %s %q", code, out, b.lastSent())
	}
	time.Sleep(100 * time.Millisecond)

	typed := []string{first, during, later, plain, command}
	// The chat, as typed, each once.
	chat, _ := thread(m, c.ID)
	for _, s := range []string{first, later} {
		if strings.Count(chat, s) != 1 {
			t.Errorf("the chat has %q %d times: %q", s, strings.Count(chat, s), chat)
		}
	}
	if strings.Contains(chat, toldMark) || strings.Contains(chat, "The files the") {
		t.Errorf("the chat has the Studio's words: %q", chat)
	}
	// The feed read again from the start.
	var echoes []string
	for _, fr := range b.feedOf("0") {
		if strings.Contains(fr, `"user_message"`) {
			if s := jsonv.String(jsonv.Path(decodeOf(t, fr), "content")); s != "" {
				echoes = append(echoes, s)
			}
		}
	}
	if strings.Join(echoes, "|") != strings.Join(typed, "|") {
		t.Errorf("the feed's echoes: %q", echoes)
	}
	// The session's detail, as piko keeps the messages.
	f.mu.Lock()
	var history []any
	for _, s := range f.messages {
		history = append(history, map[string]any{"kind": "user", "text": s})
	}
	f.detail = map[string]any{"history": history}
	f.mu.Unlock()
	var got []string
	for _, h := range jsonv.Arr(jsonv.Path(decodeOf(t, b.pageGet("")), "history")) {
		got = append(got, jsonv.String(jsonv.Path(h, "text")))
	}
	if strings.Join(got, "|") != strings.Join(typed, "|") {
		t.Errorf("the detail's history: %q", got)
	}
}

// A session started on another machine from the code page is told the
// files with its first message, with the Studio's instructions or without.
func TestAStartElsewhereIsToldTheFilesOfLinksWrittenWithBackslashes(t *testing.T) {
	typed := `Open @[a\]b.txt].`
	for _, has := range []bool{true, false} {
		local, remote := &fakePW{script: helloTurn}, &fakePW{script: helloTurn}
		m, _, plat, _ := relayModule(t, local, remote)
		canStart(plat, nil)
		toolsReach(m, nil)
		if has {
			m.bridgePrefs().set(m.toolsWho(httptest.NewRequest("GET", "/", nil)), "m2", bridgePref{URL: testToolsURL})
		}
		if _, ok, err := codeStart(t, m, "m2", jsonv.NewObject("workspace", "/home/me/solver", "permissionMode", "read-only", "prompt", typed)); err != nil || !ok || len(remote.created) != 1 {
			t.Fatalf("has %v: %v %v", has, ok, err)
		}
		prompt, _ := remote.created[0]["prompt"].(string)
		got, note, _ := strings.Cut(prompt, relayInstructionsHead)
		if got != typed || m.cutMessage(prompt) != typed || !strings.Contains(note, `"a]b.txt".`) || strings.Contains(note, "mcp__studio__query_corpus") != has {
			t.Errorf("has %v: prompt %q", has, prompt)
		}
		if l := chatOf(m, "s1"); l == nil || *l.Messages[0].Content != typed {
			t.Errorf("has %v: the chat %+v", has, l)
		}
	}
}
