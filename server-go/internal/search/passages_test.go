package search

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// alongAxis embeds every query as the unit vector of the first dimension.
type alongAxis struct{}

func (alongAxis) Present() bool { return true }
func (alongAxis) Embed(context.Context, []string) ([][]byte, error) {
	return [][]byte{angled(0)}, nil
}

// angled is a unit 384-float vector at deg degrees from the first
// dimension, toward the second: nearer the query the smaller deg is.
func angled(deg float64) []byte {
	b := make([]byte, 384*4)
	r := deg * math.Pi / 180
	binary.LittleEndian.PutUint32(b[0:], math.Float32bits(float32(math.Cos(r))))
	binary.LittleEndian.PutUint32(b[4:], math.Float32bits(float32(math.Sin(r))))
	return b
}

// passage is one chunk of a file: its text and its angle to the query.
type passage struct {
	text string
	deg  float64
}

// lynxSeam is the end of the second lynx passage, which the fourth
// begins with, as neighbouring chunks share a seam.
const lynxSeam = "near the frozen creek during the second week of the winter survey."

// passageFiles are the files of the passages index, and their chunks.
var passageFiles = map[string][]passage{
	"lynx.md": {
		{"The lynx crossed the northern ridge at dawn, leaving tracks in the fresh snow along the old logging road.", 10},
		{"Field notes record three lynx sightings " + lynxSeam, 20},
		{"Field notes record three lynx sightings " + lynxSeam, 25},
		{lynxSeam + " The survey ended early.", 30},
		{"Camera traps placed by the volunteers captured a female lynx with two kittens beside the beaver pond.", 40},
		{"Snowshoe hare numbers fell sharply that year, and the lynx population followed them two seasons later.", 50},
		{"A lynx was heard calling at night from the spruce stand behind the ranger station in late February.", 60},
		{"The last passage of the lynx notes lists the observers and the dates of every visit to the ridge.", 70},
	},
	"puma.md": {
		{"A puma track was found near the water tank on the eastern slope after the spring rain had stopped.", 15},
		{"The puma has not been seen again since the road works began at the foot of the valley that summer.", 35},
	},
	"shut/ocelot.md": {
		{"An ocelot was reported in the closed study area, which only the field team may enter in the season.", 5},
	},
}

// passagesIndex is a GUFI index of passageFiles with the Studio's words
// and its passages by meaning (gvec), as a build with meaning leaves it.
func passagesIndex(t *testing.T) (src, idx string) {
	t.Helper()
	if out, err := exec.Command(filepath.Join(realGufi, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skip("no gufi_sqlite3 with sqlite-vec")
	}
	top := t.TempDir()
	src = filepath.Join(top, "notes")
	for name, ps := range passageFiles {
		var all []string
		for _, p := range ps {
			all = append(all, p.text)
		}
		write(t, filepath.Join(src, name), 0)
		os.WriteFile(filepath.Join(src, name), []byte(strings.Join(all, "\n")), 0o644)
	}
	// A file with no passages: found by its name alone.
	write(t, filepath.Join(src, "ridge-map.txt"), 0)
	out := filepath.Join(top, "idx")
	os.MkdirAll(out, 0o755)
	if b, err := exec.Command(filepath.Join(realGufi, "gufi_dir2index"), "-x", src, out).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", b, err)
	}
	idx = filepath.Join(out, "notes")
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	for _, dir := range []string{"", "shut"} {
		stmts := []string{
			"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
			"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
			"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES (" + q(ONNXModelID) + ");",
		}
		for name, ps := range passageFiles {
			if filepath.Dir(name) != strings.TrimSuffix(filepath.Join(".", dir), "/") && !(dir == "" && filepath.Dir(name) == ".") {
				continue
			}
			base := filepath.Base(name)
			var all []string
			for _, p := range ps {
				all = append(all, p.text)
			}
			stmts = append(stmts, fmt.Sprintf("INSERT INTO words SELECT inode, name, %s FROM entries WHERE name = %s;", q(strings.Join(all, "\n")), q(base)))
			for seq, p := range ps {
				// A chunk after the first is shown from its second word on.
				text := p.text
				if seq > 0 {
					text = "and " + text
				}
				stmts = append(stmts,
					fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, %d, %s, '' FROM entries WHERE name = %s;", seq, q(text), q(base)),
					fmt.Sprintf("INSERT INTO gvec (cid, fp384) VALUES ((SELECT max(cid) FROM gchunks), X'%s');", hex.EncodeToString(angled(p.deg))))
			}
		}
		db := filepath.Join(idx, dir, "db.db")
		if b, err := exec.Command(filepath.Join(realGufi, "gufi_sqlite3"), db, strings.Join(stmts, "\n")).CombinedOutput(); err != nil || strings.Contains(string(b), "Error") {
			t.Fatalf("%s: %v %s", db, err, b)
		}
	}
	return src, idx
}

