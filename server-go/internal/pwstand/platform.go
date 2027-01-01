//go:build !windows

package pwstand

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The platform's HTTP API, for the calls the Studio and pw code make: who
// a key is, the models and a model's answer, the pw code listing of a
// person's machines and sessions, and the relay to one machine's daemon,
// as the person. Keys and sign-in tokens are read as Whom reads them, so a
// refused key or an expired token gets 401 from every route.
//
// A machine is a cluster the person may log in to (Visible). The relay
// reaches its daemon as the person, by pw ssh … pw code daemon proxy
// --ensure, as the platform's tunnel reaches a daemon that connected to
// it. A machine is listed "connected" when the person's pw code there is
// signed in to the platform (a daemon with no sign-in cannot connect),
// else "disconnected".

// Refused is the platform's body for a key or token it does not take.
const Refused = `{"error":"Unauthorized"}`

// Platform serves the platform's API from the config at path, read at
// each call, so a test can change it while it runs.
type Platform struct {
	Config string
}

func bearer(r *http.Request) string {
	return strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

func (p *Platform) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cfg, err := Load(p.Config)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	cfg.Posix = true
	a, _ := cfg.Whom(bearer(r))
	who := "-"
	if a != nil {
		who = a.Name
	}
	cfg.log(Entry{Key: who, Args: "HTTP " + r.Method + " " + r.URL.Path})
	if a == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, Refused)
		return
	}
	path := r.URL.Path
	switch {
	case path == "/api/auth/whoami":
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "user:"+a.Name)
	case path == "/api/auth/whoami/organization":
		send(w, a.Organization)
	case path == "/api/groups":
		// The groups the account is in; null where it is in none.
		var out []any
		for _, g := range cfg.Groups {
			if slices.Contains(g.Members, a.Name) {
				out = append(out, map[string]any{"name": g.Name, "gid": g.GID, "description": g.Description, "organization": g.Organization, "members": len(g.Members)})
			}
		}
		send(w, out)
	case strings.HasSuffix(path, "/openai/v1/models"):
		send(w, map[string]any{"object": "list", "data": []any{map[string]any{"id": "stand/model-a", "object": "model", "owned_by": "stand"}}})
	case strings.HasSuffix(path, "/openai/v1/chat/completions"):
		p.complete(w, r, a)
	case path == "/api/code/sessions":
		p.listing(w, cfg, a, bearer(r))
	case strings.HasPrefix(path, "/api/code/machines/"), strings.HasPrefix(path, "/ws/code/machines/"):
		p.relay(w, r, cfg, a, bearer(r))
	case path == "/api/clusters":
		out := []any{}
		for _, k := range cfg.Visible(a) {
			out = append(out, map[string]any{"name": k.Name, "user": k.Owner, "uri": "pw://" + k.Owner + "/" + k.Name, "type": "existing", "status": "on"})
		}
		send(w, out)
	default:
		send(w, map[string]any{})
	}
}

// complete answers a model call, streamed as the gateway streams it. A
// last message from the person holding "stand-tool NAME {args}" calls the
// tool offered whose name is NAME or ends in "__NAME" with those arguments,
// so a real pw runs a tool (the Studio's, say) and keeps its answer; a
// tool's answer is then said back in short.
func (p *Platform) complete(w http.ResponseWriter, r *http.Request, a *Account) {
	var q struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	json.NewDecoder(r.Body).Decode(&q)
	said, role, review := "", "", false
	if n := len(q.Messages); n > 0 {
		role = q.Messages[n-1].Role
		said = contentText(q.Messages[n-1].Content)
	}
	for _, m := range q.Messages {
		// pw's review of an action asks for an assessment: allowed, as
		// the stand-in runs only what its tests ask for.
		if t := contentText(m.Content); strings.Contains(t, "`outcome`") && strings.Contains(t, "risk_level") {
			review = true
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if role == "user" && !review {
		if name, args, ok := standTool(said); ok {
			for _, t := range q.Tools {
				if t.Function.Name == name || strings.HasSuffix(t.Function.Name, "__"+name) {
					call := map[string]any{"index": 0, "id": "call_stand_1", "type": "function", "function": map[string]any{"name": t.Function.Name, "arguments": args}}
					c, _ := json.Marshal(map[string]any{"object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "tool_calls": []any{call}}}}})
					fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n", c)
					return
				}
			}
		}
	}
	if r := []rune(said); len(r) > 60 {
		said = string(r[:60])
	}
	reply := "The model answers " + a.Name + ": " + said
	if role == "tool" {
		reply = "The model read the tool's answer: " + said
	}
	if review {
		reply = `{"outcome": "allow"}`
	}
	c, _ := json.Marshal(map[string]any{"object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": reply}}}})
	fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", c)
}

// contentText is a message's text: a string, or its text parts.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, pt := range parts {
		if pt.Type == "text" {
			b.WriteString(pt.Text)
		}
	}
	return b.String()
}

