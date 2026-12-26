package chat

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A 1x1 PNG.
var onePNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")

// viewerBed is eightFolders' Studio with its routes, and in the library
// "papers" a file of each kind the viewer shows.
type viewerBed struct {
	m    *Module
	mux  *http.ServeMux
	root map[string]string // each library's folder of files, by id
}

func newViewerBed(t *testing.T) *viewerBed {
	t.Helper()
	env, _ := eightFolders(t, "")
	cfg, _ := config.Load(func(k string) string { return env[k] })
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	b := &viewerBed{m: Default, mux: mux, root: map[string]string{}}
	for _, id := range eightIDs {
		b.root[id] = filepath.Join(filepath.Dir(env["KB_ROOT"]), "src", id)
	}
	b.root["kb"] = env["KB_ROOT"]
	put := func(id, rel string, data []byte) {
		p := filepath.Join(b.root[id], rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, data, 0o644)
	}
	put("papers", "specs/plot.png", onePNG)
	put("papers", "specs/pump.pdf", []byte("%PDF-1.4\n"))
	put("papers", "specs/pump notes.docx", []byte("PK\x03\x04"))
	put("papers", "specs/part.stl", []byte("solid x\nendsolid x\n"))
	put("papers", "specs/readme.md", []byte("# readme\n"))
	// The same path in two libraries.
	put("papers", "shared/report.pdf", []byte("%PDF-1.4\n"))
	put("kb", "shared/report.pdf", []byte("%PDF-1.4\n"))
	return b
}

func (b *viewerBed) show(t *testing.T, args string, scope []string) *Outcome {
	t.Helper()
	o, ok := b.m.executeInGo(httptest.NewRequest("POST", "/api/chat/stream", nil), "show_in_viewer", args, ToolCtx{Library: scope})
	if !ok || o == nil {
		t.Fatalf("show_in_viewer %s did not run", args)
	}
	return o
}

func (b *viewerBed) get(target string) int {
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
	return w.Code
}

var (
	embedAddr = regexp.MustCompile(`!\[[^\]]*\]\(([^)]+)\)`)
	linkAddr  = regexp.MustCompile(`\]\((#open=file:[^)]+)\)`)
)

// TestShowInViewerFindsTheFilesLibrary: a file in an added local library
// is shown from that library, whether the call names it or not, and every
// address the tool gives names it. Before, the tool looked in the main
// library only and its addresses named none: the picture's address
// answered 404, which the chat drew as "This file is no longer in the
// library."
func TestShowInViewerFindsTheFilesLibrary(t *testing.T) {
	b := newViewerBed(t)
	for _, c := range []struct {
		target, embed, param string
	}{
		{"specs/plot.png", "/api/kb/raw?path=specs%2Fplot.png&library=papers", "library"},
		{"specs/pump.pdf", "/api/kb/pdf-page?path=specs%2Fpump.pdf&page=1&library=papers", "library"},
		{"specs/pump notes.docx", "/api/kb/pdf-page?path=specs%2Fpump%20notes.docx&page=1&library=papers", "library"},
		{"specs/part.stl", "/?embed=model&path=specs%2Fpart.stl&lib=papers", "lib"},
		{"specs/readme.md", "", ""},
	} {
		for _, call := range []struct {
			args  string
			scope []string
		}{
			{`{"kind":"file","target":"` + c.target + `"}`, nil},                    // every library
			{`{"kind":"file","target":"` + c.target + `"}`, []string{"papers"}},     // the chat's one library
			{`{"kind":"file","target":"` + c.target + `","library":"papers"}`, nil}, // named
			{`{"kind":"file","target":"` + c.target + `","library":"Papers"}`, []string{"kb", "papers"}},
		} {
			o := b.show(t, call.args, call.scope)
			link := linkAddr.FindStringSubmatch(o.Result)
			if link == nil || !strings.HasSuffix(link[1], "&lib=papers") {
				t.Errorf("%s %v: link %q", call.args, call.scope, o.Result)
				continue
			}
			if c.embed == "" {
				continue
			}
			e := embedAddr.FindStringSubmatch(o.Result)
			if e == nil || e[1] != c.embed {
				t.Errorf("%s %v: embed %q, want %s", call.args, call.scope, o.Result, c.embed)
				continue
			}
			if len(o.Files) != 1 || o.Files[0].Path != c.target || o.Files[0].Library == nil || *o.Files[0].Library != "papers" {
				t.Errorf("%s: files %+v", call.args, o.Files)
			}
		}
	}
	// The addresses open the file: the image as it is, the model's file
	// through the same route its viewer reads.
	if code := b.get("/api/kb/raw?path=specs%2Fplot.png&library=papers"); code != 200 {
		t.Errorf("image route %d", code)
	}
	if code := b.get("/api/kb/raw?path=specs%2Fpart.stl&library=papers"); code != 200 {
		t.Errorf("model's file %d", code)
	}
	// A file in the main library keeps the addresses it had.
	os.WriteFile(filepath.Join(b.root["kb"], "plot.png"), onePNG, 0o644)
	if o := b.show(t, `{"kind":"file","target":"plot.png"}`, nil); !strings.Contains(o.Result, "](/api/kb/raw?path=plot.png)\n[Open plot.png in the Library](#open=file:plot.png)") || o.Files != nil {
		t.Errorf("main library: %q %+v", o.Result, o.Files)
	}
}

