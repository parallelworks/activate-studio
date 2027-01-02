package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
)

// This file builds on the Studio as it was before the shared library could
// follow its folders' permissions, so its answers are recorded there, at
// the commit in testdata/ids-as-main/BASE, by one command:
//
//	sh scripts/record-ids-as-main.sh
//
// STUDIO_IDS_AS_MAIN=dump writes every answer to answers-full.txt beside
// it, to compare two trees line by line. Run it in a network of its own
// (unshare -n): the Studio before the setting has nothing that keeps a
// test from reaching a platform.

// idsAsMain are ways of writing a library's id: the two libraries', and
// spellings the Studio before the setting took for no library.
var idsAsMain = []string{"kb", "other", "KB", "Kb", "OTHER", " kb", "kb ", " other", "\u00a0kb", "\ufeffkb", "\u200bkb", "kb\u200b", "other\u200b",
	"\u200b", "\u200b\u200b", "k\u200bb", "kb\x00", "\x00", "kb/", "kb.", "kb,other", "all", "ALL", " all", "nosuch", ""}

// idsAsMainTimed are routes whose answers hold what background work has
// done by then (an index build, a map being made, the history's snapshots,
// which folder of a parallel walk answers first): for them the status and
// the error sentence are compared, which still tells an id taken from one
// refused.
var idsAsMainTimed = map[string]bool{"POST /api/index/build": true, "POST /api/reindex": true, "GET /api/kb/semantic-map": true, "POST /api/index/location": true,
	"POST /api/kb/semantic-map/refresh": true, "POST /api/libraries/{id}/semantic-map/refresh": true, "GET /api/libraries/{id}/semantic-map": true,
	"POST /api/kb/history/prune": true, "GET /api/search": true, "POST /api/index/sweep": true}

// idsAsMainStarted are routes that answer with a job they have just
// started, as it is when the answer is written: by then the worker may
// have taken it up (running, with a phase begun) or not. What moves with
// time is left out of the job (idsAsMainStill); the rest of the answer,
// its refusals and its code are compared.
var idsAsMainStarted = map[string]bool{"POST /api/index/job": true, "POST /api/kb/delete": true, "POST /api/kb/rename": true}

// idsAsMainMoving are what a job has that changes as it runs.
var idsAsMainMoving = []string{"state", "runningAt", "finishedAt", "ms", "phases", "phase", "progress", "done", "total", "current", "result", "error",
	"warnings", "warningCount", "unreadCount", "searchableAt"}

// idsAsMainStill is the answer with what moves with time left out of each
// job in it (an object with an id, a kind, a state and a start); the
// answer as it is where it has none.
func idsAsMainStill(body []byte) string {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return string(body)
	}
	found := false
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			_, id := x["id"]
			_, kind := x["kind"]
			_, state := x["state"]
			_, start := x["startedAt"]
			if id && kind && state && start {
				found = true
				for _, k := range idsAsMainMoving {
					delete(x, k)
				}
			}
			for _, y := range x {
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	walk(v)
	if !found {
		return string(body)
	}
	out, _ := json.Marshal(v)
	return string(out)
}

// idsAsMainWrites is the counts of changes in the index's status, which the
// Studio at BASE did not give; they count every change since the program
// started, so they are left out.
var idsAsMainWrites = regexp.MustCompile(`,"writes":\{[^}]*\}`)

// idsAsMainSince are answers changed on purpose after BASE: the recording,
// which runs at BASE, writes each route's answer there with the old words
// replaced by the new, so the route is compared with what it says now and
// the rest of its answer stays BASE's. Only the recording replaces them: a
// route that says the old words now answers otherwise than recorded.
var idsAsMainSince = []struct {
	signin   bool
	routes   []string
	was, now string
}{
	// With no sign-in, piko's refusal says what is wrong with piko on this
	// computer, where it asked for a sign-in before: pw is not there (the
	// test's PW_CLI names a file that does not exist, so no pw on the
	// computer that runs it is found).
	{false, []string{"GET /api/chat/pwcode/start/library", "POST /api/chat/pwcode/continue"},
		"piko needs ACTIVATE: sign the pw CLI in, or add your ACTIVATE API key under Settings, Accounts.", "piko is not installed on this computer."},
}

// idsAsMainChanged is b, route's answer, as recorded: with the words
// idsAsMainSince changed since BASE replaced.
func idsAsMainChanged(signin bool, route, b string) string {
	for _, c := range idsAsMainSince {
		if c.signin != signin {
			continue
		}
		for _, r := range c.routes {
			if r == route {
				b = strings.ReplaceAll(b, c.was, c.now)
			}
		}
	}
	return b
}

