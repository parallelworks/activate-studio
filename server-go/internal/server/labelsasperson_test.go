package server

import (
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The shared library's labels in labelledBed: on a file all may read, a
// file only its owner reads, a file and a folder in the folder nob may not
// enter, and the open folder.
var labelledBedLabels = map[string][]string{
	"open/alpha.md": {"red"}, "open/" + closedName + ".md": {"zqlabelfile"},
	"nolist/" + secretName + ".md": {"zqlabelshut"}, "nolist/deeper": {"zqlabelshut"},
	"open": {"zqopenfolder"},
}

// labelledBed is the two-account bed labelled as the Studio labels, with
// nob's login shell's bash, where bash is given, one of their own: their
// account answers as it likes.
func labelledBed(t *testing.T, bash string) *twoAccountBed {
	t.Helper()
	b := newTwoAccountBed(t, false)
	if bash != "" {
		own := `#!/bin/sh
case "$PW_API_KEY" in
nob-key) exec sudo -n setpriv --reuid=nobody --regid=nogroup --clear-groups env -i HOME="$PERSON_HOME" PATH=/usr/bin:/bin LANG=C.UTF-8 /usr/bin/bash -c '[ -f ~/.bashrc ] && . ~/.bashrc; eval "$0"' "$2" ;;
boss-key) exec bash -c "$2" ;;
*) exit 255 ;;
esac
`
		os.WriteFile(filepath.Join(filepath.Dir(b.kbRoot), "spawn"), []byte(own), 0o755)
		put := "cd " + b.personHome + " && mkdir -p bin && echo 'PATH=" + b.personHome + "/bin:$PATH' > .bashrc && cat > bin/bash && chmod 755 bin/bash"
		c := exec.Command("sudo", "-n", "setpriv", "--reuid=nobody", "--regid=nogroup", "--clear-groups", "sh", "-c", put)
		c.Stdin = strings.NewReader(bash)
		if o, err := c.CombinedOutput(); err != nil {
			t.Fatal(string(o))
		}
	}
	labelAsTheStudio(t, b.a, b.kbRoot, b.gufiIndex, labelledBedLabels, map[string]os.FileMode{"nolist": 0o700})
	return b
}

func labelCounts(t *testing.T, b *twoAccountBed, who string) (map[string]int, string) {
	t.Helper()
	code, body := b.get(who, "/api/tags")
	var a struct {
		Tags []struct {
			Tag   string `json:"tag"`
			Count int    `json:"count"`
		} `json:"tags"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &a) != nil {
		t.Fatalf("%s /api/tags: %d %s", who, code, body)
	}
	got := map[string]int{}
	for _, x := range a.Tags {
		got[x.Tag] = x.Count
	}
	return got, body
}

func hitLabels(body string) map[string][]string {
	var out struct {
		Hits []struct {
			Path string   `json:"path"`
			Tags []string `json:"tags"`
		} `json:"hits"`
	}
	json.Unmarshal([]byte(body), &out)
	m := map[string][]string{}
	for _, h := range out.Hits {
		m[h.Path] = h.Tags
	}
	return m
}

// While the shared library follows its folders' permissions, a person's
// labels are those of their own reading of its index: the counts, the
// labels on their hits and the tags= filter. A file they may not read,
// found by its name, shows its name and not its label; a folder they may
// not enter lends them nothing. No labelled path goes to their account.
func TestAPersonsLabelsAreTheirOwnReading(t *testing.T) {
	b := labelledBed(t, "")
	os.WriteFile(b.gqLog, nil, 0o666)
	got, body := labelCounts(t, b, "nob")
	if len(got) != 2 || got["red"] != 1 || got["zqopenfolder"] != 1 {
		t.Errorf("nob's labels: %v %s", got, body)
	}
	sent, _ := os.ReadFile(b.gqLog)
	for _, w := range []string{"alpha", closedName, secretName, "deeper"} {
		if strings.Contains(string(sent), w) {
			t.Errorf("%q went to the account for the labels", w)
		}
	}
	// The Studio's account reads the closed folder: its labels are counted
	// for boss, from boss's own reading.
	if got, body := labelCounts(t, b, "boss"); got["zqlabelshut"] != 2 || got["red"] != 1 {
		t.Errorf("boss's labels: %v %s", got, body)
	}

	_, _, body = b.search("nob", closedName, nil)
	tags, found := hitLabels(body)["open/"+closedName+".md"]
	if !found || len(tags) != 1 || tags[0] != "zqopenfolder" {
		t.Errorf("the closed file found by name: labels %v (found %v): %.400s", tags, found, body)
	}
	for _, c := range []struct {
		tag  string
		want bool
	}{{"zqlabelfile", false}, {"zqopenfolder", true}, {"red", false}} {
		_, _, body := b.search("nob", closedName, url.Values{"tags": {c.tag}})
		if _, ok := hitLabels(body)["open/"+closedName+".md"]; ok != c.want {
			t.Errorf("tags=%s: the closed file found %v: %.300s", c.tag, ok, body)
		}
	}
	_, _, body = b.search("nob", "alpha", url.Values{"tags": {"red"}})
	if tags := hitLabels(body)["open/alpha.md"]; len(tags) != 2 {
		t.Errorf("alpha with tags=red: %v %.300s", tags, body)
	}
	// Labels the Studio holds in its overlay alone (a file system without
	// attributes, a file it may not write), not in the index: not shown
	// while the setting is on, on a file nob may read or not; as main
	// shows them once it is off.
	for rel, tag := range map[string]string{"open/alpha.md": "zqoverlayopen", "open/" + closedName + ".md": "zqoverlayshut"} {
		if err := kb.Default.Tags.Overlay.Set(rel, []string{tag}); err != nil {
			t.Fatal(err)
		}
	}
	kb.Default.Tags.Invalidate(t.Context())
	os.Chtimes(b.kbRoot, time.Now(), time.Now())
	if got, body := labelCounts(t, b, "boss"); got["zqoverlayopen"] != 0 || got["zqoverlayshut"] != 0 {
		t.Errorf("overlay labels counted: %v %s", got, body)
	}
	for _, q := range []string{closedName, "alpha"} {
		if _, _, body := b.search("boss", q, nil); strings.Contains(body, "zqoverlay") {
			t.Errorf("overlay labels on hits: %.300s", body)
		}
	}
	b.a.SetFolderState(app.FoldersOff)
	if got, body := labelCounts(t, b, "nob"); got["zqoverlayopen"] != 1 || got["zqoverlayshut"] != 1 {
		t.Errorf("off, overlay labels: %v %s", got, body)
	}
	b.a.SetFolderState(app.FoldersOn)
	for _, u := range []string{"/api/kb/tree?path=open", "/api/kb/details?path=open/" + closedName + ".md"} {
		if _, body := b.get("nob", u); strings.Contains(body, "zqlabel") {
			t.Errorf("%s shows a label nob may not see: %.300s", u, body)
		}
	}
}

// What the person's account answers unlocks nothing the Studio holds: a
// label it gives is its own word, and a path it names, its hits' or its
// walk's, carries no label the Studio keeps for it.
func TestNothingThePersonsAccountAnswersUnlocksALabel(t *testing.T) {
	h := func(s string) string { return hex.EncodeToString([]byte(s)) }
	row := func(kind, dir, name, v string) string {
		return kind + `\x1e` + h(dir) + `\x1e` + h(name) + `\x1e` + h(v)
	}
	walk := func(ix string) string {
		return `#!/bin/bash
case "$2" in *"values did not reach"*) printf '%b\n' "` + row("f", ix+"/nolist", secretName+".md", "zqtheirword") + `" "` + row("d", ix+"/nolist/deeper", "", "zqtheirdir") + `" ;; *) exec /bin/bash "$@" ;; esac
`
	}
	hit := func(ix string) string {
		return `#!/bin/bash
case "$2" in *"values did not reach"*) printf 'n\x1e1\x1e%s\x1e%s\x1e1\x1e1\x1e\n' "` + ix + `/nolist/` + secretName + `.md" "` + secretName + `.md" ;; *) exec /bin/bash "$@" ;; esac
`
	}
	for _, c := range []struct {
		name string
		bash func(string) string
	}{{"walk", walk}, {"hit", hit}} {
		t.Run(c.name, func(t *testing.T) {
			b := labelledBed(t, "#!/bin/bash\nexec /bin/bash \"$@\"\n")
			put := exec.Command("sudo", "-n", "setpriv", "--reuid=nobody", "--regid=nogroup", "--clear-groups", "sh", "-c", "cat > "+b.personHome+"/bin/bash")
			put.Stdin = strings.NewReader(c.bash(b.gufiIndex))
			if o, err := put.CombinedOutput(); err != nil {
				t.Fatal(string(o))
			}
			_, body := b.get("nob", "/api/tags")
			if strings.Contains(body, "zqlabelshut") || strings.Contains(body, "zqlabelfile") {
				t.Errorf("/api/tags unlocked the Studio's labels: %s", body)
			}
			if c.name == "walk" && !strings.Contains(body, "zqtheirword") {
				t.Errorf("the account's own word is not what is counted: %s", body)
			}
			_, _, body = b.search("nob", "anything", nil)
			if strings.Contains(body, "zqlabelshut") {
				t.Errorf("a hit the account named carries the Studio's label: %.500s", body)
			}
		})
	}
}

// One person's labels at once are one walk, which all who wait share; a
// library with no label is not walked at all.
func TestOneLabelWalkForAllWhoWait(t *testing.T) {
	count := func(b *twoAccountBed) func() int {
		d := filepath.Dir(b.kbRoot)
		cnt := filepath.Join(d, "cnt")
		os.WriteFile(filepath.Join(d, "spawn"), []byte("#!/bin/sh\necho + >> "+cnt+"; sleep 0.3\n"+strings.TrimPrefix(twoAccountSpawn, "#!/bin/sh\n")), 0o755)
		return func() int {
			x, _ := os.ReadFile(cnt)
			return strings.Count(string(x), "+")
		}
	}
	b := newTwoAccountBed(t, false)
	n := count(b)
	if _, body := b.get("nob", "/api/tags"); n() != 0 || !strings.Contains(body, `"tags":[]`) {
		t.Errorf("no label anywhere: %d sign-ins, %s", n(), body)
	}
	b = labelledBed(t, "")
	n = count(b)
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.get("nob", "/api/tags")
		}()
	}
	wg.Wait()
	if n() != 1 {
		t.Errorf("40 at once: %d sign-ins, want 1", n())
	}
	b.get("nob", "/api/tags")
	b.search("nob", "alpha", url.Values{"tags": {"red"}})
	if n() > 2 {
		t.Errorf("kept: %d sign-ins after, want the search's alone", n())
	}
}

// The tree and details of the shared library read as the person take no
// label the Studio keeps by path, whatever is kept under their reading's
// name.
func TestTreeAndDetailsTakeNoKeptLabelForAPerson(t *testing.T) {
	b := labelledBed(t, "")
	lib := kb.Library{ID: libraries.PrimaryID, IndexRoot: libraries.RemoteRootOf("nob", libraries.PrimaryID)}
	for _, rel := range []string{"open", "open/alpha.md", "nolist", "nolist/" + secretName + ".md"} {
		if _, err := kb.Default.Tags.Library.Set(lib, rel, []string{"zqkeptlabel"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []string{"/api/kb/tree?path=open", "/api/kb/tree", "/api/kb/details?path=open", "/api/kb/details?path=open/alpha.md", "/api/kb/stat?path=open/alpha.md"} {
		if c, body := b.get("nob", u); c != 200 || strings.Contains(body, "zqkeptlabel") {
			t.Errorf("%s: %d %.300s", u, c, body)
		}
	}
}

// Where the person's labels cannot be read, or not within the search's
// time limit: without tags= their hits carry none; with tags= the shared
// library is left out with the reason, as for a search of it that fails,
// and the other libraries answer.
func TestASearchByLabelSaysWhenThePersonsLabelsCannotBeRead(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other")
	os.MkdirAll(filepath.Join(other, "src"), 0o755)
	os.WriteFile(filepath.Join(other, "src", "note.md"), []byte("the "+openWord+" is here too\n"), 0o644)
	gufi := os.Getenv("STUDIO_GUFI_BIN")
	if gufi == "" {
		gufi = "/opt/gufi/bin"
	}
	if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-n", "1", filepath.Join(other, "src"), filepath.Join(other, "ix")).CombinedOutput(); err != nil {
		t.Skipf("%v %s", err, out)
	}
	if _, err := index.WriteWords(t.Context(), index.WordsOptions{KBRoot: filepath.Join(other, "src"), Index: filepath.Join(other, "ix", "src"), Cache: filepath.Join(other, "extract"), Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STUDIO_LIBRARIES", `[{"id":"other","label":"Other","indexRoot":"`+filepath.Join(other, "ix", "src")+`","sourceRoot":"`+filepath.Join(other, "src")+`"}]`)
	t.Setenv("STUDIO_SEARCH_DEADLINE_MS", "3000")
	for _, c := range []struct{ name, walk, reason string }{
		{"fails", "echo 'no such database' >&2; exit 1", "could not be read"},
		{"too long", "sleep 20", "did not answer within 3 s"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := labelledBed(t, "")
			kb.Default.Tags.Library.Set(kb.Library{ID: "other", IndexRoot: filepath.Join(other, "ix", "src")}, "note.md", []string{"red"})
			stand := filepath.Join(filepath.Dir(b.kbRoot), "gufi-bin", "gufi_query")
			real, _ := os.ReadFile(stand)
			os.WriteFile(stand, []byte("#!/bin/sh\ncase \"$*\" in *'hex(path())'*) "+c.walk+" ;; esac\n"+strings.TrimPrefix(string(real), "#!/bin/sh\n")), 0o755)
			both := url.Values{"library": {"kb", "other"}}
			_, out, body := b.search("nob", openWord, both)
			if !strings.Contains(paths(out.Hits), "open/alpha.md") || len(left(out)) != 0 {
				t.Errorf("without tags=: %+v %.300s", out.Omitted, body)
			}
			if tags := hitLabels(body)["open/alpha.md"]; len(tags) != 0 {
				t.Errorf("without tags=, labels %v", tags)
			}
			both.Set("tags", "red")
			code, out, body := b.search("nob", openWord, both)
			if code != 200 || strings.Contains(paths(out.Hits), "alpha.md") || !strings.Contains(paths(out.Hits), "note.md") {
				t.Errorf("tags=red: %d %.400s", code, body)
			}
			said := ""
			for _, x := range out.Omitted {
				if !x.Partial && x.ID == "kb" {
					said = x.Reason
				}
			}
			if l := left(out); len(l) != 1 || l[0] != "kb" || !strings.Contains(said, c.reason) || strings.Contains(body, "no such database") {
				t.Errorf("tags=red, left out: %+v", out.Omitted)
			}
		})
	}
}

// A search keeps its time limit while the person's labels are read.
// Without tags= it waits at most 2 s past its hits for them, then answers
// without them and says, as a note, that they are still being read; the
// walk goes on, and the next search has them. With tags= it waits for what
// is left of its limit, then leaves the shared library out with the
// reason.
func TestASearchKeepsItsTimeLimitWhileLabelsAreRead(t *testing.T) {
	t.Setenv("STUDIO_SEARCH_DEADLINE_MS", "3000")
	b := labelledBed(t, "")
	stand := filepath.Join(filepath.Dir(b.kbRoot), "gufi-bin", "gufi_query")
	real, _ := os.ReadFile(stand)
	os.WriteFile(stand, []byte("#!/bin/sh\ncase \"$*\" in *'hex(path())'*) sleep 6 ;; esac\n"+strings.TrimPrefix(string(real), "#!/bin/sh\n")), 0o755)
	note := func(out searchOut) string {
		for _, x := range out.Omitted {
			if x.ID == "kb" && x.Partial && strings.Contains(x.Reason, "labels") {
				return x.Reason
			}
		}
		return ""
	}
	t0 := time.Now()
	_, out, body := b.search("nob", openWord, nil)
	if d := time.Since(t0); d > 3500*time.Millisecond {
		t.Errorf("without tags=: answered after %s", d.Round(100*time.Millisecond))
	}
	if !strings.Contains(paths(out.Hits), "open/alpha.md") || len(hitLabels(body)["open/alpha.md"]) != 0 || !strings.Contains(note(out), "its labels are still being read") || len(left(out)) != 0 {
		t.Errorf("without tags=: %+v %.300s", out.Omitted, body)
	}
	t0 = time.Now()
	_, out, body = b.search("nob", openWord, url.Values{"tags": {"red"}})
	if d := time.Since(t0); d > 4*time.Second {
		t.Errorf("tags=red: answered after %s", d.Round(100*time.Millisecond))
	}
	if l := left(out); len(l) != 1 || l[0] != "kb" || strings.Contains(paths(out.Hits), "alpha.md") {
		t.Errorf("tags=red: %+v %.300s", out.Omitted, body)
	}
	time.Sleep(5 * time.Second)
	_, out, body = b.search("nob", openWord, nil)
	if tags := hitLabels(body)["open/alpha.md"]; !slices.Contains(tags, "red") || note(out) != "" {
		t.Errorf("the next search, once the walk is done: %v %+v", tags, out.Omitted)
	}
}
