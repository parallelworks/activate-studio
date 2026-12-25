//go:build !windows

package pwstand

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

// A stand-in for pw code's daemon, run by the machine's pw (pw code daemon
// start, or proxy --ensure) as the person, under their home. It answers
// the daemon API the Studio calls through pw code daemon proxy, and fails
// as the real daemon (v7.141.1) does, with its words:
//
//   - A session takes the machine's pw sign-in when it is made, and keeps
//     it. With none, it has no platform address, and each model call fails
//     in Go's own words, `Post "/api/openai/v1/chat/completions":
//     unsupported protocol scheme ""`. The turn retries ten times, each
//     with a notice "Connection interrupted (…). Retrying in about Ns…
//     (attempt k/10)", about three minutes in all, then ends with the
//     error "stream error: executing request: …". A session made before
//     the machine signed in fails so until the daemon starts again; one
//     made after works.
//   - A sign-in the platform refuses (401) ends the turn at once, with the
//     notice "Authentication failed: your sign-in, token or API key is
//     expired or invalid." and the error "authentication expired or
//     invalid (run /auth to sign in again): API error 401 Unauthorized:
//     <body>".
//   - A turn stopped ends with "stream error: context canceled".
//   - A session asked for with no model is refused: "model is required:
//     pass one or set a default with the interactive TUI".
//
// The retries wait PWSTAND_RETRY_SCALE times as long as pw code's (1 when
// unset), so a bed need not wait three minutes. Its "model" answers as the
// platform stand-in says; a message that begins "use tool NAME {args}"
// also calls that tool of the session's Studio MCP server, as a model
// that chose it would, and one that says "take Ns" waits N seconds before
// its model call, so a test can steer a turn while it runs.
//
// ~/.pw-code-lacks makes it an older pw code's, without what it names:
// direction-now (no such route, 404), turn-started (the detail of a
// running session does not say when its turn began, so piko's page queues
// what is typed in place of steering it) and stop (no such route, 404, so a
// Stop does not reach it).
//
// Stop is piko's (/stop): the running turn ends as interrupt ends it, and
// the session's goal, if one stands, is paused, so the goal starts no turn
// of its own; with nothing running it answers as stopped. A goal here is
// set, read, paused, resumed and cleared as /goal does (setting or
// resuming it starts a turn), but it does not go on to more turns by
// itself, as piko's checks would.
//
// Steering is pw code's: text steered into a running turn is read at its
// next step, with a user_note event, or at once when asked (direction/now,
// which ctrl+enter is in piko), cutting the step short and asking again
// with it; until it is read it can be taken back. A message sent while a
// turn runs is the next turn.
//
// A session's history is in piko's shape (0.13 to 0.18): no turn named on a
// message of the person's or a reply, piko's id on each message of the
// person's (as its user_message or user_note event names it) and the reply
// it opens on what follows (replyId); a turn ends with a turn_end item, an
// error with the turn named, or the mark of a stop with the turn named.

// The real daemon's retry delays, as one run showed them.
var retryDelays = []int{1, 2, 4, 8, 19, 29, 28, 30, 34, 31}

type event map[string]any