// passagesEngine is vtEngine with the passages index as a library here
// ("here") and as a library over ssh on another computer ("u-lab", its
// ssh run here), with its files' folder known there.
func passagesEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	e := vtEngine(t)
	src, idx := passagesIndex(t)
	b, _ := json.Marshal([]map[string]any{{"id": "here", "label": "Field notes", "indexRoot": idx, "sourceRoot": src}})
	os.WriteFile(filepath.Join(e.IndexBase, "libraries.json"), b, 0o644)
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(e.IndexBase, "users", hex.EncodeToString(h[:])[:16])
	b, _ = json.Marshal([]any{map[string]any{"id": "u-lab", "label": "Lab notes", "transport": "ssh", "site": "ssh://me@lab-index", "destination": "me@lab-index",
		"existing": true, "resource": "", "sourceDir": src, "sourceRoot": src, "indexRoot": idx, "gufiBin": realGufi, "state": "ready", "fullText": true, "vectors": true,
		"run": nil, "error": nil, "builtAt": nil, "directories": 2, "files": 3, "scheduler": nil}})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	pool := remote.New(remote.Options{Getenv: e.Getenv, IndexBase: e.IndexBase, Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(pool.Close)
	e.Pool, e.Remote = pool, &remote.Runners{Pool: pool}
	e.Embed = alongAxis{}
	e.SearchEngine = func() string { return "parallel" }
	// A library listed with no probe of its own probes in the background,
	// and what that probe learns (the index's format, then its count)
	// changes the statements a search sends: it is done before any search.
	e.Reg.Probe(context.Background(), idx)
	e.Reg.CountedForTests()
	return e, idx
}

// whereTheyPart is the first place two runs' commands differ, with some
// of each around it.
func whereTheyPart(a, b []string) string {
	for i := range max(len(a), len(b)) {
		if i >= len(a) || i >= len(b) {
			return fmt.Sprintf("command %d is in one run only", i)
		}
		if a[i] == b[i] {
			continue
		}
		x, y := a[i], b[i]
		n := 0
		for n < len(x) && n < len(y) && x[n] == y[n] {
			n++
		}
		from := max(0, n-300)
		return fmt.Sprintf("command %d parts at byte %d (%d and %d bytes):\n...%s\n<<<\n%s\n>>>\n%s", i, n, len(x), len(y), x[from:n], x[n:min(len(x), n+300)], y[n:min(len(y), n+300)])
	}
	return "the same"
}

type passageRun struct {
	hits     []ScopedHit
	commands []string
}

func passageSearch(t *testing.T, e *Engine, lib, q string, passages int) passageRun {
	t.Helper()
	libs, _, err := e.Reg.Scope(context.Background(), []string{lib}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 1 {
		t.Fatalf("scope %s: %v %v", lib, libs, err)
	}
	ctx, done := gufitrace.Start(context.Background(), "search")
	hits := e.SearchScope(ctx, libs, q, 10, ScopeOpts{Semantic: true, Passages: passages, Omitted: &libraries.Omissions{}})
	var cmds []string
	for _, c := range done() {
		cmds = append(cmds, c.Command)
	}
	return passageRun{hits, cmds}
}

// Several passages of each file, in the one walk, here and over ssh: the
// nearest first, a passage that repeats or overlaps one before it once,
// as many as asked or as the file has; none asked for, or one, is the
// search as before, statements, hits and snippets alike.
func TestSearchGivesSeveralPassagesOfEachFile(t *testing.T) {
	e, idx := passagesEngine(t)
	shown := func(s string) string { return s }
	lynx := []string{
		shown(passageFiles["lynx.md"][0].text),
		passageFiles["lynx.md"][1].text,
		passageFiles["lynx.md"][4].text,
		passageFiles["lynx.md"][5].text,
		passageFiles["lynx.md"][6].text,
	}
	for _, lib := range []string{"here", "u-lab"} {
		t.Run(lib, func(t *testing.T) {
			// The first search learns how the session reads the index (over
			// ssh); the rest read it so.
			passageSearch(t, e, lib, "wildcat", 0)
			before := passageSearch(t, e, lib, "wildcat", 0)
			one := passageSearch(t, e, lib, "wildcat", 1)
			if !reflect.DeepEqual(before.commands, one.commands) {
				t.Errorf("one passage sends other statements (%d and %d): %s", len(before.commands), len(one.commands), whereTheyPart(before.commands, one.commands))
			}
			for _, h := range append(before.hits, one.hits...) {
				if h.Passages != nil {
					t.Errorf("passages where none were asked for: %+v", h)
				}
			}
			b1, _ := json.Marshal(before.hits)
			b2, _ := json.Marshal(one.hits)
			if string(b1) != string(b2) {
				t.Errorf("one passage gives other hits:\n%s\n%s", b1, b2)
			}
			var files []string
			for _, h := range before.hits {
				files = append(files, h.Path)
			}
			if !slices.Equal(files, []string{"shut/ocelot.md", "lynx.md", "puma.md"}) {
				t.Fatalf("hits %q", files)
			}

			five := passageSearch(t, e, lib, "wildcat", 5)
			if len(five.commands) != len(before.commands) {
				t.Errorf("five passages took %d commands, none %d", len(five.commands), len(before.commands))
			}
			got := map[string][]string{}
			for i, h := range five.hits {
				got[h.Path] = h.Passages
				if h.Path != before.hits[i].Path || h.Snippet != before.hits[i].Snippet {
					t.Errorf("hit %d: %s %q, before %s %q", i, h.Path, h.Snippet, before.hits[i].Path, before.hits[i].Snippet)
				}
			}
			if !reflect.DeepEqual(got["lynx.md"], lynx) {
				t.Errorf("lynx passages:\n%q\nwant\n%q", got["lynx.md"], lynx)
			}
			if want := []string{passageFiles["puma.md"][0].text, passageFiles["puma.md"][1].text}; !reflect.DeepEqual(got["puma.md"], want) {
				t.Errorf("puma passages %q", got["puma.md"])
			}
			if two := passageSearch(t, e, lib, "wildcat", 2); len(two.hits) == 0 || !reflect.DeepEqual(two.hits[1].Passages, lynx[:2]) {
				t.Errorf("two passages: %+v", two.hits)
			}

			// A file with no passages by meaning gives none, and is not one
			// all of whose passages were sent.
			byName := 0
			for _, h := range passageSearch(t, e, lib, "ridge-map", 5).hits {
				if h.Path == "ridge-map.txt" {
					byName++
					if h.PassagesAll || len(h.Passages) != 0 {
						t.Errorf("ridge-map: %+v", h)
					}
				}
			}
			if byName != 1 {
				t.Errorf("ridge-map found %d times", byName)
			}
			// Past the files a walk brings passages for, a hit gives its
			// snippet and is not one all of whose passages were sent.
			was := passageFilesFor
			passageFilesFor = func(int) int { return 1 }
			few := passageSearch(t, e, lib, "wildcat", 5)
			passageFilesFor = was
			for i, h := range few.hits {
				if (i == 0) != h.PassagesAll || (i > 0 && !reflect.DeepEqual(h.Passages, []string{h.Snippet})) {
					t.Errorf("one file with passages, hit %d: %+v", i, h)
				}
			}
			if len(few.hits) != 3 || len(few.hits[0].Passages) != 1 {
				t.Errorf("one file with passages: %+v", few.hits)
			}
			// The files that bring passages are counted from the hits shown
			// (search_kb asks for 5 more): twice one hit is two files.
			libs, _, _ := e.Reg.Scope(context.Background(), []string{lib}, libraries.ViewerOf(""), "kb")
			shown := e.SearchScope(context.Background(), libs, "wildcat", 10, ScopeOpts{Semantic: true, Passages: 5, Shown: 1, Omitted: &libraries.Omissions{}})
			if len(shown) != 3 || !shown[0].PassagesAll || !shown[1].PassagesAll || shown[2].PassagesAll {
				t.Errorf("one hit shown: %+v", shown)
			}

			// A folder its account there may not open gives nothing more
			// with passages than without.
			shut := filepath.Join(idx, "shut")
			os.Chmod(shut, 0)
			defer os.Chmod(shut, 0o755)
			closed := passageSearch(t, e, lib, "wildcat", 5)
			for _, h := range closed.hits {
				if strings.HasPrefix(h.Path, "shut/") || strings.Contains(strings.Join(h.Passages, " "), "ocelot") {
					t.Errorf("the closed folder shows: %+v", h)
				}
			}
			if len(closed.hits) != 2 {
				t.Errorf("closed: %d hits", len(closed.hits))
			}
		})
	}
	// The hit's file where its computer keeps it.
	libs, _, _ := e.Reg.Scope(context.Background(), []string{"u-lab"}, libraries.ViewerOf(""), "kb")
	if where, host := e.FilePlace(libs[0], "lynx.md"); host != "me@lab-index" || !strings.HasSuffix(where, "/notes/lynx.md") {
		t.Errorf("place over ssh: %q %q", where, host)
	}
	_ = gufi.KindPassage
}