// idsAsMainOwn are routes that read the main library whatever id they were
// given at BASE, and read the library named since: asked here only for the
// main library. TestKbDagOfAnotherLibrary (internal/workflows) asks for the
// others.
var idsAsMainOwn = map[string]bool{"GET /api/kb/dag": true}

var idsAsMainRef = regexp.MustCompile(`\(ref [a-z0-9]+\)`)

// idsAsMainGap is an index's absence as a query says it, in its error, its
// list of libraries that failed or the reason one was left out: "index
// not found" or "not indexed yet", by whether a move an earlier route
// started has been recorded yet (as on the Studio before the setting).
var idsAsMainGap = regexp.MustCompile(`(cannot be queried: |"error":"|"reason":")(?:index not found|not indexed yet)`)

var idsAsMainNorm = []*regexp.Regexp{regexp.MustCompile(`\d{4}-\d\d-\d\d[T ][0-9:.]+Z?`), regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F-]{22}`),
	regexp.MustCompile(`[0-9a-fA-F]{12,}`), regexp.MustCompile(`[A-Za-z0-9_-]{20,}`), regexp.MustCompile(`\b\d+(\.\d+)?\b`)}

// idsAsMainAdded are fields a route's answer gained after BASE that say
// nothing of which library an id finds, so they are left out of the
// answer as it is compared; the rest of it still compares. GET
// /api/kb/details names the main folder's own folder ("folder", beside
// its index) on a Studio that signs no one in, which the card shows in
// place of the index.
var idsAsMainAdded = map[string]*regexp.Regexp{"GET /api/kb/details": regexp.MustCompile(`,"folder":"(?:[^"\\]|\\.)*"`)}

// idsAsMainReaders are the commands that read a file's text, whose answers
// differ from one machine to the next: LibreOffice, tesseract and poppler.
var idsAsMainReaders = map[string]bool{"soffice": true, "libreoffice": true, "tesseract": true, "pdftoppm": true, "pdftotext": true, "pdfinfo": true}

// idsAsMainPath is a PATH of this machine's commands without the readers,
// so the routes that report them or use them answer the same wherever the
// answers are recorded or compared.
func idsAsMainPath(t *testing.T) string {
	bin := t.TempDir()
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		ents, _ := os.ReadDir(d)
		for _, e := range ents {
			if idsAsMainReaders[e.Name()] {
				continue
			}
			if _, err := os.Lstat(filepath.Join(bin, e.Name())); err == nil {
				continue
			}
			os.Symlink(filepath.Join(d, e.Name()), filepath.Join(bin, e.Name()))
		}
	}
	return bin
}