// standTool is the tool a message asks the stand-in's model to call:
// "stand-tool NAME {args}", the arguments a JSON object to the line's end.
func standTool(said string) (name, args string, ok bool) {
	i := strings.Index(said, "stand-tool ")
	if i < 0 {
		return "", "", false
	}
	line, _, _ := strings.Cut(said[i+len("stand-tool "):], "\n")
	name, args, _ = strings.Cut(strings.TrimSpace(line), " ")
	args = strings.TrimSpace(args)
	if args == "" {
		args = "{}"
	}
	if name == "" || !json.Valid([]byte(args)) {
		return "", "", false
	}
	return name, args, true
}

func machineID(k *Cluster) string {
	if k.ID != "" {
		return k.ID
	}
	return "m-" + k.Name
}

func (p *Platform) machine(cfg *Config, a *Account, id string) *Cluster {
	for _, k := range cfg.Visible(a) {
		if machineID(&k) == id {
			c := k
			return &c
		}
	}
	return nil
}

// onMachine runs command on machine k as the account with key, through
// pw ssh, and answers its output.
func onMachine(cfg *Config, k *Cluster, key, command string) (string, int) {
	r, w, _ := os.Pipe()
	er, ew, _ := os.Pipe()
	in, _ := os.Open(os.DevNull)
	defer in.Close()
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); r.Close(); done <- string(b) }()
	go func() { io.Copy(io.Discard, er); er.Close() }()
	code := cfg.Run([]string{"ssh", "pw://" + k.Owner + "/" + k.Name, command}, key, Stdio{In: in, Out: w, Err: ew, Files: []*os.File{in, w, ew}})
	w.Close()
	ew.Close()
	return <-done, code
}

func (p *Platform) listing(w http.ResponseWriter, cfg *Config, a *Account, key string) {
	machines, sessions := []any{}, []any{}
	for _, k := range cfg.Visible(a) {
		id := machineID(&k)
		kind := k.Kind
		if kind == "" {
			kind = "existing"
		}
		out, _ := onMachine(cfg, &k, key, `sh -c "pw auth whoami >/dev/null 2>&1 && echo signed-in; pw code daemon status"`)
		status := "disconnected"
		if strings.Contains(out, "signed-in") {
			status = "connected"
		}
		// sessionGroups and forkMidTurn as the platform has them for a pw
		// that takes groups and a fork while a turn runs.
		machines = append(machines, map[string]any{"id": id, "name": k.Name, "kind": kind, "owner": k.Owner, "hostname": k.Name, "status": status,
			"remoteStart": true, "remoteMaxPermissionMode": "accept-edits", "permissionMode": "accept-edits", "directories": true,
			"sessionGroups": true, "forkMidTurn": true,
			"permissionModes": []string{"read-only", "accept-edits", "auto", "plan"}})
		if status != "connected" || !strings.Contains(out, "Daemon running") {
			continue
		}
		res, err := p.daemonCall(cfg, &k, key, "GET", "/v1/sessions", nil)
		if err != nil {
			continue
		}
		var list []map[string]any
		json.Unmarshal(res, &list)
		for _, s := range list {
			s["machineId"] = id
			sessions = append(sessions, s)
		}
	}
	send(w, map[string]any{"machines": machines, "sessions": sessions})
}

// pipeConn is a net.Conn over a pw ssh call's standard files.
type pipeConn struct {
	r    *os.File
	w    *os.File
	done chan int
}

func (c *pipeConn) Read(b []byte) (int, error)         { return c.r.Read(b) }
func (c *pipeConn) Write(b []byte) (int, error)        { return c.w.Write(b) }
func (c *pipeConn) Close() error                       { c.w.Close(); c.r.Close(); return nil }
func (c *pipeConn) LocalAddr() net.Addr                { return &net.UnixAddr{Name: "relay", Net: "unix"} }
func (c *pipeConn) RemoteAddr() net.Addr               { return &net.UnixAddr{Name: "relay", Net: "unix"} }
func (c *pipeConn) SetDeadline(t time.Time) error      { return nil }
func (c *pipeConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *pipeConn) SetWriteDeadline(t time.Time) error { return nil }

// dialDaemon is a connection to the account's daemon on machine k.
func dialDaemon(cfg *Config, k *Cluster, key string) (*pipeConn, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	errR, errW, _ := os.Pipe()
	go func() { io.Copy(io.Discard, errR); errR.Close() }()
	c := &pipeConn{r: outR, w: inW, done: make(chan int, 1)}
	go func() {
		code := cfg.Run([]string{"ssh", "pw://" + k.Owner + "/" + k.Name, "pw code daemon proxy --ensure"}, key,
			Stdio{In: inR, Out: outW, Err: errW, Files: []*os.File{inR, outW, errW}})
		inR.Close()
		outW.Close()
		errW.Close()
		c.done <- code
	}()
	return c, nil
}