type dsession struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
	Model     string `json:"model"`
	Name      string `json:"name,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	History   []any  `json:"history"`
	Agents    string `json:"agentsJson,omitempty"`
	Mode      string `json:"permissionMode,omitempty"`

	sign    *Identity
	live    bool         // loaded since the daemon started: its MCP servers run
	notes   []dnote      // steered into the running turn, not read yet
	queue   []queuedTurn // sent while a turn ran, in order
	step    context.CancelFunc
	turnAt  string
	events  []event
	status  string
	turnID  string
	cancel  context.CancelFunc
	mcp     map[string]*mcpConn
	mcpDone chan struct{}
	wake    chan struct{}
	goal    *dgoal
	// reply is the reply what is recorded next is drawn in: the last
	// message of the person's (piko's replyId). turnFrom is where the
	// running turn's items begin in History.
	reply    string
	turnFrom int
}

// said records a message of the person's as piko's history has it: with
// piko's id for it, which opens a reply of its own, and no turn named.
func (s *dsession) said(text, id string) {
	s.reply = id
	s.History = append(s.History, map[string]any{"kind": "user", "text": text, "messageId": id, "replyId": id})
}

// answered records a reply as piko's history has it, with no turn named.
func (s *dsession) answered(text string) {
	s.History = append(s.History, map[string]any{"kind": "assistant", "text": text, "replyId": s.reply})
}

// dgoal is a session's goal: what it asks for, and whether it is paused.
type dgoal struct {
	condition string
	paused    bool
	since     time.Time
}

func (g *dgoal) status() map[string]any {
	return map[string]any{"active": !g.paused, "paused": g.paused, "checking": false, "elapsedMs": time.Since(g.since).Milliseconds()}
}

type dnote struct{ id, text string }

type queuedTurn struct{ id, text string }

type daemon struct {
	mu       sync.Mutex
	getenv   func(string) string
	home     string
	seq      int64
	sessions map[string]*dsession
	scale    float64
	machine  string
	log      func(string, ...any)
}

// RunDaemon is the daemon: it serves its socket until it is sent SIGTERM.
func RunDaemon(getenv func(string) string) error {
	dir := StateDir(getenv)
	if err := os.MkdirAll(filepath.Join(dir, "code-sessions"), 0o700); err != nil {
		return err
	}
	sock := DaemonSocket(getenv)
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	os.Chmod(sock, 0o600)
	os.WriteFile(daemonPidFile(getenv), []byte(strconv.Itoa(os.Getpid())), 0o600)
	d := newDaemon(getenv)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		<-sig
		l.Close()
		os.Remove(sock)
		os.Remove(daemonPidFile(getenv))
		d.mu.Lock()
		for _, s := range d.sessions {
			for _, c := range s.mcp {
				c.close()
			}
		}
		d.mu.Unlock()
		os.Exit(0)
	}()
	d.log("daemon started, pid %d", os.Getpid())
	return http.Serve(l, d)
}

// Handler is the daemon's routes, for a test to serve on a socket of its
// own: the state under getenv's HOME, as RunDaemon keeps it, and nothing
// logged.
func Handler(getenv func(string) string) http.Handler {
	d := newDaemon(getenv)
	d.log = func(string, ...any) {}
	return d
}

// ceiling is the remote permission ceiling the daemon says it holds:
// pw code's own, accept-edits, unless ~/.pw-remote-ceiling names another
// (a bed scenario sets it).
func (d *daemon) ceiling() string {
	if b, err := os.ReadFile(filepath.Join(d.home, ".pw-remote-ceiling")); err == nil {
		if c := strings.TrimSpace(string(b)); c != "" {
			return c
		}
	}
	return "accept-edits"
}

// lacks reports whether ~/.pw-code-lacks names feature: the daemon is then an
// older pw code's, without it.
func (d *daemon) lacks(feature string) bool {
	b, _ := os.ReadFile(filepath.Join(d.home, ".pw-code-lacks"))
	return contains(strings.Fields(string(b)), feature)
}

// newDaemon is the daemon's state, its saved sessions loaded.
func newDaemon(getenv func(string) string) *daemon {
	scale := 1.0
	if s := getenv("PWSTAND_RETRY_SCALE"); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 {
			scale = f
		}
	}
	mid := make([]byte, 16)
	rand.Read(mid)
	d := &daemon{getenv: getenv, home: getenv("HOME"), seq: time.Now().UnixMicro(), sessions: map[string]*dsession{}, scale: scale, machine: hex.EncodeToString(mid),
		log: func(f string, a ...any) {
			fmt.Fprintf(os.Stderr, time.Now().UTC().Format(time.RFC3339)+" "+f+"\n", a...)
		}}
	os.MkdirAll(d.sessionsDir(), 0o700)
	d.load()
	return d
}

func (d *daemon) sessionsDir() string { return filepath.Join(StateDir(d.getenv), "code-sessions") }

// load reads the saved sessions; each takes the sign-in the machine has now.
// As in pw code, a loaded session is not live (its MCP servers not started,
// GET mcp 404 "session is not live; attach it first") until a message or an
// attach makes it so.
func (d *daemon) load() {
	ents, _ := os.ReadDir(d.sessionsDir())
	sign := ReadIdentity(d.getenv)
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(d.sessionsDir(), e.Name()))
		if err != nil {
			continue
		}
		var s dsession
		if json.Unmarshal(b, &s) != nil || s.ID == "" {
			continue
		}
		s.sign, s.status, s.wake = sign, "idle", make(chan struct{})
		d.sessions[s.ID] = &s
	}
}

func (d *daemon) save(s *dsession) {
	b, _ := json.Marshal(s)
	os.WriteFile(filepath.Join(d.sessionsDir(), s.ID+".json"), b, 0o600)
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// add appends an event to s (d.mu held) and wakes its readers.
func (d *daemon) add(s *dsession, e event) {
	d.seq++
	e["seq"] = d.seq
	s.events = append(s.events, e)
	close(s.wake)
	s.wake = make(chan struct{})
}

func problem(w http.ResponseWriter, status int, title, detail, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"type": "/problems/pwcode/" + code, "title": title, "status": status, "detail": detail, "code": code})
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// detail is a session as GET /v1/sessions/ID answers it (d.mu held).
func (d *daemon) detail(s *dsession) map[string]any {
	o := d.summary(s)
	o["history"], o["lastSeq"] = s.History, d.seq
	if s.status == "running" {
		o["turnId"] = s.turnID
		if !d.lacks("turn-started") {
			o["turnStartedAt"] = s.turnAt
		}
		steered, queued := []any{}, []any{}
		for _, n := range s.notes {
			steered = append(steered, map[string]any{"text": n.text, "noteId": n.id})
		}
		for _, q := range s.queue {
			queued = append(queued, map[string]any{"text": q.text, "turnId": q.id})
		}
		o["steered"], o["queued"] = steered, queued
	}
	if s.goal != nil {
		o["goal"] = s.goal.status()
	}
	return o
}

func (d *daemon) summary(s *dsession) map[string]any {
	return map[string]any{"id": s.ID, "workspace": s.Workspace, "model": s.Model, "name": s.Name, "createdAt": s.CreatedAt, "updatedAt": s.UpdatedAt,
		"messages": len(s.History), "status": s.status, "permissionMode": firstOf(s.Mode, "accept-edits"), "liveHost": hostName()}
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// statusLog notes the status a route answered with, for the daemon's log.
type statusLog struct {
	http.ResponseWriter
	code int
}

func (s *statusLog) WriteHeader(c int) {
	if s.code == 0 {
		s.code = c
	}
	s.ResponseWriter.WriteHeader(c)
}

func (s *statusLog) Write(b []byte) (int, error) {
	if s.code == 0 {
		s.code = 200
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusLog) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusLog) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	s.code = 101
	return http.NewResponseController(s.ResponseWriter).Hijack()
}

func (d *daemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sl := &statusLog{ResponseWriter: w}
	defer func() { d.log("%s %s %d", r.Method, r.URL.RequestURI(), sl.code) }()
	d.route(sl, r)
}

func (d *daemon) route(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	seg := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case p == "/v1/status":
		d.mu.Lock()
		n := len(d.sessions)
		d.mu.Unlock()
		// The platform of the machine's sign-in, as the daemon has it now.
		host := ""
		if id := ReadIdentity(d.getenv); id != nil {
			host = id.Server
		}
		send(w, map[string]any{"platformHost": host, "protocolVersion": 2, "version": "v0.0.0-stand", "pid": os.Getpid(), "hostname": hostName(), "os": "linux", "sessions": n,
			"remoteStart": true, "remoteMaxPermissionMode": d.ceiling(), "permissionModes": []string{"read-only", "accept-edits", "auto", "bypass-permissions", "plan"},
			"machineId": d.machine, "directories": true})
		return
	case p == "/v1/sessions" && r.Method == http.MethodPost:
		d.create(w, r)
		return
	case p == "/v1/sessions":
		d.mu.Lock()
		out := []any{}
		ids := make([]string, 0, len(d.sessions))
		for id := range d.sessions {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			out = append(out, d.summary(d.sessions[id]))
		}
		d.mu.Unlock()
		send(w, out)
		return
	case p == "/v1/directories":
		d.directories(w, r)
		return
	case p == "/v1/palette":
		send(w, map[string]any{"prompts": []any{}, "skills": []any{}, "commands": []any{}})
		return
	}
	if len(seg) < 3 || seg[0] != "v1" || seg[1] != "sessions" {
		problem(w, 404, "Not Found", "no such route", "not_found")
		return
	}
	id, rest := seg[2], strings.Join(seg[3:], "/")
	d.mu.Lock()
	s := d.sessions[id]
	d.mu.Unlock()
	if s == nil {
		problem(w, 404, "Session not found", "session "+id+" not found", "session_not_found")
		return
	}
	// A session whose folder is gone is not taken up again, as pw code
	// refuses it (workspace_invalid).
	if (rest == "messages" && r.Method == http.MethodPost) || rest == "attach" {
		if st, err := os.Stat(s.Workspace); err != nil || !st.IsDir() {
			problem(w, 422, "Workspace invalid", fmt.Sprintf("this session's workspace %q no longer exists; pick the session from /resume in piko to continue it in another directory", s.Workspace), "workspace_invalid")
			return
		}
	}
	switch {
	case rest == "" && r.Method == http.MethodGet:
		d.mu.Lock()
		o := d.detail(s)
		d.mu.Unlock()
		send(w, o)
	case rest == "transcript" && r.Method == http.MethodGet:
		// piko's transcript: the session's detail with the end of its
		// history (tail items, 200 unless asked), and the earlier history
		// after it (older).
		d.mu.Lock()
		o := d.detail(s)
		d.mu.Unlock()
		n := 200
		if q, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && q > 0 {
			n = q
		}
		history, _ := o["history"].([]any)
		at := max(0, len(history)-n)
		o["history"] = append([]any{}, history[at:]...)
		if at > 0 {
			o["historyStart"] = at
		}
		send(w, map[string]any{"tail": o, "older": append([]any{}, history[:at]...)})
	case rest == "" && r.Method == http.MethodDelete, rest == "archive":
		d.mu.Lock()
		delete(d.sessions, id)
		d.mu.Unlock()
		os.Remove(filepath.Join(d.sessionsDir(), id+".json"))
		w.WriteHeader(204)
	case rest == "events":
		d.stream(w, r, s)
	case rest == "messages" && r.Method == http.MethodPost:
		var q struct {
			Text string `json:"text"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		d.goLive(s)
		tid, queued := d.turn(s, q.Text)
		send(w, map[string]any{"queued": queued, "turnId": tid})
	case rest == "direction" && r.Method == http.MethodPost:
		var q struct {
			Text string `json:"text"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		d.mu.Lock()
		defer d.mu.Unlock()
		if s.status != "running" {
			send(w, map[string]any{"delivered": false})
			return
		}
		n := dnote{"nt-" + randomHex(6), q.Text}
		s.notes = append(s.notes, n)
		send(w, map[string]any{"delivered": true, "id": n.id})
	case rest == "direction/withdraw" && r.Method == http.MethodPost:
		var q struct {
			IDs []string `json:"ids"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		d.mu.Lock()
		defer d.mu.Unlock()
		withdrawn, kept := []string{}, s.notes[:0:0]
		for _, n := range s.notes {
			if contains(q.IDs, n.id) {
				withdrawn = append(withdrawn, n.id)
			} else {
				kept = append(kept, n)
			}
		}
		s.notes = kept
		send(w, map[string]any{"withdrawn": withdrawn})
	case rest == "direction/now" && r.Method == http.MethodPost && !d.lacks("direction-now"):
		d.mu.Lock()
		if len(s.notes) > 0 && s.step != nil {
			s.step()
		}
		d.mu.Unlock()
		w.WriteHeader(204)
	case rest == "interrupt":
		d.mu.Lock()
		if s.cancel != nil {
			s.cancel()
		}
		d.mu.Unlock()
		w.WriteHeader(204)
	case rest == "stop" && r.Method == http.MethodPost && !d.lacks("stop"):
		d.mu.Lock()
		if s.cancel != nil {
			s.cancel()
		}
		if s.goal != nil {
			s.goal.paused = true
		}
		d.mu.Unlock()
		w.WriteHeader(204)
	case rest == "goal" && r.Method == http.MethodPost:
		var q struct {
			Args string `json:"args"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		send(w, d.setGoal(s, strings.TrimSpace(q.Args)))
	case rest == "attach":
		d.goLive(s)
		send(w, d.summary(s))
	case rest == "state" || rest == "settings":
		send(w, map[string]any{"model": s.Model, "permissionMode": firstOf(s.Mode, "accept-edits"), "workspace": s.Workspace, "status": s.status})
	case rest == "rename":
		var q struct {
			Name string `json:"name"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		d.mu.Lock()
		s.Name = q.Name
		d.save(s)
		d.mu.Unlock()
		send(w, d.summary(s))
	case (rest == "mcp" || strings.HasPrefix(rest, "mcp/")) && !d.isLive(s):
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": "Not Found", "status": 404, "detail": "session is not live; attach it first"})
	case rest == "mcp":
		d.mcpState(w, s)
	case strings.HasPrefix(rest, "mcp/") && strings.HasSuffix(rest, "/reconnect"):
		d.connectMCP(s)
		d.mcpState(w, s)
	default:
		problem(w, 404, "Not Found", "no such route", "not_found")
	}
}

