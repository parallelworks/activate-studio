package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// A fake model gateway replaying scripted answers, and normal, which
// takes out of a stream what differs from run to run.

// reply is one scripted gateway answer.
type reply struct {
	status int
	// sse frames (data objects), or a JSON body when status is set or
	// whole is true
	frames []any
	body   any
	whole  bool
	// fn, when set, makes the reply from the request's body, as a model
	// answering the prompt it was sent would.
	fn func(req []byte) reply
	// wait, when set, holds the reply after its first frame until it is
	// closed (or the request goes).
	wait <-chan struct{}
}

type fakeGateway struct {
	mu       sync.Mutex
	queue    []reply
	requests []json.RawMessage
	// api answers platform API paths (with the query) on the gateway's
	// origin, as the platform serves them.
	api map[string]string
	// models is the /models listing, when not the one test model.
	models string
}

func (g *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/models"):
		w.Header().Set("Content-Type", "application/json")
		if g.models != "" {
			io.WriteString(w, g.models)
			break
		}
		io.WriteString(w, `{"data":[{"id":"test-model","object":"model"}]}`)
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		b, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.requests = append(g.requests, b)
		var rp reply
		if len(g.queue) > 0 {
			rp, g.queue = g.queue[0], g.queue[1:]
		} else {
			rp = reply{frames: []any{delta(map[string]any{"content": "(script ran out)"}), finish("stop")}}
		}
		g.mu.Unlock()
		if rp.fn != nil {
			rp = rp.fn(b)
		}
		if rp.status != 0 || rp.whole {
			w.Header().Set("Content-Type", "application/json")
			if rp.status != 0 {
				w.WriteHeader(rp.status)
			}
			json.NewEncoder(w).Encode(rp.body)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for i, f := range rp.frames {
			b, _ := json.Marshal(f)
			fmt.Fprintf(w, "data: %s\n\n", b)
			if i == 0 && rp.wait != nil {
				w.(http.Flusher).Flush()
				select {
				case <-rp.wait:
				case <-r.Context().Done():
					return
				}
			}
		}
		io.WriteString(w, "data: [DONE]\n\n")
	default:
		g.mu.Lock()
		body, ok := g.api[r.URL.RequestURI()]
		g.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}
}

func (g *fakeGateway) load(rs []reply) {
	g.mu.Lock()
	g.queue = append([]reply(nil), rs...)
	g.requests = nil
	g.mu.Unlock()
}

func delta(d map[string]any) map[string]any {
	return map[string]any{"model": "test-model", "choices": []any{map[string]any{"index": 0, "delta": d}}}
}