func (p *Platform) daemonCall(cfg *Config, k *Cluster, key, method, path string, body []byte) ([]byte, error) {
	c, err := dialDaemon(cfg, k, key)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	req, _ := http.NewRequest(method, "http://daemon"+path, strings.NewReader(string(body)))
	req.Header.Set("Connection", "close")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := req.Write(c); err != nil {
		return nil, err
	}
	res, err := http.ReadResponse(bufio.NewReader(c), req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return b, fmt.Errorf("daemon answered %d", res.StatusCode)
	}
	return b, nil
}

// relay sends /api/code/machines/<id>/<rest> to the daemon as /v1/<rest>,
// WebSocket upgrades included, over a connection of its own.
func (p *Platform) relay(w http.ResponseWriter, r *http.Request, cfg *Config, a *Account, key string) {
	// The platform serves a session's events at /ws/code/machines/...
	rest := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/code/machines/"), "/ws/code/machines/")
	id, tail, _ := strings.Cut(rest, "/")
	k := p.machine(cfg, a, id)
	if k == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(404)
		io.WriteString(w, `{"error":"machine not found"}`)
		return
	}
	c, err := dialDaemon(cfg, k, key)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	defer c.Close()
	out := r.Clone(r.Context())
	out.URL = &url.URL{Path: "/v1/" + tail, RawQuery: r.URL.RawQuery}
	out.RequestURI, out.Host = "", "daemon"
	out.Header.Del("Authorization")
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		out.Header.Set("Connection", "close")
		if err := out.Write(c); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		res, err := http.ReadResponse(bufio.NewReader(c), out)
		if err != nil {
			http.Error(w, "the machine's piko did not answer: "+err.Error(), 502)
			return
		}
		defer res.Body.Close()
		for k, v := range res.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no upgrade", 500)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	if err := out.Write(c); err != nil {
		return
	}
	go func() {
		if n := brw.Reader.Buffered(); n > 0 {
			b, _ := brw.Reader.Peek(n)
			c.Write(b)
		}
		io.Copy(c, conn)
		c.w.Close()
	}()
	io.Copy(conn, c)
}

// SessionProxy is the platform's session proxy in front of a Studio: it
// takes a request with the person's own platform credential (a key, or a
// token from pw auth token --print) as its bearer, and sends it on to the
// Studio with a session token for them (x-pw-user-token, minted with the
// bed's key) and where it came in (X-Forwarded-*), the prefix taken off.
//
// WaitFile, where it names a file that holds a number of seconds, is how
// long the proxy waits for the Studio to begin its answer, read at each
// request: past it the proxy gives up and answers 503 with nothing of the
// Studio's, as the platform's proxy does in front of a Studio slow to
// answer. No file, or 0, waits as long as the Studio takes.
type SessionProxy struct {
	Config, Upstream, Priv, Prefix string
	WaitFile                       string
}

// wait is how long the proxy waits for the Studio's answer now, 0 for as
// long as it takes.
func (s *SessionProxy) wait() time.Duration {
	if s.WaitFile == "" {
		return 0
	}
	b, err := os.ReadFile(s.WaitFile)
	if err != nil {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	if err != nil || f <= 0 {
		return 0
	}
	return time.Duration(f * float64(time.Second))
}

func (s *SessionProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cfg, err := Load(s.Config)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, s.Prefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	a, _ := cfg.Whom(bearer(r))
	who := ""
	if a != nil {
		who = a.Name
	}
	cfg.log(Entry{Key: who, Args: "PROXY " + r.Method + " " + r.URL.Path})
	if a == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, Refused)
		return
	}
	tok, err := Mint(s.Priv, a.Name, "stand-issuer", "stand-studio", 10*time.Minute)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	up, _ := url.Parse(s.Upstream)
	host := r.Host
	rp := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(up)
			pr.Out.URL.Path = "/" + strings.TrimPrefix(rest, "/")
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Set("x-pw-user-token", tok)
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			pr.Out.Header.Set("X-Forwarded-Host", host)
			pr.Out.Header.Set("X-Forwarded-Prefix", s.Prefix)
		},
	}
	if d := s.wait(); d > 0 {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ResponseHeaderTimeout = d
		rp.Transport = t
		rp.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
			cfg.log(Entry{Key: who, Args: "PROXY gave up: " + err.Error()})
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
	// The Studio answers a chat message with its stream's headers as soon
	// as it has read the body, and the Transport reads the body once more
	// after its last byte: without full duplex, Go's HTTP/1 server has
	// closed the body by then, and the Transport drops its connection to
	// the Studio mid-answer. A writer that cannot keeps the default.
	if r.ContentLength != 0 {
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			fullDuplexOff.Do(func() { cfg.log(Entry{Key: who, Args: "PROXY without full duplex: " + err.Error()}) })
		}
	}
	rp.ServeHTTP(w, r)
}

var fullDuplexOff sync.Once