func newSessionID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

func (d *daemon) create(w http.ResponseWriter, r *http.Request) {
	var q map[string]any
	json.NewDecoder(r.Body).Decode(&q)
	str := func(k string) string { s, _ := q[k].(string); return s }
	if str("model") == "" {
		problem(w, 422, "Model invalid", "model is required: pass one or set a default with the interactive TUI", "model_invalid")
		return
	}
	ws := str("workspace")
	if strings.HasPrefix(ws, "~/") {
		ws = filepath.Join(d.home, ws[2:])
	}
	if ws == "" || ws == "~" {
		ws = d.home
	}
	// As pw code says of a folder that is not there.
	if st, err := os.Stat(ws); err != nil || !st.IsDir() {
		problem(w, 422, "Workspace invalid", fmt.Sprintf("workspace %q does not exist", ws), "workspace_invalid")
		return
	}
	s := &dsession{ID: newSessionID(), Workspace: ws, Model: str("model"), Name: str("name"), CreatedAt: now(), UpdatedAt: now(), History: []any{},
		Agents: str("agentsJson"), Mode: str("permissionMode"), sign: ReadIdentity(d.getenv), status: "idle", live: true, wake: make(chan struct{})}
	d.mu.Lock()
	d.sessions[s.ID] = s
	d.add(s, event{"type": "state", "state": map[string]any{"model": s.Model, "permissionMode": firstOf(s.Mode, "accept-edits")}})
	d.save(s)
	o := d.summary(s)
	o["history"], o["lastSeq"] = s.History, d.seq
	d.mu.Unlock()
	d.connectMCP(s)
	if t := str("prompt"); t != "" {
		d.turn(s, t)
	}
	send(w, o)
}

