package index

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
)

// A file of what is indexed that is there but cannot be read (mode 000, or
// what it holds) stops every index pass, which says why, and nothing writes
// over it; made readable again, the passes go on.
func TestAFileOfWhatIsIndexedThatCannotBeReadStopsThePassesAndIsNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	f := newFixture(t)
	code, body, _ := f.do("POST", "/api/index/build", map[string]any{})
	if code != 200 {
		t.Fatalf("build: %d %v", code, body)
	}
	if j := f.finished(int(body["id"].(float64))); j.State != "done" {
		t.Fatalf("build: %s %v", j.State, j.Error)
	}
	p := f.ix.P
	lastError := func() *string { f.ix.mu.Lock(); defer f.ix.mu.Unlock(); return f.ix.status.LastError }
	if _, err := embedendpoint.Of(p.IndexBase).Save("http://127.0.0.1:9/v1", "", []string{"m1"}, 0); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, file string
		// content: what it holds is not the file's kind (else mode 000).
		content string
		// put writes over it through a route: method, url, body.
		put []any
	}{
		{name: "indexing.json", file: filepath.Join(p.IndexBase, "indexing.json"), put: []any{"PUT", "/api/index/settings", map[string]any{"depth": "names"}}},
		{name: "indexing.json not JSON", file: filepath.Join(p.IndexBase, "indexing.json"), content: `{"libraries": {"kb": {"depth": "names"`, put: []any{"PUT", "/api/index/settings", map[string]any{"depth": "names"}}},
		{name: "skip-dirs.txt", file: p.SkipFile, put: []any{"PUT", "/api/index/skip", map[string]any{"dirs": []string{".git"}}}},
		{name: "skip-types.txt", file: p.SkipTypesFile, put: []any{"PUT", "/api/index/skip", map[string]any{"types": []string{".iso"}}}},
		{name: "the depth record", file: p.DepthState},
		{name: "the depth record not one", file: p.DepthState, content: `{"depth": "deepest"}`},
		{name: "indexed-root", file: p.RootMark},
		{name: "embed-endpoint.json", file: filepath.Join(p.IndexBase, embedendpoint.FileName), put: []any{"PUT", "/api/embed/endpoint", map[string]any{"baseUrl": "http://127.0.0.1:9/v2", "models": []string{"m2"}}}},
		{name: "embed-endpoint.json not JSON", file: filepath.Join(p.IndexBase, embedendpoint.FileName), content: "not json", put: []any{"PUT", "/api/embed/endpoint", map[string]any{"baseUrl": "http://127.0.0.1:9/v2", "models": []string{"m2"}}}},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before, err := os.ReadFile(c.file)
			if err != nil {
				t.Fatalf("%s is not there: %v", c.file, err)
			}
			if c.content != "" {
				write(t, c.file, c.content)
			} else {
				os.Chmod(c.file, 0)
			}
			held, _ := os.Stat(c.file)
			restore := func() {
				os.Chmod(c.file, 0o644)
				if c.content != "" {
					write(t, c.file, string(before))
				}
			}
			t.Cleanup(restore)
			// A new file the passes would index.
			newFile := filepath.Join(f.kb, "gamma", "new"+string(rune('a'+i))+".md")
			write(t, newFile, "a new note\n")

			code, _, raw := f.do("POST", "/api/index/build", map[string]any{})
			if code != 409 || !strings.Contains(raw, c.file) || !strings.Contains(raw, "nothing is indexed until it can be read") {
				t.Fatalf("build: %d %s", code, raw)
			}
			if changed := f.ix.Sweep(context.Background(), func(string) {}); len(changed) != 0 {
				t.Fatalf("the sync went on: %v", changed)
			}
			last := lastError()
			if last == nil || !strings.Contains(*last, c.file) {
				t.Fatalf("the sync does not say why: %v", last)
			}
			if !strings.Contains(f.ix.Log.Tail(50), c.file+" cannot be read") {
				t.Fatalf("not in the log: %s", f.ix.Log.Tail(10))
			}
			_, info, _ := f.do("GET", "/api/index/settings", nil)
			if u, _ := info["unread"].(string); !strings.Contains(u, c.file) {
				t.Fatalf("the settings do not say so: %q", u)
			}
			if c.put != nil {
				code, _, raw := f.do(c.put[0].(string), c.put[1].(string), c.put[2])
				if code != 409 || !strings.Contains(raw, c.file) || !strings.Contains(raw, "not written over") {
					t.Fatalf("%s: %d %s", c.put[1], code, raw)
				}
			}
			// The start's look at the folder, too, moves and writes nothing.
			if c.file == p.RootMark {
				if err := f.ix.ReconcileFolder(func(string) {}); err == nil || !strings.Contains(err.Error(), c.file) {
					t.Fatalf("reconcile: %v", err)
				}
			}
			now, _ := os.Stat(c.file)
			if now.Mode() != held.Mode() || now.ModTime() != held.ModTime() || now.Size() != held.Size() {
				t.Fatalf("%s was written over", c.file)
			}
			if c.content != "" {
				if b, _ := os.ReadFile(c.file); string(b) != c.content {
					t.Fatalf("%s was written over: %q", c.file, b)
				}
			}

			restore()
			if b, _ := os.ReadFile(c.file); !bytes.Equal(b, before) {
				t.Fatalf("%s is not as it was: %q", c.file, b)
			}
			if changed := f.ix.Sweep(context.Background(), func(string) {}); len(changed) == 0 {
				t.Fatal("the sync did not go on once the file could be read")
			}
			if last := lastError(); last != nil {
				t.Fatalf("still said: %s", *last)
			}
			if _, info, _ := f.do("GET", "/api/index/settings", nil); info["unread"] != nil {
				t.Fatalf("still said: %v", info["unread"])
			}
		})
	}
}

