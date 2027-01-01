package extdb

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// A library whose vectors were written straight into GUFI's tables, as
// index-extract writes them: each vector carries its ext_bm25 chunk, of up
// to ChunkChars characters. Three long logs of two chunks, the last of
// 1,200 to 1,900 characters, with the words together, and four short
// notes: ten vectors, all measured, every file wholly indexed. Nothing is
// marked, so the order is the fusion's as it was. A last chunk of 1,000
// characters or more was taken for a text that goes on.
func TestAFileWhollyIndexedInGUFIsTablesIsNotMarked(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	var fs []kilnFile
	for i, n := range []string{"amber", "basil", "cedar"} {
		var ps []string
		for k := 1; k <= []int{10, 11, 11}[i]; k++ {
			ps = append(ps, kilnParagraph(n, k))
		}
		ps = append(ps, "At the kiln the drum roller gave a squeal on the second shift.")
		fs = append(fs, kilnFile{name: "long-" + n + ".md", text: strings.Join(ps, "\n\n") + "\n"})
	}
	for i := 0; i < 4; i++ {
		fs = append(fs, kilnFile{name: fmt.Sprintf("short-%02d.md", i+1), text: fmt.Sprintf("Short note %d on the orchard: the pear trees were pruned.", i+1)})
	}
	top := t.TempDir()
	src := filepath.Join(top, "kiln")
	os.MkdirAll(filepath.Join(src, "logs"), 0o755)
	var cases []string
	for _, f := range fs {
		os.WriteFile(filepath.Join(src, "logs", f.name), []byte(f.text), 0o644)
		cases = append(cases, fmt.Sprintf("WHEN %s THEN %s", quote(f.name), quote(f.text)))
	}
	idx := filepath.Join(top, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree := filepath.Join(idx, "kiln")
	db := filepath.Join(tree, "logs", "db.db")
	if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db, "CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf); INSERT INTO words SELECT inode, name, CASE name "+strings.Join(cases, " ")+" END FROM entries WHERE type = 'f';").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(top, ".extdb"), Source: src, GufiBin: bin}); err != nil {
		t.Fatal(err)
	}
	shards, _ := filepath.Glob(filepath.Join(tree, "logs", "ext_*.db"))
	var sv []ShardVectors
	for _, s := range shards {
		// One vector a chunk, the long logs' far, the notes' near; the
		// shard is put back as a waiting one is written.
		stmt := vecRowsTable + fmt.Sprintf(" INSERT INTO studio_vectors (%s) SELECT asset_id, outer_file_uuid, chunk_sequence, 0, 'made-up', %s, 384, CASE WHEN length(content) > 300 THEN X'%s' ELSE X'%s' END, NULL FROM ext_bm25;",
			vecRowCols, quote(search.ONNXModelID), hex.EncodeToString(planeVec(80)), hex.EncodeToString(planeVec(10)))
		if out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), s, stmt).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s: %v %s", s, err, out)
		}
		sv = append(sv, ShardVectors{Path: s, Vectors: 16})
	}
	if len(sv) == 0 {
		t.Fatal("no shard")
	}
	if err := VecShards(context.Background(), filepath.Join(bin, "gufi_sqlite3"), sv); err != nil {
		t.Fatal(err)
	}
	var lasts []string
	for _, s := range shards {
		out, _ := exec.Command(filepath.Join(bin, "gufi_sqlite3"), s, "SELECT count(*) FROM ext_vectors; SELECT length(chunk_content) FROM ext_vectors WHERE chunk_id > 0 ORDER BY 1;").CombinedOutput()
		lasts = append(lasts, strings.Fields(string(out))...)
	}
	if strings.Join(lasts, " ") != "10" && !strings.HasPrefix(strings.Join(lasts, " "), "10 ") {
		t.Fatalf("vectors and last chunks: %v", lasts)
	}
	for _, l := range lasts[1:] {
		if n, _ := strconv.Atoi(l); n < 1200 || n > 1900 {
			t.Fatalf("a last chunk of %s characters: %v", l, lasts)
		}
	}
	lim := searchLimits()
	lim.VectorsPerDir, lim.CommonOnly = 10, true
	vecs := []gufi.QueryVector{{Pattern: search.ONNXModelID, Hex: strings.ToUpper(hex.EncodeToString(planeVec(0)))}}
	if got := walk(t, bin, tree, kilnQuery, lim, vecs, gufi.KindFTS); len(got) != 3 {
		t.Fatalf("words: %v", got)
	}
	if got := walk(t, bin, tree, kilnQuery, lim, vecs, gufi.KindMeaningUnknown); len(got) != 0 {
		t.Errorf("marked: %v", got)
	}
}
