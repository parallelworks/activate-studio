package chat

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// updateSettingOff writes testdata/settingoff.golden from this code: run it
// on the code before a change to the chat's routes, and the test then holds
// the change to it.
var updateSettingOff = flag.Bool("update-setting-off", false, "write testdata/settingoff.golden")

var modelEvents = regexp.MustCompile(`event: model\ndata: [^\n]*\n\n`)

// TestWithTheSettingOffAChatIsAsBefore: with the shared library's folder
// permissions off, a chat in all libraries, one in the main library alone,
// one naming it, one naming another library and a piko chat's tool calls
// send the model, the page and the session what they sent before, byte for
// byte once the run's own folder, times and ids are taken out: the prompt,
// the tools offered, each tool's result, and the stream.
func TestWithTheSettingOffAChatIsAsBefore(t *testing.T) {
	dir := t.TempDir()
	gw := &fakeGateway{}
	gs := httptest.NewServer(gw)
	t.Cleanup(gs.Close)
	kb := filepath.Join(dir, "kb")
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	// "budgets" is in one file of each library: with no GUFI, search_kb
	// reads with grep, which gives several files in the folder's own order,
	// and that differs from one file system to another.
	write(filepath.Join(kb, "notes.md"), "# Budgets\nbudgets of the team\n")
	write(filepath.Join(kb, "shut", "hidden.md"), "plans kept apart\n")
	write(filepath.Join(kb, conventionsFile), "Conventions: say it plainly.\n")
	src := filepath.Join(dir, "src", "desktop")
	write(filepath.Join(src, "mine.md"), "# Mine\nbudgets of my own\n")
	ix := filepath.Join(dir, "idx", "desktop")
	write(filepath.Join(ix, "db.db"), "")
	defs, _ := json.Marshal([]map[string]any{{"id": "desktop", "label": "Desktop", "indexRoot": ix, "sourceRoot": src}})
	env := map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/keys", "PW_USER": "boss", "HOME": dir, "INDEX_BASE": filepath.Join(dir, "ix"),
		"KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "GUFI_BIN": filepath.Join(dir, "no-gufi"), "PW_CLI": filepath.Join(dir, "no-pw"),
		"STUDIO_LIBRARIES": string(defs), "STUDIO_NODE": "off", "PW_API_KEY": "k", "AI_ENABLED": "1"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	m.setAccess(&Access{GatewayBase: gs.URL + "/v1", DeploymentKey: "k"})
	base := gs.URL + "/v1"
	if err := m.Keys.Set("ada", "sk-adas-endpoint", &base, nil); err != nil {
		t.Fatal(err)
	}
	prevR, prevS := kbpkg.LibraryResolver, kbpkg.SpaceFiles
	kbpkg.LibraryResolver, kbpkg.SpaceFiles = nil, nil
	t.Cleanup(func() { kbpkg.LibraryResolver, kbpkg.SpaceFiles = prevR, prevS })
	ada := &auth.User{ID: "ada", Username: "ada"}
	post := func(path string, body any, hdr map[string]string) string {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", path, strings.NewReader(string(raw)))
		r.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, auth.WithUser(r, ada))
		return w.Body.String()
	}
	ways := [][2]string{
		{"search_kb", `{"query":"budgets"}`},
		{"search_kb", `{"query":"budgets","library":"kb"}`},
		{"search_kb", `{"query":"budgets","library":"all"}`},
		{"read_kb_file", `{"path":"notes.md"}`},
		{"read_kb_file", `{"path":"notes.md","library":"kb"}`},
		{"read_kb_file", `{"path":"mine.md","library":"desktop"}`},
		{"list_kb_dir", `{"path":""}`},
		{"list_kb_dir", `{"path":"shut","library":"kb"}`},
		{"get_labels", `{}`},
	}
	var list []any
	for i, c := range ways {
		list = append(list, map[string]any{"index": i, "id": "c" + string(rune('a'+i)), "type": "function", "function": map[string]any{"name": c[0], "arguments": c[1]}})
	}
	turn := reply{frames: []any{delta(map[string]any{"tool_calls": list}), finish("tool_calls")}}
	var out strings.Builder
	for _, sc := range []struct {
		name string
		more map[string]any
	}{
		{"all libraries", map[string]any{"library": "all"}},
		{"no library named", nil},
		{"the main library named", map[string]any{"library": "kb"}},
		{"another library", map[string]any{"library": "desktop"}},
		{"several", map[string]any{"library": []any{"kb", "desktop"}}},
	} {
		title := "a chat"
		conv := m.Conv.Create(&title, "ada").ID
		gw.load([]reply{turn, text("Done.")})
		body := map[string]any{"conversationId": conv, "userMessageId": "u-1", "model": "test-model", "engine": "studio",
			"messages": []any{map[string]any{"role": "user", "content": "What do our notes say about budgets?"}}}
		for k, v := range sc.more {
			body[k] = v
		}
		// Less what the page is told of the model (modelwait.go), which
		// came after this was recorded and is the same with the setting on.
		sse := modelEvents.ReplaceAllString(post("/api/chat/stream", body, nil), "")
		out.WriteString("== " + sc.name + "\n-- stream\n" + sse + "\n")
		gw.mu.Lock()
		for i, q := range gw.requests {
			out.WriteString("-- model call " + string(rune('1'+i)) + "\n" + string(q) + "\n")
		}
		gw.mu.Unlock()
	}
	// A piko chat's session calls the tools through /api/mcp.
	for _, lib := range [][]string{nil, {"all"}, {"desktop"}} {
		title := "a piko chat"
		conv := m.Conv.Create(&title, "ada").ID
		m.Conv.SetPWCode(conv, &conversations.PWCodeLink{Site: "local", Session: "s-1", CreatedAt: m.Conv.Now(), Library: lib})
		tok, _ := m.issueChatToken(ada, conv)
		hdr := map[string]string{"Authorization": "Bearer " + tok}
		out.WriteString("== piko, scope " + strings.Join(lib, ",") + "\n-- tools/list\n" + post("/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, hdr) + "\n")
		for _, c := range ways {
			var args map[string]any
			json.Unmarshal([]byte(c[1]), &args)
			out.WriteString("-- " + c[0] + " " + c[1] + "\n" + post("/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": c[0], "arguments": args}}, hdr) + "\n")
		}
	}
	whole := settingOffNorm(out.String(), dir)
	got := settingOffSums(whole)
	golden := filepath.Join("testdata", "settingoff.golden")
	if *updateSettingOff {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		kept := filepath.Join(os.TempDir(), "settingoff-got.txt")
		os.WriteFile(kept, []byte(whole), 0o644)
		g, w := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		for i := 0; i < len(g) || i < len(w); i++ {
			var gl, wl string
			if i < len(g) {
				gl = g[i]
			}
			if i < len(w) {
				wl = w[i]
			}
			if gl != wl {
				t.Fatalf("differs from before (the whole run is in %s):\n got: %s\nwant: %s", kept, gl, wl)
			}
		}
	}
}

