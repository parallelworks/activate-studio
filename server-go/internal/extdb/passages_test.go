package extdb

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// passagePapers are the papers of one folder, 30 passages each.
var passagePapers = []string{"alder", "birch", "cedar", "hazel", "larch", "maple", "rowan", "yew"}

// chunksOf is how many of a paper's passages have their meaning in the
// index: all, but for yew, whose meaning is of its first part.
func chunksOf(p string) int {
	if p == "yew" {
		return 3
	}
	return 30
}

// passageText is passage c of paper p.
func passageText(p string, c int) string {
	animals := []string{"lynx", "marten", "fisher", "hare", "beaver", "otter"}
	places := []string{"the north ridge", "cedar creek", "the old quarry", "spruce flats", "the east meadow"}
	return fmt.Sprintf("Paper %s, part %02d: %s counts near %s rose after visit %d of the survey season.", p, c, animals[c%len(animals)], places[c%len(places)], c+1)
}

// planeVec is a unit 384-float vector deg degrees from dimension 7 toward
// dimension 8: the query (oneVector{7}) is nearest the smallest.
func planeVec(deg float64) []byte {
	b := make([]byte, 384*4)
	r := deg * math.Pi / 180
	binary.LittleEndian.PutUint32(b[7*4:], math.Float32bits(float32(math.Cos(r))))
	binary.LittleEndian.PutUint32(b[8*4:], math.Float32bits(float32(math.Sin(r))))
	return b
}

// passagesExtTree is an index in GUFI's format alone of one folder of the
// seven papers, each with 30 passages and their vectors: the passages of
// the papers interleave by nearness, so the folder's nearest three are of
// three papers, and each paper's own nearest are its first parts.
func passagesExtTree(t *testing.T, bin string) string {
	t.Helper()
	top := t.TempDir()
	src := filepath.Join(top, "papers")
	os.MkdirAll(filepath.Join(src, "survey"), 0o755)
	for _, p := range passagePapers {
		var all []string
		for c := 0; c < 30; c++ {
			all = append(all, passageText(p, c))
		}
		os.WriteFile(filepath.Join(src, "survey", p+".txt"), []byte(strings.Join(all, "\n")), 0o644)
	}
	idx := filepath.Join(top, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree := filepath.Join(idx, "papers")
	stmts := []string{
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES (" + quote(search.ONNXModelID) + ");",
	}
	for i, p := range passagePapers {
		name := quote(p + ".txt")
		var all []string
		for c := 0; c < 30; c++ {
			all = append(all, passageText(p, c))
		}
		stmts = append(stmts, fmt.Sprintf("INSERT INTO words SELECT inode, name, %s FROM entries WHERE name = %s;", quote(strings.Join(all, " ")), name))
		for c := 0; c < chunksOf(p); c++ {
			stmts = append(stmts,
				fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, %d, %s, %s FROM entries WHERE name = %s;", c, quote(passageText(p, c)), quote(fmt.Sprintf("%s-%d", p, c)), name),
				fmt.Sprintf("INSERT INTO gvec (cid, fp384) VALUES ((SELECT max(cid) FROM gchunks), X'%s');", hex.EncodeToString(planeVec(float64(c)*3+float64(i)*0.4))))
		}
	}
	db := filepath.Join(tree, "survey", "db.db")
	cmd := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db)
	cmd.Stdin = strings.NewReader(strings.Join(stmts, "\n") + "\n")
	if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%s: %v %s", db, err, out)
	}
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true}); err != nil {
		t.Fatal(err)
	}
	if left := standInLeft(t, bin, tree); left != "" {
		t.Fatalf("the stand-in keeps the Studio's tables: %s", left)
	}
	return tree
}