func (d *daemon) directories(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if p == "" || p == "~" {
		p = d.home
	} else if strings.HasPrefix(p, "~/") {
		p = filepath.Join(d.home, p[2:])
	}
	ents, err := os.ReadDir(p)
	if errors.Is(err, fs.ErrNotExist) {
		problem(w, 422, "Workspace invalid", fmt.Sprintf("directory %q does not exist", p), "workspace_invalid")
		return
	}
	if err != nil {
		problem(w, 404, "Not Found", err.Error(), "directory_not_found")
		return
	}
	out := []any{}
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, map[string]any{"name": e.Name()})
		}
	}
	send(w, map[string]any{"path": p, "home": d.home, "entries": out})
}

/* ---- events, over a WebSocket ---- */

func (d *daemon) stream(w http.ResponseWriter, r *http.Request, s *dsession) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	// The platform's relay sends {"type":"heartbeat"} every heartbeat
	// seconds where asked; the stand-in's feed does it for the relay.
	beat := 20 * time.Second
	if h, _ := strconv.Atoi(r.URL.Query().Get("heartbeat")); h > 0 {
		beat = time.Duration(h) * time.Second
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	hj, ok := w.(http.Hijacker)
	if key == "" || !ok {
		problem(w, 400, "Bad Request", "a WebSocket upgrade is required", "bad_request")
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	fmt.Fprintf(brw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
	brw.Flush()
	gone := make(chan struct{})
	go func() {
		// Frames from the client are read only to see it go.
		io.Copy(io.Discard, brw)
		close(gone)
	}()
	sent := 0
	for {
		d.mu.Lock()
		var out []event
		for i := sent; i < len(s.events); i++ {
			if n, _ := s.events[i]["seq"].(int64); n > after {
				out = append(out, s.events[i])
			}
		}
		sent = len(s.events)
		wake := s.wake
		d.mu.Unlock()
		for _, e := range out {
			b, _ := json.Marshal(e)
			if writeFrame(conn, b) != nil {
				return
			}
		}
		select {
		case <-wake:
		case <-gone:
			return
		case <-time.After(beat):
			var b []byte
			if r.URL.Query().Get("heartbeat") != "" {
				b = []byte(`{"type":"heartbeat"}`)
			}
			if writeFrame(conn, b) != nil {
				return
			}
		}
	}
}

// writeFrame writes one text frame, or a ping when b is nil.
func writeFrame(c net.Conn, b []byte) error {
	op := byte(0x81)
	if b == nil {
		op = 0x89
	}
	h := []byte{op}
	switch n := len(b); {
	case n < 126:
		h = append(h, byte(n))
	case n < 1<<16:
		h = append(h, 126, byte(n>>8), byte(n))
	default:
		h = append(h, 127, 0, 0, 0, 0, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
	c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := c.Write(append(h, b...))
	return err
}

/* ---- a turn ---- */

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// setGoal is /goal with args: a condition sets the goal and starts a turn
// on it; "" reads it; pause, resume and clear do what they say.
func (d *daemon) setGoal(s *dsession, args string) map[string]any {
	d.mu.Lock()
	g, out, start := s.goal, "", ""
	switch {
	case args == "" && g == nil, (args == "pause" || args == "resume" || args == "clear") && g == nil:
		out = "No goal is set."
	case args == "":
		out = "Goal: " + g.condition
		if g.paused {
			out += " (paused; /goal resume to pick it back up)"
		}
	case args == "pause" && g.paused:
		out = "The goal is already paused."
	case args == "pause":
		g.paused, out = true, "Goal paused; /goal resume to pick it back up."
	case args == "resume" && !g.paused:
		out = "This goal is still active: " + g.condition
	case args == "resume":
		g.paused, out, start = false, "Goal resumed: "+g.condition, g.condition
	case args == "clear":
		s.goal, out = nil, "Goal cleared."
	default:
		s.goal = &dgoal{condition: args, since: time.Now()}
		out, start = "Goal set: "+args, args
	}
	res := map[string]any{"output": out}
	if s.goal != nil {
		res["condition"], res["status"] = s.goal.condition, s.goal.status()
	}
	d.mu.Unlock()
	if start != "" {
		d.goLive(s)
		d.turn(s, start)
	}
	return res
}

// turn starts text as a turn, or queues it behind the one running.
func (d *daemon) turn(s *dsession, text string) (string, bool) {
	tid := "tn-" + randomHex(8)
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.status == "running" {
		s.queue = append(s.queue, queuedTurn{tid, text})
		return tid, true
	}
	d.start(s, tid, text)
	return tid, false
}

// start runs text as turn tid (d.mu held).
func (d *daemon) start(s *dsession, tid, text string) {
	ctx, cancel := context.WithCancel(context.Background())
	s.status, s.turnID, s.cancel, s.turnAt = "running", tid, cancel, now()
	id := "msg_" + randomHex(8)
	d.add(s, event{"type": "user_message", "content": text, "turnId": tid, "messageId": id})
	s.turnFrom = len(s.History)
	s.said(text, id)
	// The first step's, so Send now finds it from the start.
	stepCtx, cut := context.WithCancel(ctx)
	s.step = cut
	go d.run(ctx, stepCtx, cut, s, tid, text, s.sign)
}

func (d *daemon) end(s *dsession, tid string, started time.Time, e event) {
	e["turnId"] = tid
	e["turnEnd"] = map[string]any{"durationMs": time.Since(started).Milliseconds(), "endedAt": now()}
	d.mu.Lock()
	d.add(s, e)
	// A turn's end in its history, as piko records it: a turn_end after
	// its last item; after an error, the error, which names the turn; a
	// stop after something was recorded, the mark of a stop, which names
	// the turn, and no turn_end; a stop before that, nothing, the prompt
	// dropped with it.
	c, _ := e["content"].(string)
	turnEnd := map[string]any{"kind": "turn_end", "turnEnd": e["turnEnd"], "replyId": s.reply}
	switch {
	case e["type"] == "done":
		s.answered(c)
		s.History = append(s.History, turnEnd)
	case e["interrupted"] == true && len(s.History) > s.turnFrom+1:
		s.History = append(s.History, map[string]any{"kind": "assistant", "text": "[Request interrupted by the user.]", "turnId": tid, "replyId": s.reply})
	case e["interrupted"] == true:
		s.History = s.History[:s.turnFrom]
	default:
		s.History = append(s.History, map[string]any{"kind": "error", "text": c, "turnId": tid, "replyId": s.reply}, turnEnd)
	}
	s.status, s.cancel, s.step, s.UpdatedAt = "idle", nil, nil, now()
	d.save(s)
	// What was steered too late for the turn is a turn of its own, next.
	for _, n := range s.notes {
		s.queue = append(s.queue, queuedTurn{"tn-" + randomHex(8), n.text})
	}
	s.notes = nil
	if len(s.queue) > 0 {
		q := s.queue[0]
		s.queue = s.queue[1:]
		d.start(s, q.id, q.text)
	}
	d.mu.Unlock()
}

func (d *daemon) note(s *dsession, e event) {
	d.mu.Lock()
	d.add(s, e)
	d.mu.Unlock()
}

// modelError is a model call the platform refused.
type modelError struct {
	status int
	body   string
}

func (e *modelError) Error() string {
	return fmt.Sprintf("API error %d %s: %s", e.status, http.StatusText(e.status), e.body)
}

// run is a turn: a step, then one more for each time text was steered into
// it, as pw code's model reads it at its next step.
func (d *daemon) run(ctx, stepCtx context.Context, cut context.CancelFunc, s *dsession, tid, text string, sign *Identity) {
	started := time.Now()
	for {
		reply, now, ended := d.runStep(ctx, stepCtx, s, tid, text, sign, started)
		cut()
		if ended {
			return
		}
		d.mu.Lock()
		notes := s.notes
		s.notes, s.step = nil, nil
		if len(notes) == 0 {
			d.mu.Unlock()
			d.note(s, event{"type": "chunk", "content": reply, "turnId": tid})
			d.end(s, tid, started, event{"type": "done", "content": reply, "iters": 1, "turn": map[string]any{"iters": 1, "model": s.Model}})
			return
		}
		// A step asked to read the steered text now is cut short, and its
		// reply is not kept; one that ended keeps its reply.
		if !now {
			d.add(s, event{"type": "chunk", "content": reply, "turnId": tid})
			s.answered(reply)
		}
		said := []string{}
		for _, n := range notes {
			id := "msg_" + randomHex(8)
			d.add(s, event{"type": "user_note", "content": n.text, "noteId": n.id, "turnId": tid, "messageId": id})
			s.said(n.text, id)
			said = append(said, n.text)
		}
		text = strings.Join(said, "\n")
		stepCtx, cut = context.WithCancel(ctx)
		s.step = cut
		d.mu.Unlock()
	}
}

// takeAsked is how long a message that says "take Ns" waits for its model.
var takeAsked = regexp.MustCompile(`\btake (\d{1,3})s\b`)

// runStep is one model call. now reports it was cut short to read steered
// text; ended, that it ended the turn, as an error or a stop does.
func (d *daemon) runStep(ctx, stepCtx context.Context, s *dsession, tid, text string, sign *Identity, started time.Time) (reply string, now, ended bool) {
	if m := takeAsked.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		select {
		case <-stepCtx.Done():
		case <-time.After(time.Duration(n) * time.Second):
		}
	}
	for attempt := 1; ; attempt++ {
		var err error
		if stepCtx.Err() == nil {
			reply, err = d.complete(stepCtx, s, text, sign)
			if err == nil {
				break
			}
		}
		if ctx.Err() != nil {
			d.end(s, tid, started, event{"type": "error", "content": "stream error: context canceled", "interrupted": true})
			return "", false, true
		}
		if stepCtx.Err() != nil {
			return "", true, false
		}
		var me *modelError
		if errors.As(err, &me) && (me.status == 401 || me.status == 403) {
			d.note(s, event{"type": "notice", "content": "\n⚠️ Authentication failed: your sign-in, token or API key is expired or invalid.\nRun `/auth` to sign in again without leaving this session.\n", "recorded": true, "turnId": tid})
			d.end(s, tid, started, event{"type": "error", "content": "authentication expired or invalid (run /auth to sign in again): " + me.Error()})
			return "", false, true
		}
		if errors.As(err, &me) {
			d.end(s, tid, started, event{"type": "error", "content": "stream error: " + me.Error()})
			return "", false, true
		}
		if attempt > len(retryDelays) {
			d.end(s, tid, started, event{"type": "error", "content": "stream error: " + err.Error()})
			return "", false, true
		}
		wait := retryDelays[attempt-1]
		d.note(s, event{"type": "notice", "content": fmt.Sprintf("\nConnection interrupted (%s).\nRetrying in about %ds… (attempt %d/%d)\n\n", err.Error(), wait, attempt, len(retryDelays)), "recorded": true, "turnId": tid})
		select {
		case <-stepCtx.Done():
		case <-time.After(time.Duration(float64(wait) * d.scale * float64(time.Second))):
		}
	}
	if name, args, ok := toolAsked(text); ok {
		d.callTool(ctx, s, tid, name, args)
	}
	return reply, false, false
}

// complete is one model call to the platform the sign-in names.
func (d *daemon) complete(ctx context.Context, s *dsession, text string, sign *Identity) (string, error) {
	server := ""
	if sign != nil {
		server = sign.Server
	}
	body, _ := json.Marshal(map[string]any{"model": s.Model, "stream": true, "messages": []any{map[string]any{"role": "user", "content": text}}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/api/openai/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("executing request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if sign != nil {
		req.Header.Set("Authorization", "Bearer "+sign.Secret())
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("executing request: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return "", &modelError{res.StatusCode, strings.TrimSpace(string(b))}
	}
	var out strings.Builder
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok || line == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(line), &c) == nil {
			for _, ch := range c.Choices {
				out.WriteString(ch.Delta.Content)
			}
		}
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return out.String(), nil
}

// toolAsked reads "use tool NAME {args}" at the start of a message.
func toolAsked(text string) (string, map[string]any, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), "use tool ")
	if !ok {
		return "", nil, false
	}
	name, argText, _ := strings.Cut(rest, " ")
	args := map[string]any{}
	if strings.TrimSpace(argText) != "" {
		json.Unmarshal([]byte(argText), &args)
	}
	return name, args, name != ""
}

func (d *daemon) callTool(ctx context.Context, s *dsession, tid, name string, args map[string]any) {
	b := make([]byte, 6)
	rand.Read(b)
	call := "call_" + hex.EncodeToString(b)
	full := "mcp__studio__" + name
	ab, _ := json.Marshal(args)
	d.note(s, event{"type": "tool_start", "callId": call, "name": full, "args": string(ab), "turnId": tid})
	d.waitMCP(s)
	d.mu.Lock()
	c := s.mcp["studio"]
	d.mu.Unlock()
	result, isErr := "", false
	if c == nil || c.err != "" {
		why := "no MCP server named studio"
		if c != nil {
			why = c.err
		}
		result, isErr = "Error: "+why, true
	} else {
		res, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
		switch {
		case err != nil:
			result, isErr = "Error: "+err.Error(), true
		default:
			var r struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			}
			json.Unmarshal(res, &r)
			var t []string
			for _, x := range r.Content {
				t = append(t, x.Text)
			}
			result, isErr = strings.Join(t, "\n"), r.IsError
			if isErr && !strings.HasPrefix(result, "Error:") {
				result = "Error: " + result
			}
		}
	}
	d.note(s, event{"type": "tool_end", "callId": call, "name": full, "result": result, "isError": isErr, "turnId": tid})
	d.mu.Lock()
	s.History = append(s.History, map[string]any{"kind": "tool_call", "toolName": full, "callId": call, "result": result, "isError": isErr, "replyId": s.reply})
	d.mu.Unlock()
}

/* ---- MCP servers ---- */

type mcpConn struct {
	name  string
	err   string
	tools []string
	// http
	url     string
	headers map[string]string
	// stdio
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	mu  sync.Mutex
	id  int
}

func (c *mcpConn) close() {
	if c.cmd != nil && c.cmd.Process != nil {
		c.in.Close()
		c.cmd.Process.Kill()
	}
}

func (c *mcpConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.id++
	// In pw code's order, jsonrpc first: the Studio's stdio entry reads the
	// id from a line that starts {"jsonrpc":"2.0","id":
	msg, _ := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{"2.0", c.id, method, params})
	var line []byte
	if c.url != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(msg))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range c.headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
		}
		line = b
		if i := bytes.Index(b, []byte("data: ")); i >= 0 && strings.Contains(res.Header.Get("Content-Type"), "event-stream") {
			line, _, _ = bytes.Cut(b[i+6:], []byte("\n"))
		}
	} else {
		if _, err := c.in.Write(append(msg, '\n')); err != nil {
			return nil, err
		}
		type got struct {
			b   []byte
			err error
		}
		ch := make(chan got, 1)
		go func() {
			for {
				b, err := c.out.ReadBytes('\n')
				if err != nil {
					ch <- got{nil, err}
					return
				}
				var m struct {
					ID *int `json:"id"`
				}
				if json.Unmarshal(b, &m) == nil && m.ID != nil && *m.ID == c.id {
					ch <- got{b, nil}
					return
				}
			}
		}()
		select {
		case g := <-ch:
			if g.err != nil {
				return nil, fmt.Errorf("the server ended: %v", g.err)
			}
			line = g.b
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(60 * time.Second):
			return nil, errors.New("no answer in 60s")
		}
	}
	var res struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &res); err != nil {
		return nil, fmt.Errorf("not a JSON-RPC answer: %.200s", line)
	}
	if res.Error != nil {
		return nil, errors.New(res.Error.Message)
	}
	return res.Result, nil
}

