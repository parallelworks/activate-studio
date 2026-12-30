package extdb

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

const kilnQuery = "kiln drum roller squeal"

// kilnParagraph is a paragraph of a long log about fences, about 330
// characters, holding none of kilnQuery's words.
func kilnParagraph(name string, n int) string {
	return fmt.Sprintf("Round %d of %s. The fence line along the north field was walked from the gate to the brook, "+
		"and the posts were counted again. Two wires were slack near the old oak and were pulled tight; "+
		"a gap under the lower rail was closed with stones. The sheep stayed in the far corner all morning, "+
		"and the water trough was full at noon.", n, name)
}

// kilnLong is a long log of twenty paragraphs whose meaning the index
// holds for its first four passages only. Together, its paragraph 14
// holds kilnQuery's four words in one sentence; otherwise they are spread
// over paragraphs 2, 6, 10 and 16, by chance and far apart.
func kilnLong(name string, together bool) string {
	var ps []string
	for n := 1; n <= 20; n++ {
		p := kilnParagraph(name, n)
		switch {
		case together && n == 14:
			p = "At the kiln the drum roller gave a squeal on the second shift. " + p
		case !together && n == 2:
			p = "A kiln brick lay by the gate. " + p
		case !together && n == 6:
			p = "A drum of fence wire was opened. " + p
		case !together && n == 10:
			p = "A roller blind in the hut was torn. " + p
		case !together && n == 16:
			p = "A gate hinge gave a squeal in the wind. " + p
		}
		ps = append(ps, p)
	}
	return "# Field log " + name + "\n\n" + strings.Join(ps, "\n\n") + "\n"
}

// kilnFile is a file of the kiln folder: its text, its passages as the
// index holds them, and their angle to the searched meaning.
type kilnFile struct {
	name     string
	text     string
	passages []string
	deg      float64
}

// kilnFiles is one folder: six long logs with kilnQuery's words together
// past their first four passages, whose meaning is far; one long log with
// the words by chance; one short note about the kiln, nearest by meaning;
// and twelve short notes near by meaning, from 10 to 32 degrees, with
// none of the words.
func kilnFiles() []kilnFile {
	var fs []kilnFile
	long := func(name string, together bool) {
		text := kilnLong(name, together)
		var ps []string
		for s := 0; s < 4; s++ {
			ps = append(ps, text[s*880:s*880+1000])
		}
		fs = append(fs, kilnFile{name, text, ps, 80})
	}
	for _, n := range []string{"amber", "basil", "cedar", "delta", "ember", "flint"} {
		long("long-"+n+".md", true)
	}
	long("long-spread.md", false)
	note := "Kiln drum roller squeal: the roller under the drum squeals when the kiln is hot; grease it and check the tyre."
	fs = append(fs, kilnFile{"kiln-note.md", note, []string{note}, 3})
	for i := 0; i < 12; i++ {
		text := fmt.Sprintf("Short note %d on the orchard: the pear trees were pruned and the ladder was put back in the shed.", i+1)
		fs = append(fs, kilnFile{fmt.Sprintf("short-%02d.md", i+1), text, []string{text}, float64(10 + 2*i)})
	}
	return fs
}

// kilnTree is an index of the kiln folder in the Studio's tables, or
// converted into GUFI's common tables.
func kilnTree(t *testing.T, bin string, fs []kilnFile, convert bool) (src, tree string) {
	t.Helper()
	top := t.TempDir()
	src = filepath.Join(top, "kiln")
	os.MkdirAll(filepath.Join(src, "logs"), 0o755)
	for _, f := range fs {
		os.WriteFile(filepath.Join(src, "logs", f.name), []byte(f.text), 0o644)
	}
	idx := filepath.Join(top, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree = filepath.Join(idx, "kiln")
	// gufi_sqlite3 reads its statements a line at a time.
	lines := func(s string) string { return strings.ReplaceAll(quote(s), "\n", "' || char(10) || '") }
	stmts := []string{
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES (" + quote(search.ONNXModelID) + ");",
	}
	for _, f := range fs {
		name := quote(f.name)
		stmts = append(stmts, fmt.Sprintf("INSERT INTO words SELECT inode, name, %s FROM entries WHERE name = %s;", lines(f.text), name))
		for s, p := range f.passages {
			stmts = append(stmts,
				fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, %d, %s, %s FROM entries WHERE name = %s;", s, lines(p), quote(fmt.Sprintf("%s-%d", f.name, s)), name),
				fmt.Sprintf("INSERT INTO gvec (cid, fp384) VALUES ((SELECT max(cid) FROM gchunks), X'%s');", hex.EncodeToString(planeVec(f.deg+float64(s)))))
		}
	}
	db := filepath.Join(tree, "logs", "db.db")
	cmd := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db)
	cmd.Stdin = strings.NewReader(strings.Join(stmts, "\n") + "\n")
	if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%s: %v %s", db, err, out)
	}
	if convert {
		if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(top, ".extdb"), Source: src, GufiBin: bin, Vectors: true}); err != nil {
			t.Fatal(err)
		}
	}
	return src, tree
}