// In an index in GUFI's format, here and over ssh, five passages of each
// paper are quotes of its own text, its nearest first, though the
// folder's nearest three are of three papers; a paper with the meaning of
// its first part only gives the places past it with the words searched
// next, and says so; the papers found and their order are as with
// one, and one is the search as without, statements and hits alike. Its
// ext_vectors declared cosine, or at a size vec0 cannot search, gives the
// same.
func TestExtIndexGivesFivePassagesOfEachFile(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	tree := passagesExtTree(t, bin)
	here, reg := localEngine(t, bin, libraries.Def{ID: "papers", Label: "Papers", IndexRoot: tree})
	no, first := false, []byte(nil)
	remote, libs := remoteEngineFor(t, bin, tree, func(d *libraries.UserDef) {
		d.FullText, d.Vectors, d.Ext = &no, &no, nil
		d.ExtFound = &libraries.ExtFound{Text: true, Vectors: true}
	}, 7)
	for _, c := range []struct {
		name string
		e    *search.Engine
		libs []libraries.Library
	}{{"here", here, []libraries.Library{probed(t, reg, "papers", tree)}}, {"ssh", remote, libs}} {
		t.Run(c.name, func(t *testing.T) {
			run := func(passages int) ([]search.ScopedHit, []string) {
				var hits []search.ScopedHit
				cmds := traced(t, fmt.Sprintf("%d passages", passages), func(ctx context.Context) {
					hits = c.e.SearchScope(ctx, c.libs, "survey", 10, search.ScopeOpts{Semantic: true, Passages: passages, DeadlineMs: -1})
				})
				var lines []string
				for _, cmd := range cmds {
					lines = append(lines, cmd.Command)
				}
				return hits, lines
			}
			run(0)
			none, noneCmds := run(0)
			one, oneCmds := run(1)
			if !reflect.DeepEqual(noneCmds, oneCmds) {
				t.Errorf("one passage sends other statements:\n%q\n%q", noneCmds, oneCmds)
			}
			b0, _ := json.Marshal(none)
			b1, _ := json.Marshal(one)
			if string(b0) != string(b1) {
				t.Errorf("one passage gives other hits:\n%s\n%s", b0, b1)
			}
			five, _ := run(5)
			if len(five) != len(passagePapers) || len(five) != len(one) {
				t.Fatalf("%d hits with five passages, %d with one", len(five), len(one))
			}
			for i, h := range five {
				if h.Path != one[i].Path || h.Snippet != one[i].Snippet {
					t.Errorf("hit %d: %s, with one %s", i, h.Path, one[i].Path)
				}
				p := strings.TrimSuffix(filepath.Base(h.Path), ".txt")
				if len(h.Passages) != 5 {
					t.Errorf("%s: %d passages: %q", p, len(h.Passages), h.Passages)
					continue
				}
				// The paper's nearest parts, whole, as quotes; yew's three,
				// then the places past them with the words searched, in
				// order, each grown to about 200 characters within the text
				// sent round its words.
				var want []string
				for part := 0; part < min(5, chunksOf(p)); part++ {
					want = append(want, passageText(p, part))
				}
				if len(want) == 3 {
					want = append(want, passageText(p, 3)+" "+passageText(p, 4)+" "+passageText(p, 5), passageText(p, 6)+" "+passageText(p, 7)+" "+passageText(p, 8))
				}
				if !reflect.DeepEqual(h.Passages, want) {
					t.Errorf("%s passages:\n%q\nwant\n%q", p, h.Passages, want)
				}
				// Each has more than five: yew more places with the words, the
				// others more chunks (10 of 30 were sent).
				if h.PassagesAll || h.PassagesTextPart || h.PassagesMeaningPart != (chunksOf(p) < 30) {
					t.Errorf("%s: all %v, text a part %v, meaning a part %v", p, h.PassagesAll, h.PassagesTextPart, h.PassagesMeaningPart)
				}
			}
			if c.name == "here" {
				first, _ = json.Marshal(five)
			}
		})
	}
	hereLibs := []libraries.Library{probed(t, reg, "papers", tree)}
	for _, v := range []struct{ name, size, metric string }{{"cosine", "4096", "cosine"}, {"plain", "384", "L2"}} {
		rebuildVectors(t, bin, filepath.Join(tree, "survey"), v.size, v.metric)
		got := here.SearchScope(context.Background(), hereLibs, "survey", 10, search.ScopeOpts{Semantic: true, Passages: 5, DeadlineMs: -1})
		if b, _ := json.Marshal(got); string(b) != string(first) {
			t.Errorf("ext_vectors %s gives other hits:\n%s\nwant\n%s", v.name, b, first)
		}
	}
}

// rebuildVectors declares each shard's ext_vectors in dir at size floats
// with metric, as another tool may have written it, the rows kept.
func rebuildVectors(t *testing.T, bin, dir, size, metric string) {
	t.Helper()
	shards, _ := filepath.Glob(filepath.Join(dir, "ext_*.db"))
	if len(shards) == 0 {
		t.Fatalf("no shards in %s", dir)
	}
	schema := strings.Replace(VectorsSchema, "FLOAT32[4096] distance_metric="+VectorsMetric, "FLOAT32["+size+"] distance_metric="+metric, 1)
	if schema == VectorsSchema && (size != "4096" || metric != VectorsMetric) {
		t.Fatalf("schema not changed: %s", schema)
	}
	cols := "inode, mtime, extra_info, outer_file_uuid, asset_id, embedding_id, chunk_id, vector_mechanism, vector_model_name, vector_native_dimensions, page_number, chunk_content"
	for _, s := range shards {
		sql := "CREATE TABLE temp.k AS SELECT " + cols + ", substr(embedding, 1, 1536) AS e FROM ext_vectors; DROP VIEW ext_vectors_v; DROP TABLE ext_vectors; " + schema +
			" INSERT INTO ext_vectors (" + cols + ", vector_stored_dimensions, embedding) SELECT " + cols + ", " + size + ", vec_f32(unhex(hex(e) || hex(zeroblob(" + size + " * 4 - 1536)))) FROM temp.k;"
		out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), s, sql).CombinedOutput()
		if err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s: %v %s", s, err, out)
		}
	}
}