// TestLibraryIDsAnswerAsBefore: with the setting off, every route that
// takes a library, asked with each spelling above in its path, its query
// or its body, by each kind of person, answers as the Studio before the
// setting did (testdata/ids-as-main/answers.txt), and leaves the folders as
// it did.
func TestLibraryIDsAnswerAsBefore(t *testing.T) {
	if _, err := os.Stat("/opt/gufi/bin/gufi_dir2index"); err != nil {
		t.Skip("no GUFI in /opt/gufi/bin")
	}
	if testing.Short() {
		t.Skip("long")
	}
	mode := os.Getenv("STUDIO_IDS_AS_MAIN")
	routesFile, _ := os.ReadFile("testdata/ids-as-main/routes.txt")
	routes := strings.Split(strings.TrimSpace(string(routesFile)), "\n")
	var full io.Writer = io.Discard
	if mode == "dump" {
		f, _ := os.Create("testdata/ids-as-main/answers-full.txt")
		defer f.Close()
		full = f
	}
	got := map[string]string{}
	var order []string
	t.Setenv("PATH", idsAsMainPath(t))
	index.ForgetExtractors()
	t.Cleanup(index.ForgetExtractors)
	for _, signin := range []bool{false, true} {
		dir := t.TempDir()
		kb, other, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "other"), filepath.Join(dir, "ix")
		w := func(p, b string) { os.MkdirAll(filepath.Dir(p), 0o755); os.WriteFile(p, []byte(b), 0o644) }
		for _, r := range []string{kb, other} {
			for _, f := range []string{"open/a.md", "open/b.md", "open/page.html", "sub/deep/c.md", "top.md", "wf/workflow.yaml", "del/x.md"} {
				w(filepath.Join(r, f), "name: hello "+f+"\n")
			}
		}
		os.MkdirAll(ix, 0o755)
		exec.Command("/opt/gufi/bin/gufi_dir2index", "-n", "1", other, filepath.Join(dir, "oix")).Run()
		old := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		filepath.Walk(dir, func(p string, _ os.FileInfo, _ error) error { os.Chtimes(p, old, old); return nil })
		defs, _ := json.Marshal([]map[string]any{{"id": "other", "label": "Other", "indexRoot": filepath.Join(dir, "oix/other"), "sourceRoot": other}})
		env := map[string]string{"KB_ROOT": kb, "INDEX_BASE": ix, "GUFI_BIN": "/opt/gufi/bin", "PW_CLI": dir + "/no-pw", "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1",
			"STUDIO_WEB_DIST": dir + "/web", "HOME": dir + "/home", "PW_USER": "boss", "STUDIO_CONFIG_FILE": dir + "/studio.env", "STUDIO_LIBRARIES": string(defs), "PW_API_KEY": "",
			"PW_GATEWAY_URL": "http://127.0.0.1:9/api/openai/v1", "STUDIO_UPDATE_URL": "http://127.0.0.1:9", "STUDIO_GITHUB_API_URL": "http://127.0.0.1:9",
			"STUDIO_GITHUB_RAW_URL": "http://127.0.0.1:9", "PWSTAND_PLATFORM_URL": "http://127.0.0.1:9"}
		if signin {
			env["AUTH_JWKS_URL"] = "http://127.0.0.1:9/keys"
		}
		os.MkdirAll(dir+"/web", 0o755)
		os.MkdirAll(dir+"/home", 0o755)
		for k, v := range env {
			t.Setenv(k, v)
		}
		cfg, err := config.Load(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Dir(cfg.GufiIndex), 0o755)
		if o, err := exec.Command("/opt/gufi/bin/gufi_dir2index", "-n", "1", kb, filepath.Dir(cfg.GufiIndex)).CombinedOutput(); err != nil {
			t.Fatal(err, string(o))
		}
		a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
		s := NewWithApp(cfg, slog.New(slog.DiscardHandler), a, nil, nil)
		quietAtEnd(t, a)
		norm := func(x string) string {
			x = strings.ReplaceAll(x, dir, "DIR")
			x = idsAsMainWrites.ReplaceAllString(x, "")
			x = idsAsMainGap.ReplaceAllString(x, "${1}no index")
			for _, re := range idsAsMainNorm {
				x = re.ReplaceAllString(x, "#")
			}
			return x
		}
		whos := []string{""}
		if signin {
			whos = []string{"ada", "boss", ""}
		}
		// idle waits until no index job (a build, a sweep, a move) runs: a
		// route that starts one leaves it running for the next, which then
		// answers by when it ends ("Indexing is running"). It asks the
		// index itself, as its status page does, without the page's cost
		// before each of the many asks.
		jobs := index.Of(a)
		idle := func() {
			for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
				if !jobs.Running() {
					return
				}
			}
			t.Fatal("an index job still runs after a minute")
		}
		ask := func(route, who, m, u string, body []byte) {
			idle()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			r := localRequest(m, u, bytes.NewReader(body)).WithContext(ctx)
			if len(body) > 0 {
				r.Header.Set("Content-Type", "application/json")
			}
			if who != "" {
				r = auth.WithUser(r, &auth.User{ID: who, Username: who})
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, r)
			b := norm(idsAsMainRef.ReplaceAllString(rec.Body.String(), "(ref #)"))
			if re := idsAsMainAdded[route]; re != nil {
				b = norm(idsAsMainRef.ReplaceAllString(re.ReplaceAllString(rec.Body.String(), ""), "(ref #)"))
			}
			if strings.HasPrefix(rec.Body.String(), "PK") {
				b = fmt.Sprint("zip ", rec.Body.Len())
			}
			if idsAsMainStarted[route] {
				b = norm(idsAsMainRef.ReplaceAllString(idsAsMainStill(rec.Body.Bytes()), "(ref #)"))
			}
			if route == "POST /api/query" {
				b = norm(idsAsMainRef.ReplaceAllString(idsAsMainSortRows(rec.Body.Bytes()), "(ref #)"))
			}
			if idsAsMainTimed[route] {
				var e struct{ Error string }
				json.Unmarshal(rec.Body.Bytes(), &e)
				b = norm(e.Error)
			}
			if mode == "record" {
				b = idsAsMainChanged(signin, route, b)
			}
			line := fmt.Sprintf("%v|%s|%s %s|%q|%d|%s|%q", signin, who, m, u, body, rec.Code, rec.Header().Get("Content-Type"), b)
			fmt.Fprintln(full, line)
			key := fmt.Sprintf("%v %s %s", signin, who, route)
			if _, ok := got[key]; !ok {
				order = append(order, key)
			}
			h := sha256.Sum256([]byte(got[key] + "\n" + line))
			got[key] = hex.EncodeToString(h[:])
		}
		fill := regexp.MustCompile(`\{[^}]*\}`)
		for _, p := range routes {
			m, pat, _ := strings.Cut(p, " ")
			at := func(id string) string {
				return fill.ReplaceAllString(strings.Replace(pat, "{id}", url.PathEscape(id), 1), "0")
			}
			for _, who := range whos {
				if m == "GET" {
					for _, id := range idsAsMain {
						if idsAsMainOwn[p] && id != "kb" && id != "" {
							continue
						}
						if strings.Contains(pat, "{id}") {
							ask(p, who, m, at(id)+"?path=open&q=hello", nil)
						} else {
							ask(p, who, m, at("")+"?library="+url.QueryEscape(id)+"&path=open&q=hello", nil)
							ask(p, who, m, at("")+"?library="+url.QueryEscape(id)+"&path=open/a.md&q=hello", nil)
						}
					}
					if !strings.Contains(pat, "{id}") {
						ask(p, who, m, at("")+"?path=open/a.md&q=hello", nil)
						ask(p, who, m, at(""), nil)
						if !idsAsMainOwn[p] {
							ask(p, who, m, at("")+"?library=other&library=kb&path=open&q=hello", nil)
						}
					}
					continue
				}
				if who == "" && signin {
					ask(p, who, m, at("kb"), []byte(`{"library":"kb","path":"open/a.md"}`))
					continue
				}
				for i, id := range idsAsMain {
					body := map[string]any{"library": id, "path": "open/a.md", "paths": []any{"open/a.md"}, "file": "open/a.md", "dir": "open", "dest": fmt.Sprintf("made%d", i),
						"name": fmt.Sprintf("n%d.md", i), "content": "x", "add": []any{"seen"}, "q": "hello", "query": "hello", "canned": "largest", "n": 3}
					if m == "DELETE" {
						body["path"], body["paths"] = "del/none.md", []any{"del/none.md"}
					}
					if strings.Contains(pat, "cited") {
						body = map[string]any{"libraries": []any{id}, "paths": []any{map[string]any{"path": "open/a.md"}, map[string]any{"path": "nono.md"}}}
					}
					b, _ := json.Marshal(body)
					ask(p, who, m, at(id), b)
					if i < 2 && !strings.Contains(pat, "cited") {
						for _, v := range []any{[]any{}, []any{id}, nil, 7} {
							body["library"] = v
							b, _ := json.Marshal(body)
							ask(p, who, m, at(id), b)
						}
						delete(body, "library")
						b, _ := json.Marshal(body)
						ask(p, who, m, at(id), b)
					}
				}
			}
		}
		// What is left in the folders.
		time.Sleep(time.Second)
		var tree []string
		for _, root := range []string{kb, other} {
			filepath.Walk(root, func(p string, st os.FileInfo, err error) error {
				if err == nil {
					tree = append(tree, fmt.Sprint(norm(p), " ", st.Size()))
				}
				return nil
			})
		}
		sort.Strings(tree)
		key := fmt.Sprintf("%v folders", signin)
		order = append(order, key)
		h := sha256.Sum256([]byte(strings.Join(tree, "\n")))
		got[key] = hex.EncodeToString(h[:])
		fmt.Fprintln(full, "TREE", signin, strings.Join(tree, "\nTREE "))
	}
	if mode == "record" {
		var b strings.Builder
		for _, k := range order {
			fmt.Fprintf(&b, "%s\t%s\n", k, got[k])
		}
		os.WriteFile("testdata/ids-as-main/answers.txt", []byte(b.String()), 0o644)
		t.Logf("recorded %d", len(order))
		return
	}
	f, err := os.Open("testdata/ids-as-main/answers.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "\t")
		want[k] = v
	}
	for _, k := range order {
		if want[k] == "" {
			t.Errorf("%s: no answer recorded before the setting; record them again with scripts/record-ids-as-main.sh", k)
		} else if want[k] != got[k] {
			t.Errorf("%s answers otherwise than the Studio before the setting: with the setting off, a library's id must find what it found there "+
				"(STUDIO_IDS_AS_MAIN=dump here and in the tree scripts/record-ids-as-main.sh makes shows how; that script records the answers again, at the commit in testdata/ids-as-main/BASE)", k)
		}
	}
	if len(want) != len(order) {
		t.Errorf("%d recorded, %d asked", len(want), len(order))
	}
}

// idsAsMainSortRows is a query's answer with its rows in one order: files
// of equal size come in any order, and in another under load; its GUFI
// trace left out.
func idsAsMainSortRows(body []byte) string {
	var v map[string]any
	if json.Unmarshal(body, &v) != nil {
		return string(body)
	}
	if rows, ok := v["rows"].([]any); ok {
		sort.Slice(rows, func(i, j int) bool {
			a, _ := json.Marshal(rows[i])
			b, _ := json.Marshal(rows[j])
			return string(a) < string(b)
		})
	}
	if _, ok := v["gufi"]; ok {
		// The commands run, which an answer from the query cache has none
		// of; under load the cache has expired. Not what an id finds.
		v["gufi"] = []any{}
	}
	out, _ := json.Marshal(v)
	return string(out)
}