// An empty file is read as empty, as before: nothing waits for it.
func TestAnEmptyFileOfWhatIsIndexedIsReadAsEmpty(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.ix.P.IndexBase, "indexing.json"), "")
	write(t, f.ix.P.SkipTypesFile, "")
	if err := f.ix.UnreadFiles(); err != nil {
		t.Fatal(err)
	}
	if code, body, raw := f.do("PUT", "/api/index/settings", map[string]any{"depth": "text"}); code != 200 {
		t.Fatalf("%d %v %s", code, body, raw)
	}
}

// A build queued behind another job, while indexing.json goes bad: it is
// looked at again as it starts, and ends with why, never at the defaults.
func TestAQueuedBuildEndsWhenAFileOfWhatIsIndexedWentBadWhileItWaited(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	f := newFixture(t)
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "names"}); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	first, err := f.ix.StartOtherJob(KindExtdb, "Holding the queue", func(func(string)) error { <-release; return nil })
	if err != nil {
		t.Fatal(err)
	}
	code, body, raw := f.do("POST", "/api/index/build", map[string]any{})
	if code != 200 || body["state"] != "queued" {
		t.Fatalf("build: %d %s", code, raw)
	}
	file := filepath.Join(f.ix.P.IndexBase, "indexing.json")
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o644) })
	close(release)
	f.finished(first.ID)
	j := f.finished(int(body["id"].(float64)))
	if j.State != "error" || j.Error == nil || !strings.Contains(*j.Error, file+" cannot be read") || !strings.Contains(*j.Error, "nothing is indexed until it can be read") {
		t.Fatalf("the build: %s %v", j.State, j.Error)
	}
	for _, p := range j.Phases {
		if p.State == "done" {
			t.Fatalf("a phase ran: %+v", p)
		}
	}
	if _, err := os.Stat(filepath.Join(f.ix.P.GufiIndex, "db.db")); err == nil {
		t.Fatal("an index was built")
	}
}

// What a pass reads more than once (the settings, the lists, the
// endpoint) is what it was let in on, when the file goes bad between two
// reads: what was last read of it, never the defaults.
func TestAFileThatGoesBadBetweenTwoReadsOfOnePassReadsAsLastRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	f := newFixture(t)
	p := f.ix.P
	if _, err := f.ix.Settings.Save("kb", map[string]any{"depth": "names"}); err != nil {
		t.Fatal(err)
	}
	write(t, p.SkipFile, ".git\nprivate-notes\n")
	write(t, p.SkipTypesFile, ".iso\n")
	if _, err := embedendpoint.Of(p.IndexBase).Save("http://127.0.0.1:9/v1", "", []string{"m1"}, 0); err != nil {
		t.Fatal(err)
	}
	// The first reads, as a pass makes them when it starts.
	if err := f.ix.UnreadFiles(); err != nil {
		t.Fatal(err)
	}
	if d := f.ix.Settings.Get("kb").Depth; d != DepthNames {
		t.Fatal(d)
	}
	if got := f.ix.SkipDirs(); strings.Join(got, ",") != ".git,private-notes" {
		t.Fatal(got)
	}
	f.ix.SkipTypes()
	embedendpoint.Of(p.IndexBase).Resolve()
	// Bad between two reads: mode 000, or what it holds.
	for _, file := range []string{filepath.Join(p.IndexBase, "indexing.json"), p.SkipFile, p.SkipTypesFile} {
		os.Chmod(file, 0)
		t.Cleanup(func() { os.Chmod(file, 0o644) })
	}
	ep := filepath.Join(p.IndexBase, embedendpoint.FileName)
	good, _ := os.ReadFile(ep)
	write(t, ep, "not json")
	t.Cleanup(func() { os.WriteFile(ep, good, 0o600) })

	if d := f.ix.Settings.Get("kb").Depth; d != DepthNames {
		t.Errorf("the depth read at the second read: %s", d)
	}
	if got := f.ix.SkipDirs(); strings.Join(got, ",") != ".git,private-notes" {
		t.Errorf("the folders left out at the second read: %v", got)
	}
	if got := f.ix.SkipTypes(); strings.Join(got, ",") != ".iso" {
		t.Errorf("the file types left out at the second read: %v", got)
	}
	if c := embedendpoint.Of(p.IndexBase).Resolve(); c.BaseURL != "http://127.0.0.1:9/v1" {
		t.Errorf("the endpoint at the second read: %+v", c)
	}
	// And the next pass waits, and nothing is written over.
	if err := f.ix.UnreadFiles(); err == nil {
		t.Error("the next pass would not wait")
	}
	if code, _, raw := f.do("PUT", "/api/index/settings", map[string]any{"depth": "text"}); code != 409 {
		t.Errorf("settings written: %d %s", code, raw)
	}
}