func finish(reason string) map[string]any {
	return map[string]any{"model": "test-model", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": reason}}}
}

func text(pieces ...string) reply {
	var fs []any
	for _, p := range pieces {
		fs = append(fs, delta(map[string]any{"content": p}))
	}
	return reply{frames: append(fs, finish("stop"))}
}

func call(name string, args string) reply {
	return reply{frames: []any{
		delta(map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call_" + name, "type": "function", "function": map[string]any{"name": name, "arguments": args}}}}),
		finish("tool_calls"),
	}}
}

func post(t *testing.T, base string, body map[string]any) string {
	b, _ := json.Marshal(body)
	res, err := http.Post(base+"/api/chat/stream", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return string(out)
}

var (
	keepaliveRe = regexp.MustCompile(`: keepalive\n\n`)
	srvIDRe     = regexp.MustCompile(`srv-\d+`)
	emIDRe      = regexp.MustCompile(`em-[0-9a-z]{8}-\d+-`)
	ranRe       = regexp.MustCompile(`in \d+s\.`)
	convRe      = regexp.MustCompile(`conv-(node|go)`)
	dateRe      = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T[0-9:.]+Z`)
	nonceRe     = regexp.MustCompile(`nonce(\\?)":(\\?)"[0-9a-z]{8}`)
	// The corpus line of the system prompt follows the index, which the
	// conversation exports of the earlier runs build.
	corpusRe = regexp.MustCompile(`\\n(Corpus index not yet built; search_kb falls back to grep\.|Indexed corpus: [^\\]*)\\n`)
	refRe    = regexp.MustCompile(`\(ref [0-9a-z]+\)`)
	reixRe   = regexp.MustCompile(`re-indexed in \d+ ms`)
	// A GUFI command's time, and the INDEX_BASE in its paths (each server
	// has its own).
	gufiMsRe = regexp.MustCompile(`"ms":\d+`)
	ixGoRe   = regexp.MustCompile(`/ix-go/`)
	rowsMsRe = regexp.MustCompile(`rows in \d+ ms`)
	// A query's cutoff, from the second it ran.
	cutoffRe = regexp.MustCompile(`mtime > \d+`)
	substrRe = regexp.MustCompile(`substr\(rpath\(sname, sroll\), \d+\)`)
)

// sortGufi orders each GUFI command trace of more than one command by
// command: commands that run at once are traced as each ends. Only a
// JSON value (an SSE data line, or the whole text) holding one is
// rewritten.
func sortGufi(s string) string {
	if !strings.Contains(s, `"gufi":[{`) {
		return s
	}
	var walk func(v any) bool
	walk = func(v any) bool {
		changed := false
		switch x := v.(type) {
		case *jsonv.Object:
			for _, k := range x.Keys() {
				c, _ := x.Get(k)
				if arr, ok := c.([]any); ok && k == "gufi" && len(arr) > 1 {
					sort.SliceStable(arr, func(i, j int) bool {
						return jsonv.String(jsonv.Path(arr[i], "command")) < jsonv.String(jsonv.Path(arr[j], "command"))
					})
					changed = true
				}
				changed = walk(c) || changed
			}
		case []any:
			for _, c := range x {
				changed = walk(c) || changed
			}
		}
		return changed
	}
	// Decoded and written again in key order, as JSON.stringify would.
	rewrite := func(text string) (string, bool) {
		v, err := jsonv.Decode([]byte(text))
		if err != nil || !walk(v) {
			return text, false
		}
		b, err := jsonv.Marshal(v)
		if err != nil {
			return text, false
		}
		return string(b), true
	}
	if out, ok := rewrite(s); ok {
		return out
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if rest, ok := strings.CutPrefix(l, "data: "); ok {
			if out, ok := rewrite(rest); ok {
				lines[i] = "data: " + out
			}
		}
	}
	return strings.Join(lines, "\n")
}

func normal(s string) string {
	s = keepaliveRe.ReplaceAllString(s, "")
	s = srvIDRe.ReplaceAllString(s, "srv-N")
	s = emIDRe.ReplaceAllString(s, "em-X-N-")
	s = ranRe.ReplaceAllString(s, "in Ns.")
	s = convRe.ReplaceAllString(s, "conv-X")
	s = dateRe.ReplaceAllString(s, "DATE")
	s = nonceRe.ReplaceAllString(s, `nonce$1":$2"N`)
	s = corpusRe.ReplaceAllString(s, `\nCORPUS\n`)
	s = reixRe.ReplaceAllString(s, "re-indexed in N ms")
	s = gufiMsRe.ReplaceAllString(s, `"ms":0`)
	s = ixGoRe.ReplaceAllString(s, "/ix/")
	s = rowsMsRe.ReplaceAllString(s, "rows in N ms")
	s = cutoffRe.ReplaceAllString(s, "mtime > N")
	s = substrRe.ReplaceAllString(s, "substr(rpath(sname, sroll), N)")
	// Last: the order of a trace compares the normalized commands.
	return sortGufi(refRe.ReplaceAllString(s, "(ref R)"))
}

// fakeMCPServer is an attached MCP server with two tools.
func fakeMCPServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     any             `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &req)
	var result any
	switch req.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "s1")
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": []any{
			map[string]any{"name": "find.deals", "description": "Find deals by text", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}}},
			map[string]any{"name": "fail"},
		}}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		json.Unmarshal(req.Params, &p)
		if p.Name == "fail" {
			out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"message": "the CRM is down"}})
			w.Write(out)
			return
		}
		result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "2 deals for " + string(p.Arguments)}}}
	}
	out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	w.Write(out)
}