// TestShowInViewerSamePathInTwoLibraries: where two of the chat's
// libraries have the path, the tool says which and shows nothing until
// the call names one.
func TestShowInViewerSamePathInTwoLibraries(t *testing.T) {
	b := newViewerBed(t)
	o := b.show(t, `{"kind":"file","target":"shared/report.pdf"}`, nil)
	if strings.Contains(o.Result, "](") || !strings.Contains(o.Result, "more than one") || !strings.Contains(o.Result, "(library kb)") || !strings.Contains(o.Result, "(library papers)") {
		t.Errorf("two libraries: %q", o.Result)
	}
	if o := b.show(t, `{"kind":"file","target":"shared/report.pdf"}`, []string{"kb", "papers", "notes"}); !strings.Contains(o.Result, "more than one") {
		t.Errorf("two in the scope: %q", o.Result)
	}
	if o := b.show(t, `{"kind":"file","target":"shared/report.pdf","library":"papers"}`, nil); !strings.Contains(o.Result, "&page=1&library=papers)") {
		t.Errorf("named papers: %q", o.Result)
	}
	if o := b.show(t, `{"kind":"file","target":"shared/report.pdf","library":"kb"}`, nil); !strings.Contains(o.Result, "(/api/kb/pdf-page?path=shared%2Freport.pdf&page=1)") {
		t.Errorf("named main: %q", o.Result)
	}
	// Only one of them in the chat's scope: that one.
	if o := b.show(t, `{"kind":"file","target":"shared/report.pdf"}`, []string{"papers", "notes"}); !strings.Contains(o.Result, "&library=papers)") {
		t.Errorf("one in the scope: %q", o.Result)
	}
}

// TestShowInViewerKeepsTheScope: a file only in a library the chat does
// not search is not shown, and that library is not named. Before, the
// tool gave its address for the main library whatever the chat searched.
func TestShowInViewerKeepsTheScope(t *testing.T) {
	b := newViewerBed(t)
	scope := []string{"desktop", "notes"}
	o := b.show(t, `{"kind":"file","target":"specs/plot.png"}`, scope)
	if strings.Contains(o.Result, "](") || !strings.HasPrefix(o.Result, "Not found in this chat's libraries (Desktop, Notes): specs/plot.png") || strings.Contains(o.Result, "Papers") || strings.Contains(o.Result, "papers") {
		t.Errorf("unnamed, outside: %q", o.Result)
	}
	if o := b.show(t, `{"kind":"file","target":"specs/plot.png","library":"papers"}`, scope); !o.Failed || !strings.HasPrefix(o.Result, "Not searched: papers is outside this chat's scope") {
		t.Errorf("named, outside: %q", o.Result)
	}
	if o := b.show(t, `{"kind":"file","target":"specs/plot.png","library":"desktop"}`, scope); strings.Contains(o.Result, "](") || o.Result != "Not found in Desktop: specs/plot.png" {
		t.Errorf("named, not there: %q", o.Result)
	}
}