func (d *daemon) isLive(s *dsession) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return s.live
}

// goLive makes a loaded session live: its MCP servers start.
func (d *daemon) goLive(s *dsession) {
	d.mu.Lock()
	was := s.live
	s.live = true
	d.mu.Unlock()
	if !was {
		d.connectMCP(s)
	}
}

// connectMCP starts the session's MCP servers: the person's (user scope)
// and the agent's the Studio named, as pw code does when a session starts.
func (d *daemon) connectMCP(s *dsession) {
	servers := map[string]map[string]any{}
	for n, c := range ReadMCP(d.getenv) {
		servers[n] = c
	}
	if s.Agents != "" {
		var agents map[string]struct {
			MCP []map[string]map[string]any `json:"mcpServers"`
		}
		if json.Unmarshal([]byte(s.Agents), &agents) == nil {
			for _, a := range agents {
				for _, m := range a.MCP {
					for n, c := range m {
						servers[n] = c
					}
				}
			}
		}
	}
	done := make(chan struct{})
	d.mu.Lock()
	for _, c := range s.mcp {
		c.close()
	}
	s.mcp, s.mcpDone = map[string]*mcpConn{}, done
	d.mu.Unlock()
	go func() {
		defer close(done)
		for name, cfg := range servers {
			c := d.startMCP(name, cfg)
			d.mu.Lock()
			s.mcp[name] = c
			if c.err != "" {
				d.add(s, event{"type": "warning", "content": "mcp " + name + ": " + c.err})
			}
			d.mu.Unlock()
		}
	}()
}

