package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// search_kb's answer where several passages of each file were asked for:
// each file under its library's id and name, its path in the library
// and, where the Studio knows it, its full path on the computer that
// holds it (the library's own host, or the host its originals are read
// through); its passages numbered; and what falls short, said.
func TestSearchKBPassagesAnswer(t *testing.T) {
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	def := func(id, label string, src any, through any) map[string]any {
		return map[string]any{"id": id, "label": label, "transport": "ssh", "site": "ssh://me@lab-index", "destination": "me@lab-index", "existing": true,
			"resource": "", "sourceDir": "", "sourceRoot": src, "indexRoot": "/data/idx/notes", "gufiBin": "/opt/gufi/bin", "state": "ready", "vectors": true,
			"readThrough": through, "run": nil, "error": nil, "builtAt": nil, "directories": 1, "files": 1, "scheduler": nil}
	}
	b, _ := json.Marshal([]any{
		def("u-lab", "Lab notes", "/data/notes", nil),
		def("u-far", "Far notes", nil, map[string]any{"destination": "me@files-host", "port": nil, "root": "/srv/originals/notes"}),
	})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	getenv := func(string) string { return "" }
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"),
		GufiBin: filepath.Join(dir, "no-gufi"), Getenv: getenv, SSHSite: remote.SSHSite})
	e := &search.Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, IndexBase: ix, KBRoot: filepath.Join(dir, "kb"), Getenv: getenv}
	libs, _, err := reg.Scope(context.Background(), []string{"u-lab", "u-far"}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 2 {
		t.Fatalf("scope %v %v", libs, err)
	}
	words := libraries.Library{ID: "words", Label: "Word notes", Meaning: "off", SourceRoot: "/home/me/words"}
	libs = append(libs, words)
	m := &Module{Corpus: &Corpus{Reg: reg, Search: e}}
	hit := func(lib, path string, ps ...string) search.ScopedHit {
		snippet := ""
		if len(ps) > 0 {
			snippet = ps[0]
		}
		return search.ScopedHit{SearchHit: gufi.SearchHit{Path: path, Snippet: snippet, Passages: ps}, Library: search.HitLibrary{ID: lib}}
	}
	all := func(h search.ScopedHit) search.ScopedHit { h.PassagesAll = true; return h }
	out := m.passagesOutcome([]search.ScopedHit{
		hit("u-lab", "survey/lynx.md", "The lynx crossed the ridge.", "Three sightings near the creek.", "A female with two kittens."),
		all(hit("u-far", "puma.md", "A puma track by the tank.")),
		hit("words", "hare.md", "the snowshoe [hare] numbers fell"),
	}, libs, 3, true, "No matches.", "")
	// A file the walk may not have brought all of (more chunks than it
	// sends, or past the files it brings passages for) says it may have
	// more, and is not one with no more.
	far := hit("u-lab", "survey/far.md")
	far.Snippet = "A far ridge, seen once."
	marked := m.passagesOutcome([]search.ScopedHit{all(hit("u-lab", "survey/lynx.md", "The lynx crossed the ridge.", "Three sightings near the creek.")), far}, libs, 3, true, "No matches.", "")
	want := `[library Lab notes (id u-lab)] survey/lynx.md
  full path on me@lab-index: /data/notes/survey/lynx.md
  1. The lynx crossed the ridge.
  2. Three sightings near the creek.
  3. A female with two kittens.

[library Far notes (id u-far)] puma.md
  full path on me@files-host: /srv/originals/notes/puma.md
  1. A puma track by the tank.

[library Word notes (id words)] hare.md
  full path: /home/me/words/hare.md
  1. the snowshoe [hare] numbers fell
Read a hit with read_kb_file and its library.
A file with fewer than 3 passages has no more distinct ones near the search. Word notes was not searched by meaning, so its files give one passage each, from the text around the best match.`
	if out.Result != want {
		t.Fatalf("answer:\n%s\n\nwant:\n%s", out.Result, want)
	}
	wantMarked := `[library Lab notes (id u-lab)] survey/lynx.md
  full path on me@lab-index: /data/notes/survey/lynx.md
  1. The lynx crossed the ridge.
  2. Three sightings near the creek.

[library Lab notes (id u-lab)] survey/far.md
  full path on me@lab-index: /data/notes/survey/far.md
  1. A far ridge, seen once.
  (the search did not bring more passages of this file; it may have more)
Read a hit with read_kb_file and its library.
A file with fewer than 3 passages, unless marked so, has no more distinct ones near the search.`
	if marked.Result != wantMarked {
		t.Fatalf("answer:\n%s\n\nwant:\n%s", marked.Result, wantMarked)
	}
	// What the index holds of a file, where it is not all of it, is said
	// under it; a library searched by its words alone gives the places
	// with them, and a file of it with all sent is one with no more.
	long := all(hit("u-lab", "survey/long.md", "The lynx crossed the ridge.", "Three sightings near the creek."))
	long.PassagesMeaningPart = true
	big := hit("u-far", "big.md", "A puma track by the tank.", "The puma came back in spring.", "No puma since.")
	big.PassagesTextPart = true
	fox := all(hit("words", "fox.md", "The fox ran far."))
	fox.PassagesLooked = true
	parts := m.passagesOutcome([]search.ScopedHit{long, big, fox}, libs, 3, true, "No matches.", "")
	wantParts := `[library Lab notes (id u-lab)] survey/long.md
  full path on me@lab-index: /data/notes/survey/long.md
  1. The lynx crossed the ridge.
  2. Three sightings near the creek.
  (the index has the meaning of only the first part of this file; the rest was looked at for the words searched)

[library Far notes (id u-far)] big.md
  full path on me@files-host: /srv/originals/notes/big.md
  1. A puma track by the tank.
  2. The puma came back in spring.
  3. No puma since.
  (the index holds only the first part of this file's text)

[library Word notes (id words)] fox.md
  full path: /home/me/words/fox.md
  1. The fox ran far.
Read a hit with read_kb_file and its library.
A file with fewer than 3 passages has no more distinct ones near the search. Word notes was not searched by meaning, so its passages are the places in its files that hold the words searched.`
	if parts.Result != wantParts {
		t.Fatalf("answer:\n%s\n\nwant:\n%s", parts.Result, wantParts)
	}
	if out.Hits == nil || len(out.Hits.Entries) != 3 || out.Hits.Entries[0].Library != "u-lab" || out.Hits.Entries[0].Path != "survey/lynx.md" {
		t.Fatalf("rows %+v", out.Hits)
	}
	// The opened row shows each passage the model was given: the first as
	// the file's snippet, the others after it; a file with one has none.
	lynx, puma := out.Hits.Entries[0], out.Hits.Entries[1]
	if lynx.Snippet != "The lynx crossed the ridge." || len(lynx.Passages) != 2 || lynx.Passages[0] != "Three sightings near the creek." || lynx.Passages[1] != "A female with two kittens." {
		t.Errorf("lynx row %+v", lynx)
	}
	if puma.Snippet != "A puma track by the tank." || puma.Passages != nil {
		t.Errorf("puma row %+v", puma)
	}
}