// TestShowInViewerOtherPeoplesLibraries: another person's own library is
// not one this viewer may read: it is not looked in, and naming it finds
// nothing. Before, the call's library was not read at all.
func TestShowInViewerOtherPeoplesLibraries(t *testing.T) {
	b := newViewerBed(t)
	ix := b.m.A.Cfg.IndexBase
	bob := filepath.Join(ix, "users", ownerHashForTest("bob"))
	os.MkdirAll(bob, 0o755)
	os.WriteFile(filepath.Join(bob, "owner"), []byte("bob"), 0o644)
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "secret.png"), onePNG, 0o644)
	def, _ := json.Marshal([]any{map[string]any{"id": "u-bobs", "label": "Bob's files", "site": "bobhost", "resource": "bobhost", "sourceDir": src, "sourceRoot": src,
		"indexRoot": filepath.Join(src, "idx"), "state": "ready", "run": nil, "error": nil, "builtAt": nil, "directories": 1, "files": 1, "scheduler": nil}})
	os.WriteFile(filepath.Join(bob, "libraries.json"), def, 0o644)
	if o := b.show(t, `{"kind":"file","target":"secret.png","library":"u-bobs"}`, nil); strings.Contains(o.Result, "](") || !strings.Contains(o.Result, "no library named u-bobs") {
		t.Errorf("named: %q", o.Result)
	}
	if o := b.show(t, `{"kind":"file","target":"secret.png"}`, nil); strings.Contains(o.Result, "](") || strings.Contains(o.Result, "Bob") || !strings.HasPrefix(o.Result, "Not found in this chat's libraries") {
		t.Errorf("unnamed: %q", o.Result)
	}
}

// TestShowInViewerOnAnotherHost: the person's own library on one of their
// systems (the pw ssh stand-in, with a GUFI index there) is looked in as
// any other, and a host that cannot be reached is said to be that, not
// that the file is gone.
func TestShowInViewerOnAnotherHost(t *testing.T) {
	show := hostBed(t, nil, [][3]string{{"u-vegaproj", "Vega project", "vega"}, {"u-downproj", "Down project", "downhost"}})
	if got := show(`{"kind":"file","target":"plots/flow.png"}`); !strings.Contains(got, "(/api/kb/raw?path=plots%2Fflow.png&library=u-vegaproj)") || !strings.Contains(got, "(#open=file:plots%2Fflow.png&lib=u-vegaproj)") {
		t.Errorf("unnamed: %q", got)
	}
	if got := show(`{"kind":"file","target":"plots/flow.pdf","library":"Vega project"}`); !strings.Contains(got, "&page=1&library=u-vegaproj)") {
		t.Errorf("named by its label: %q", got)
	}
	if got := show(`{"kind":"file","target":"plots/gone.png","library":"u-vegaproj"}`); got != "Not found in Vega project: plots/gone.png" {
		t.Errorf("not there: %q", got)
	}
	// A host that does not answer: the file cannot be checked there, which
	// is not the same as gone. Where another library has the path, that one
	// is shown; where none does, the answer names the host that was down.
	got := show(`{"kind":"file","target":"plots/flow.png","library":"u-downproj"}`)
	if strings.Contains(got, "](") || !strings.HasPrefix(got, "Could not check plots/flow.png in Down project: ") || strings.Contains(got, "Not found") {
		t.Errorf("host down, named: %q", got)
	}
	if got := show(`{"kind":"file","target":"plots/flow.png"}`); !strings.Contains(got, "&library=u-vegaproj)") {
		t.Errorf("host down, found on the other: %q", got)
	}
	got = show(`{"kind":"file","target":"plots/gone.png"}`)
	if strings.Contains(got, "](") || !strings.Contains(got, "Could not be checked: Down project (") {
		t.Errorf("host down, unnamed: %q", got)
	}
}