// settingOffSums is each section of a run, by its heading, with the
// sha256 and length of what it holds: the golden file says that much.
func settingOffSums(s string) string {
	var out strings.Builder
	head, body := "", strings.Builder{}
	flush := func() {
		if head != "" {
			sum := sha256.Sum256([]byte(body.String()))
			fmt.Fprintf(&out, "%s %x %d\n", head, sum, body.Len())
		}
		body.Reset()
	}
	scope := ""
	for _, line := range strings.SplitAfter(s, "\n") {
		switch {
		case strings.HasPrefix(line, "== "):
			flush()
			scope, head = strings.TrimSpace(line), ""
		case strings.HasPrefix(line, "-- "):
			flush()
			head = scope + " " + strings.TrimSpace(line)
		default:
			body.WriteString(line)
		}
	}
	flush()
	return out.String()
}

var (
	offUUID  = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	offDate  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}(T[0-9:.]+Z)?`)
	offMs    = regexp.MustCompile(`("(ms|durationMs|elapsedMs|reasoningDuration|tokens|ts|at|startedAt|time)":)\d+(\.\d+)?`)
	offSrv   = regexp.MustCompile(`srv-\d+|em-[0-9a-z]{8}-\d+-|seed-\d+`)
	offNonce = regexp.MustCompile(`nonce(\\?)":(\\?)"[0-9a-z]{8}`)
	offRan   = regexp.MustCompile(`in \d+(\.\d+)?\s?(ms|s)\b`)
	// A turn under a second says no time (tookWords): read as one that does.
	offQuick = regexp.MustCompile(`(Ran \d+ tool calls?)\."`)
	offAddr  = regexp.MustCompile(`127\.0\.0\.1:\d+`)
)

// settingOffNorm takes the run's own folder, times and ids out of s.
func settingOffNorm(s, dir string) string {
	s = strings.ReplaceAll(s, dir, "DIR")
	s = offUUID.ReplaceAllString(s, "UUID")
	s = offDate.ReplaceAllString(s, "DATE")
	s = offMs.ReplaceAllString(s, "${1}N")
	s = offSrv.ReplaceAllString(s, "ID")
	s = offNonce.ReplaceAllString(s, "nonce")
	s = offRan.ReplaceAllString(s, "in T")
	s = offQuick.ReplaceAllString(s, `${1} in T."`)
	s = offAddr.ReplaceAllString(s, "ADDR")
	return strings.ReplaceAll(s, ": keepalive\n\n", "")
}
