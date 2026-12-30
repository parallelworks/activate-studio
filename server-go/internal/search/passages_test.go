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

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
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

// lynxVisit is one paragraph of the long lynx file: the words searched
// in its first and last sentences, and the same phrases in every one.
func lynxVisit(n int) string {
	places := []string{"northern ridge", "beaver pond", "old logging road", "spruce stand", "ranger station", "frozen creek", "eastern slope"}
	return fmt.Sprintf("Visit %d. A wildcat was seen at the %s, again, after the thaw. The warden wrote \"tracks %d metres apart, fresh\" in the log, and the guide said \"keep watching it, the cat is close to the camp\". "+
		"Tracks near the creek rose with the snow depth, fell when the path was cleared, and the trail showed claw marks, fur, and a thin line of scat. "+
		"Note %d of the lynx file: the wildcat stayed within 50 metres of the hide, but \"within\" is not \"safe\", as the report says.", n, places[n%len(places)], 3*n, n)
}

// lynxText is a long file, as the tester's longest: 14 visits, the last
// a copy of the one before (a repeat of a passage), past what its four
// chunks cover.
var lynxText = func() string {
	var ps []string
	for n := 1; n <= 13; n++ {
		ps = append(ps, lynxVisit(n))
	}
	ps = append(ps, lynxVisit(13))
	return "# Wildcat report\n\n" + strings.Join(ps, "\n\n") + "\n"
}()

// passageFile is a file of the passages index: its text and the angle of
// each of its chunks to the query, nearest first; its chunks are cut as
// the index cuts them, at the step of the tester's index, at most as many
// as it has angles.
type passageFile struct {
	text string
	degs []float64
}

// lynxStep is the step of the tester's chunks.
const lynxStep = 880

var passageFiles = map[string]passageFile{
	"lynx.md": {lynxText, []float64{10, 20, 30, 40}},
	// Fewer than asked: the words searched twice, in one chunk.
	"puma.md": {"A wildcat track was found near the water tank on the eastern slope after the spring rain had stopped. " +
		"The road works began at the foot of the valley that summer, and the crews left in the autumn. No wildcat has been seen there since.\n", []float64{15}},
	"shut/ocelot.md": {"An ocelot was reported in the closed study area, which only the field team may enter in the season.\n", []float64{5}},
}

// chunksOf is a file's chunks as the index keeps them.
func chunksOf(f passageFile) []string {
	return embed.ChunkStep(f.text, lynxStep, len(f.degs))
}

// passagesIndex is a GUFI index of passageFiles with the Studio's words
// and its passages by meaning (gvec), as a build with meaning leaves it.
func passagesIndex(t *testing.T) (src, idx string) {
	t.Helper()
	return passagesIndexOf(t, passageFiles)
}