// hostBed is a person's libraries on other systems through the pw ssh
// stand-in, with a GUFI index there of plots/flow.png and plots/flow.pdf:
// downhost refuses at once and hanghost never answers; a library with no
// host is a bucket library with that index as its listing. mainFiles are
// written into the main library. It returns show_in_viewer.
func hostBed(t *testing.T, mainFiles []string, libs [][3]string) func(args string) string {
	t.Helper()
	bin := corpusGufiBin(t)
	host := t.TempDir()
	src := filepath.Join(host, "proj")
	os.MkdirAll(filepath.Join(src, "plots"), 0o755)
	os.WriteFile(filepath.Join(src, "plots", "flow.png"), []byte("a picture"), 0o644) // text: the index takes it as a SQL argument
	os.WriteFile(filepath.Join(src, "plots", "flow.pdf"), []byte("%PDF-1.4\n"), 0o644)
	index := indexTree(t, bin, src, filepath.Join(host, "idx"))
	cli := filepath.Join(host, "pw")
	os.WriteFile(cli, []byte(strings.Replace(fakePwSSH, "  shift\n  HOME=", "  [ \"$1\" = downhost ] && { echo 'ssh: connect to host downhost: Connection refused' >&2; exit 255; }\n  [ \"$1\" = hanghost ] && exec sleep 30\n  shift\n  HOME=", 1)), 0o755)
	t.Setenv("PW_CLI", cli)
	t.Setenv("FAKE_REMOTE_HOME", host)
	// A home and key of its own: never the pw sign-in or key of the account
	// the test runs in.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PW_API_KEY", "k-stand")
	t.Setenv("OPENAI_API_KEY", "")
	dir := t.TempDir()
	kb, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	os.MkdirAll(kb, 0o755)
	for _, f := range mainFiles {
		os.MkdirAll(filepath.Dir(filepath.Join(kb, f)), 0o755)
		os.WriteFile(filepath.Join(kb, f), []byte("a picture"), 0o644)
	}
	own := filepath.Join(ix, "users", ownerHashForTest("single"))
	os.MkdirAll(own, 0o755)
	os.WriteFile(filepath.Join(own, "owner"), []byte("single"), 0o644)
	var def, buckets []any
	for _, l := range libs {
		if l[2] == "" { // a bucket library: its listing indexed here, no files here
			buckets = append(buckets, map[string]any{"id": l[0], "label": l[1], "indexRoot": index, "gufiBin": bin, "state": "ready", "run": nil, "error": nil,
				"builtAt": "2026-11-01T10:00:00.000Z", "directories": 2, "files": 2, "bucket": map[string]any{"location": "pw://me/nowhere", "path": ""}})
			continue
		}
		def = append(def, map[string]any{"id": l[0], "label": l[1], "site": l[2], "resource": l[2], "sourceDir": src, "sourceRoot": src,
			"indexRoot": index, "gufiBin": bin, "state": "ready", "run": nil, "error": nil, "builtAt": "2026-11-01T10:00:00.000Z", "directories": 2, "files": 2, "scheduler": nil, "fullText": true})
	}
	raw, _ := json.Marshal(def)
	os.WriteFile(filepath.Join(own, "libraries.json"), raw, 0o644)
	if buckets != nil {
		raw, _ = json.Marshal(buckets)
		os.WriteFile(filepath.Join(ix, "libraries.json"), raw, 0o644)
	}
	env := map[string]string{"INDEX_BASE": ix, "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "GUFI_BIN": bin, "STUDIO_NODE": "off",
		"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "PW_API_KEY": "k-stand"}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	// The library registry probes a tree in the background and writes
	// what it found in INDEX_BASE (library-caps.json): it is closed before
	// the folders go, as the server's stop closes it (libapi's builds.stop,
	// which this bed does not register).
	t.Cleanup(func() {
		if !search.Of(a).Reg.Close(10 * time.Second) {
			t.Error("the library registry's background work was still running 10 s after its close")
		}
	})
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	return func(args string) string {
		o, ok := m.executeInGo(r, "show_in_viewer", args, ToolCtx{})
		if !ok || o == nil {
			t.Fatalf("%s did not run", args)
		}
		return o.Result
	}
}

// TestShowInViewerDoesNotWaitForASlowLibrary: a file the main library has
// is shown soon even when another library's host never answers, and that
// library is neither said to have it nor said to be down. Where no library
// has it, the wait is the full one and the silent library is named.
func TestShowInViewerDoesNotWaitForASlowLibrary(t *testing.T) {
	defer func(s, c time.Duration) { settleWait, checkWait = s, c }(settleWait, checkWait)
	settleWait, checkWait = 300*time.Millisecond, 2*time.Second
	show := hostBed(t, []string{"plots/flow.png"}, [][3]string{{"u-hangproj", "Hang project", "hanghost"}})
	start := time.Now()
	got := show(`{"kind":"file","target":"plots/flow.png"}`)
	if took := time.Since(start); took > settleWait+time.Second {
		t.Errorf("waited %v for a library that never answers", took)
	}
	if !strings.Contains(got, "(/api/kb/raw?path=plots%2Fflow.png)") || strings.Contains(got, "more than one") || strings.Contains(got, "Hang project") || strings.Contains(got, "Could not") {
		t.Errorf("shown from the main library: %q", got)
	}
	start = time.Now()
	got = show(`{"kind":"file","target":"plots/gone.png"}`)
	if took := time.Since(start); took < checkWait-200*time.Millisecond {
		t.Errorf("gave up after %v, before the full wait", took)
	}
	if strings.Contains(got, "](") || !strings.Contains(got, "Not found in this chat's libraries") || !strings.Contains(got, "Could not be checked: Hang project (") {
		t.Errorf("nothing found, one library silent: %q", got)
	}
}

// TestShowInViewerReadsABucketsListing: whether a bucket library has a
// file is read from its listing in the index here, not by reading the
// object (this bucket cannot be read at all).
func TestShowInViewerReadsABucketsListing(t *testing.T) {
	show := hostBed(t, nil, [][3]string{{"u-scans", "Scans", ""}})
	if got := show(`{"kind":"file","target":"plots/flow.png"}`); !strings.Contains(got, "(/api/kb/raw?path=plots%2Fflow.png&library=u-scans)") {
		t.Errorf("in the listing: %q", got)
	}
	if got := show(`{"kind":"file","target":"plots/gone.png","library":"u-scans"}`); got != "Not found in Scans: plots/gone.png" {
		t.Errorf("not in the listing: %q", got)
	}
	if got := show(`{"kind":"file","target":"nofolder/gone.png"}`); strings.Contains(got, "Could not") || !strings.Contains(got, "Not found") {
		t.Errorf("a folder not in the listing: %q", got)
	}
}

// TestWhichLibrariesHaveAPath is the route a picture in a reply asks when
// its address names no library: the viewer's libraries that have the
// path, among those named.
func TestWhichLibrariesHaveAPath(t *testing.T) {
	b := newViewerBed(t)
	which := func(q string) (int, map[string]any) {
		w := httptest.NewRecorder()
		b.mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/kb/which?"+q, nil))
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	ids := func(out map[string]any) string {
		var s []string
		for _, l := range out["libraries"].([]any) {
			s = append(s, l.(map[string]any)["id"].(string))
		}
		return strings.Join(s, ",")
	}
	for q, want := range map[string]string{
		"path=specs/plot.png":                         "papers",
		"path=specs%2Fplot.png&library=desktop,notes": "",
		"path=specs/plot.png&library=papers,notes":    "papers",
		"path=shared/report.pdf":                      "kb,papers",
		"path=shared/report.pdf&library=papers":       "papers",
		"path=gone.png":                               "",
	} {
		code, out := which(q)
		if code != 200 || ids(out) != want {
			t.Errorf("%s: %d %v, want %q", q, code, out, want)
		}
	}
	for _, q := range []string{"path=", "path=../x", "path=a/../../x"} {
		if code, _ := which(q); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
}

func TestHitsSummary(t *testing.T) {
	for _, c := range []struct {
		hits, with, searched int
		want                 string
	}{
		{0, 0, 10, "0 hits, 10 libraries searched"},
		{10, 3, 10, "10 hits in 3 of 10 libraries searched"},
		{10, 10, 10, "10 hits, 10 libraries searched"},
		{1, 1, 1, "1 hit, 1 library searched"},
		{4, 1, 1, "4 hits, 1 library searched"},
	} {
		if got := hitsSummary(c.hits, c.with, c.searched); got != c.want {
			t.Errorf("%v: %q", c, got)
		}
	}
}

// TestOpenSuggestionNamesTheLibrary: "Open <path> and summarize it" for a
// file a search found in a library other than the main one names that
// library, so the file it opens is the one cited, also where another
// library has the same path. Before, it named the path alone.
func TestOpenSuggestionNamesTheLibrary(t *testing.T) {
	suggest := func(answer string, label func(string) string) []string {
		c := &conversations.Conversation{Messages: []conversations.Message{
			{ID: "u1", Role: "user"},
			{ID: "a1", Role: "assistant", Content: &answer, Parts: []conversations.Part{wrote("search_kb", `{"query":"pump"}`, "[library papers] specs/pump.pdf")}},
		}}
		b, _ := json.Marshal(SuggestNext(c, label))
		var v struct{ Suggestions []struct{ Text string } }
		json.Unmarshal(b, &v)
		var out []string
		for _, s := range v.Suggestions {
			out = append(out, s.Text)
		}
		return out
	}
	label := func(id string) string { return map[string]string{"papers": "Papers"}[id] }
	if got := suggest("See [specs/pump.pdf](#open=file:specs/pump.pdf&lib=papers).", label); len(got) == 0 || got[0] != "Open specs/pump.pdf in Papers and summarize it" {
		t.Errorf("another library: %q", got)
	}
	if got := suggest("See [specs/pump.pdf](#open=file:specs/pump.pdf&q=pump&lib=papers).", nil); len(got) == 0 || got[0] != "Open specs/pump.pdf in papers and summarize it" {
		t.Errorf("no labels: %q", got)
	}
	if got := suggest("See [specs/pump.pdf](#open=file:specs/pump.pdf).", label); len(got) == 0 || got[0] != "Open specs/pump.pdf and summarize it" {
		t.Errorf("main library: %q", got)
	}
}

// TestPikoShowsAFileOfAnyLibrary: piko calls the Studio's show_in_viewer
// through the chat's own MCP server, in the chat's libraries, and gets the
// same addresses, its library in each.
func TestPikoShowsAFileOfAnyLibrary(t *testing.T) {
	env, _ := eightFolders(t, "")
	src := filepath.Join(filepath.Dir(env["KB_ROOT"]), "src", "papers", "specs")
	os.MkdirAll(src, 0o755)
	os.WriteFile(filepath.Join(src, "pump.pdf"), []byte("%PDF-1.4\n"), 0o644)
	m, base := pwModule(t, &fakePW{}, env)
	m.Tools = goTools{m}
	c := m.Conv.Create(nil, "")
	tok, err := m.issueChatToken(nil, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	call := func(library []string, args string) string {
		m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Site: "local", Session: "s1", Library: library})
		req, _ := http.NewRequest(http.MethodPost, base+"/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"show_in_viewer","arguments":`+args+`}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		json.NewDecoder(res.Body).Decode(&out)
		b, _ := json.Marshal(out)
		return string(b)
	}
	if got := call([]string{"all"}, `{"kind":"file","target":"specs/pump.pdf"}`); !strings.Contains(got, `/api/kb/pdf-page?path=specs%2Fpump.pdf\u0026page=1\u0026library=papers`) || !strings.Contains(got, `#open=file:specs%2Fpump.pdf\u0026lib=papers`) {
		t.Errorf("every library: %s", got)
	}
	if got := call([]string{"desktop", "notes"}, `{"kind":"file","target":"specs/pump.pdf"}`); strings.Contains(got, "pdf-page") || strings.Contains(got, "apers") {
		t.Errorf("outside the chat's libraries: %s", got)
	}
}