// kilnEngines are the kiln folder's searches: in the Studio's tables and
// in GUFI's, here, and in GUFI's over ssh.
func kilnEngines(t *testing.T, bin string, fs []kilnFile) []struct {
	name string
	e    *search.Engine
	libs []libraries.Library
} {
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	type eng = struct {
		name string
		e    *search.Engine
		libs []libraries.Library
	}
	var out []eng
	for _, convert := range []bool{false, true} {
		_, tree := kilnTree(t, bin, fs, convert)
		e, reg := localEngine(t, bin, libraries.Def{ID: "kiln", Label: "Kiln", IndexRoot: tree})
		name := "studio"
		if convert {
			name = "gufi"
		}
		out = append(out, eng{name, e, []libraries.Library{probed(t, reg, "kiln", tree)}})
		if convert {
			no := false
			remote, libs := remoteEngineFor(t, bin, tree, func(d *libraries.UserDef) {
				d.FullText, d.Vectors, d.Ext = &no, &no, nil
				d.ExtFound = &libraries.ExtFound{Text: true, Vectors: true}
			}, 7)
			out = append(out, eng{"gufi over ssh", remote, libs})
		}
	}
	return out
}

func namesOf(hs []search.ScopedHit) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Name)
	}
	return out
}

// A long file whose searched words stand together past the passages whose
// meaning the index holds, in a folder whose nearest passages by meaning
// are of other files, has no rank by meaning for want of knowing. It came
// after short notes with a weak rank by meaning and none of the words:
// half the first ten were such notes. Now its words rank counts for its
// meaning too, so the six long logs follow the short note about the kiln,
// which keeps the lead. The long log that holds the words only by chance,
// far apart, gains nothing. In both formats, here and over ssh, with one
// passage and with five.
func TestAFileWhoseMeaningIsUnknownKeepsItsWordsRank(t *testing.T) {
	bin := convertBin(t)
	for _, c := range kilnEngines(t, bin, kilnFiles()) {
		t.Run(c.name, func(t *testing.T) {
			for _, passages := range []int{1, 5} {
				hits := c.e.SearchScope(context.Background(), c.libs, kilnQuery, 10, search.ScopeOpts{Semantic: true, Passages: passages, DeadlineMs: -1})
				got := namesOf(hits)
				if len(got) < 7 || got[0] != "kiln-note.md" {
					t.Errorf("passages %d: %v", passages, got)
					continue
				}
				for _, n := range got[1:7] {
					if !strings.HasPrefix(n, "long-") || n == "long-spread.md" {
						t.Errorf("passages %d: %s among the first seven: %v", passages, n, got)
					}
				}
			}
		})
	}
}

// A search whose words are in no file finds its files by meaning alone:
// a folder gives the ten passages nearest by meaning, where it gave three,
// so the seventh short note, at 22 degrees, is found.
func TestAParaphraseFindsTheTenNearestOfAFolder(t *testing.T) {
	bin := convertBin(t)
	for _, c := range kilnEngines(t, bin, kilnFiles()) {
		t.Run(c.name, func(t *testing.T) {
			hits := c.e.SearchScope(context.Background(), c.libs, "glimmering vellum", 10, search.ScopeOpts{Semantic: true, Passages: 1, DeadlineMs: -1})
			got := namesOf(hits)
			if len(got) != 10 || got[0] != "kiln-note.md" || got[7] != "short-07.md" {
				t.Errorf("%v", got)
			}
		})
	}
}

// In a folder of ten short files, each wholly indexed and all measured
// (the folder's limit is not reached), the walk marks no file's meaning
// unknown, not even a far one with all the words: their order stays as
// it was.
func TestShortFilesMeaningIsNeverUnknown(t *testing.T) {
	bin := convertBin(t)
	var fs []kilnFile
	for _, f := range kilnFiles() {
		if !strings.HasPrefix(f.name, "long-") && f.name < "short-09" {
			fs = append(fs, f)
		}
	}
	fs = append(fs, kilnFile{"kiln-far.md", "The kiln drum roller squeal came back.", []string{"The kiln drum roller squeal came back."}, 85})
	_, tree := kilnTree(t, bin, fs, false)
	lim := searchLimits()
	lim.VectorsPerDir = 10
	lim.External = nil
	lim.StudioText, lim.StudioVectors = true, true
	vecs := []gufi.QueryVector{{Pattern: search.ONNXModelID, Hex: strings.ToUpper(hex.EncodeToString(planeVec(0)))}}
	if got := walk(t, bin, tree, kilnQuery, lim, vecs, gufi.KindMeaningUnknown); len(got) != 0 {
		t.Errorf("marked: %v", got)
	}
	if got := walk(t, bin, tree, kilnQuery, lim, vecs, gufi.KindFTS); len(got) != 2 {
		t.Errorf("words: %v", got)
	}
}