func (d *daemon) waitMCP(s *dsession) {
	d.mu.Lock()
	done := s.mcpDone
	d.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(90 * time.Second):
		}
	}
}

func (d *daemon) startMCP(name string, cfg map[string]any) *mcpConn {
	c := &mcpConn{name: name, headers: map[string]string{}}
	if u, _ := cfg["url"].(string); u != "" {
		c.url = u
		if h, ok := cfg["headers"].(map[string]any); ok {
			for k, v := range h {
				c.headers[k], _ = v.(string)
			}
		}
	} else {
		command, _ := cfg["command"].(string)
		var args []string
		if a, ok := cfg["args"].([]any); ok {
			for _, x := range a {
				s, _ := x.(string)
				args = append(args, s)
			}
		}
		cmd := exec.Command(command, args...)
		cmd.Dir = d.home
		var errb bytes.Buffer
		cmd.Stderr = &errb
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		memlimit.Prepare(cmd, memlimit.Service)
		if err := cmd.Start(); err != nil {
			c.err = err.Error()
			return c
		}
		memlimit.Mark(cmd.Process.Pid, memlimit.Service)
		c.cmd, c.in, c.out = cmd, in, bufio.NewReader(out)
		defer func() {
			if c.err != "" {
				if l := lastLine(errb.String()); l != "" {
					c.err += " (" + l + ")"
				}
			}
		}()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := c.call(ctx, "initialize", map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "pw-code-stand", "version": "0"}}); err != nil {
		c.err = err.Error()
		return c
	}
	res, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		c.err = err.Error()
		return c
	}
	var tl struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	json.Unmarshal(res, &tl)
	for _, t := range tl.Tools {
		c.tools = append(c.tools, t.Name)
	}
	return c
}

func lastLine(s string) string {
	last := ""
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			last = l
		}
	}
	return last
}

func (d *daemon) mcpState(w http.ResponseWriter, s *dsession) {
	d.waitMCP(s)
	d.mu.Lock()
	out := []any{}
	for name, c := range s.mcp {
		tools := []any{}
		for _, t := range c.tools {
			tools = append(tools, map[string]any{"name": t})
		}
		o := map[string]any{"name": name, "connected": c.err == "", "tools": tools}
		if c.err != "" {
			o["err"] = c.err
		}
		out = append(out, o)
	}
	d.mu.Unlock()
	send(w, out)
}