// passagesIndexOf is passagesIndex of files.
func passagesIndexOf(t *testing.T, passageFiles map[string]passageFile) (src, idx string) {
	t.Helper()
	if out, err := exec.Command(filepath.Join(realGufi, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skip("no gufi_sqlite3 with sqlite-vec")
	}
	top := t.TempDir()
	src = filepath.Join(top, "notes")
	for name, f := range passageFiles {
		write(t, filepath.Join(src, name), 0)
		os.WriteFile(filepath.Join(src, name), []byte(f.text), 0o644)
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
	dirs := []string{}
	for name := range passageFiles {
		if !slices.Contains(dirs, filepath.Dir(name)) {
			dirs = append(dirs, filepath.Dir(name))
		}
	}
	for _, dir := range dirs {
		stmts := []string{
			"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
			"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
			"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES (" + q(ONNXModelID) + ");",
		}
		for name, f := range passageFiles {
			if filepath.Dir(name) != dir {
				continue
			}
			base := filepath.Base(name)
			stmts = append(stmts, fmt.Sprintf("INSERT INTO words SELECT inode, name, %s FROM entries WHERE name = %s;", q(f.text), q(base)))
			for seq, c := range chunksOf(f) {
				stmts = append(stmts,
					fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, %d, %s, '' FROM entries WHERE name = %s;", seq, q(c), q(base)),
					fmt.Sprintf("INSERT INTO gvec (cid, fp384) VALUES ((SELECT max(cid) FROM gchunks), X'%s');", hex.EncodeToString(angled(f.degs[seq]))))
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
	return passagesEngineOf(t, passageFiles)
}

// passagesEngineOf is passagesEngine of files.
func passagesEngineOf(t *testing.T, files map[string]passageFile) (*Engine, string) {
	t.Helper()
	e := vtEngine(t)
	src, idx := passagesIndexOf(t, files)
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

// isQuote fails where a passage is not the file's own words: as they
// stand in it (spaces aside), from a whole word to a whole word, with no
// brackets or "…" put in, and no two alike.
func isQuote(t *testing.T, name, text string, passages []string) {
	t.Helper()
	flat := strings.Join(strings.Fields(text), " ")
	seen := map[string]bool{}
	for i, p := range passages {
		at := strings.Index(flat, p)
		end := at + len(p)
		switch {
		case at < 0:
			t.Errorf("%s passage %d is not in its text: %q", name, i+1, p)
		case at > 0 && wordByte(flat[at-1]) && wordByte(flat[at]), end < len(flat) && wordByte(flat[end-1]) && wordByte(flat[end]):
			t.Errorf("%s passage %d cuts a word: %q", name, i+1, p)
		case strings.ContainsAny(p, "[]…"):
			t.Errorf("%s passage %d has marks: %q", name, i+1, p)
		case seen[strings.ToLower(p)]:
			t.Errorf("%s passage %d is one before it: %q", name, i+1, p)
		}
		seen[strings.ToLower(p)] = true
	}
}

func wordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// coveredTo is where the chunks of the file end in its text, spaces as
// one.
func coveredTo(f passageFile) int {
	cs := chunksOf(f)
	last := cs[len(cs)-1]
	flat := strings.Join(strings.Fields(f.text), " ")
	return strings.Index(flat, strings.Join(strings.Fields(last), " ")) + len(strings.Join(strings.Fields(last), " "))
}

// Several passages of each file, in the one walk, here and over ssh, as
// quotes of its text: the nearest chunks first, each as the sentences
// that hold the words searched, then the places with those words past
// what the chunks cover; neighbouring chunks are two passages, and two
// places with the same words one. As many as asked or as the file has;
// none asked for, or one, is the search as before, statements, hits and
// snippets alike.
func TestSearchGivesSeveralPassagesOfEachFile(t *testing.T) {
	e, idx := passagesEngine(t)
	lynx, puma := passageFiles["lynx.md"], passageFiles["puma.md"]
	if len(lynx.text) < 3*coveredTo(lynx)/2 || len(chunksOf(lynx)) != 4 {
		t.Fatalf("the long file is %d characters, its chunks cover %d", len(lynx.text), coveredTo(lynx))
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
			if !slices.Equal(files, []string{"lynx.md", "puma.md", "shut/ocelot.md"}) {
				t.Fatalf("hits %q", files)
			}
			// The plain search keeps its brackets.
			if !strings.Contains(before.hits[0].Snippet, "[wildcat]") {
				t.Errorf("snippet %q", before.hits[0].Snippet)
			}

			five := passageSearch(t, e, lib, "wildcat", 5)
			if len(five.commands) != len(before.commands) {
				t.Errorf("five passages took %d commands, none %d", len(five.commands), len(before.commands))
			}
			got := map[string]ScopedHit{}
			for i, h := range five.hits {
				got[h.Path] = h
				if h.Path != before.hits[i].Path || h.Snippet != before.hits[i].Snippet {
					t.Errorf("hit %d: %s %q, before %s %q", i, h.Path, h.Snippet, before.hits[i].Path, before.hits[i].Snippet)
				}
				isQuote(t, h.Path, passageFiles[h.Path].text, h.Passages)
			}
			// The long file: its four chunks, nearest first, each the
			// sentences of it with the words searched, then a place past
			// them (it ends past them). Its meaning is of its first part
			// only.
			l := got["lynx.md"]
			flat := strings.Join(strings.Fields(lynx.text), " ")
			note := func(n int) string {
				return fmt.Sprintf("Note %d of the lynx file: the wildcat stayed within 50 metres of the hide, but \"within\" is not \"safe\", as the report says.", n)
			}
			want := []string{
				"Visit 1. A wildcat was seen at the beaver pond, again, after the thaw. The warden wrote \"tracks 3 metres apart, fresh\" in the log, and the guide said \"keep watching it, the cat is close to the camp\".",
				"Visit 3. A wildcat was seen at the spruce stand, again, after the thaw. The warden wrote \"tracks 9 metres apart, fresh\" in the log, and the guide said \"keep watching it, the cat is close to the camp\".",
				note(4),
				note(6),
				"Tracks near the creek rose with the snow depth, fell when the path was cleared, and the trail showed claw marks, fur, and a thin line of scat. " + note(8),
			}
			if !reflect.DeepEqual(l.Passages, want) {
				t.Errorf("lynx passages:\n%q\nwant\n%q", l.Passages, want)
			}
			// Ten: places past the chunks, each with the words searched.
			ten := passageSearch(t, e, lib, "wildcat", 10).hits[0]
			isQuote(t, "lynx.md", lynx.text, ten.Passages)
			past := 0
			for _, p := range ten.Passages {
				if strings.Index(flat, p)+len(p) > coveredTo(lynx) {
					past++
					if !strings.Contains(p, "wildcat") {
						t.Errorf("a place past the chunks without the words searched: %q", p)
					}
				}
			}
			if len(ten.Passages) != 10 || past < 4 || !slices.Equal(ten.Passages[:5], l.Passages) {
				t.Errorf("ten lynx passages, %d past the chunks: %q", past, ten.Passages)
			}
			// Fewer than asked: the short file whole, once, and no more.
			if p := got["puma.md"]; !reflect.DeepEqual(p.Passages, []string{strings.TrimSpace(puma.text)}) || !p.PassagesAll || p.PassagesMeaningPart || p.PassagesTextPart {
				t.Errorf("puma: %+v", p.SearchHit)
			}
			if two := passageSearch(t, e, lib, "wildcat", 2); len(two.hits) == 0 || !reflect.DeepEqual(two.hits[0].Passages, l.Passages[:2]) {
				t.Errorf("two passages: %+v", two.hits)
			}

			// A file with no passages by meaning or words gives none, and is
			// not one all of whose passages were sent.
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
			// snippet as a quote and is not one all of whose passages were
			// sent; the long file has more than the five it gives.
			was := passageFilesFor
			passageFilesFor = func(int) int { return 1 }
			few := passageSearch(t, e, lib, "wildcat", 5)
			passageFilesFor = was
			for i, h := range few.hits {
				if h.PassagesAll || (i > 0 && !reflect.DeepEqual(h.Passages, []string{gufi.QuoteOfSnippet(h.Snippet)})) {
					t.Errorf("one file with passages, hit %d: %+v", i, h)
				}
				isQuote(t, h.Path, passageFiles[h.Path].text, h.Passages)
			}
			if len(few.hits) != 3 || len(few.hits[0].Passages) != 5 {
				t.Errorf("one file with passages: %+v", few.hits)
			}
			// The files that bring passages are counted from the hits shown
			// (search_kb asks for 5 more): twice one hit is two files.
			libs, _, _ := e.Reg.Scope(context.Background(), []string{lib}, libraries.ViewerOf(""), "kb")
			shown := e.SearchScope(context.Background(), libs, "wildcat", 10, ScopeOpts{Semantic: true, Passages: 5, Shown: 1, Omitted: &libraries.Omissions{}})
			if len(shown) != 3 || shown[0].PassagesAll || len(shown[0].Passages) != 5 || !shown[1].PassagesAll || shown[2].PassagesAll {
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

// A search with no meaning (no query vector here) gives each file the
// places in its text with the words searched, in order, as quotes, and a
// file all of whose places were sent is one with no more.
func TestAWordsSearchGivesThePlacesWithTheWords(t *testing.T) {
	e, _ := passagesEngine(t)
	e.Embed = nil
	for _, lib := range []string{"here", "u-lab"} {
		t.Run(lib, func(t *testing.T) {
			got := map[string]ScopedHit{}
			for _, h := range passageSearch(t, e, lib, "wildcat", 5).hits {
				got[h.Path] = h
				isQuote(t, h.Path, passageFiles[h.Path].text, h.Passages)
			}
			l := got["lynx.md"]
			// Five of its places with the words, and more left.
			if len(l.Passages) != 5 || !l.PassagesLooked || l.PassagesAll || !strings.HasPrefix(l.Passages[0], "# Wildcat report Visit 1. A wildcat") {
				t.Errorf("lynx: %+v", l.SearchHit)
			}
			for _, p := range l.Passages {
				if !strings.Contains(p, "wildcat") {
					t.Errorf("a place without the words searched: %q", p)
				}
			}
			if p := got["puma.md"]; !reflect.DeepEqual(p.Passages, []string{strings.TrimSpace(passageFiles["puma.md"].text)}) || !p.PassagesAll {
				t.Errorf("puma: %+v", p.SearchHit)
			}
		})
	}
}
