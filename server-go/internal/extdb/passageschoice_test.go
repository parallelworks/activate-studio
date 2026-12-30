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

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// valveParagraphs is a long file of sixteen paragraphs: twelve of a belt,
// which hold none of the words searched, then four of a valve; its header
// holds one of them.
func valveParagraphs() (header string, ps []string) {
	for n := 1; n <= 12; n++ {
		ps = append(ps, fmt.Sprintf("B-%d. The conveyor belt was walked at the drive pulley during the first round. "+
			"The fitter wrote \"tracking %d mm off, steady\" on the card, and the day crew said the sound was the same as on Monday. "+
			"Note %d of the belt file: no action, look again on the next round.", n, n+2, n))
	}
	for n := 13; n <= 16; n++ {
		ps = append(ps, fmt.Sprintf("B-%d. Packing leak at the valve stem was found late, on the second walk, from the yard side of the plant. "+
			"Leak at the stem grew with the line pressure; the bonnet was warm, and the stem showed a scratch. "+
			"Late note %d: the packing leak at the valve stem must be fixed before the restart.", n, n))
	}
	return "# Belt and valve log", ps
}

// valveExtTree is an index in GUFI's format alone of the valve file, with
// the meaning of its first four paragraphs only, the second nearest.
func valveExtTree(t *testing.T, bin string) (tree, text string) {
	t.Helper()
	header, ps := valveParagraphs()
	text = header + "\n\n" + strings.Join(ps, "\n\n") + "\n"
	top := t.TempDir()
	src := filepath.Join(top, "logs")
	os.MkdirAll(filepath.Join(src, "plant"), 0o755)
	os.WriteFile(filepath.Join(src, "plant", "valve-late.md"), []byte(text), 0o644)
	idx := filepath.Join(top, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree = filepath.Join(idx, "logs")
	name := quote("valve-late.md")
	// gufi_sqlite3 reads its statements a line at a time.
	lines := func(s string) string { return strings.ReplaceAll(quote(s), "\n", "' || char(10) || '") }
	stmts := []string{
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES (" + quote(search.ONNXModelID) + ");",
		fmt.Sprintf("INSERT INTO words SELECT inode, name, %s FROM entries WHERE name = %s;", lines(text), name),
	}
	for c, deg := range []float64{30, 10, 20, 40} {
		chunk := ps[c]
		if c == 0 {
			chunk = header + "\n\n" + chunk
		}
		stmts = append(stmts,
			fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT inode, name, %d, %s, %s FROM entries WHERE name = %s;", c, lines(chunk), quote(fmt.Sprintf("v-%d", c)), name),
			fmt.Sprintf("INSERT INTO gvec (cid, fp384) VALUES ((SELECT max(cid) FROM gchunks), X'%s');", hex.EncodeToString(planeVec(deg))))
	}
	db := filepath.Join(tree, "plant", "db.db")
	cmd := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db)
	cmd.Stdin = strings.NewReader(strings.Join(stmts, "\n") + "\n")
	if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Fatalf("%s: %v %s", db, err, out)
	}
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true}); err != nil {
		t.Fatal(err)
	}
	return tree, text
}

// In an index in GUFI's format, here and over ssh, a long file whose
// words searched are only past its vectors gives the places that hold
// them, each begun at its sentence, before any passage by meaning, even
// its nearest; past its four late places, its header, which holds one of
// the words, before passages by meaning that hold none. One passage is
// the search as before.
func TestExtIndexGivesALongFilesLaterPlacesWithTheWords(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	tree, text := valveExtTree(t, bin)
	here, reg := localEngine(t, bin, libraries.Def{ID: "logs", Label: "Logs", IndexRoot: tree})
	no := false
	remote, libs := remoteEngineFor(t, bin, tree, func(d *libraries.UserDef) {
		d.FullText, d.Vectors, d.Ext = &no, &no, nil
		d.ExtFound = &libraries.ExtFound{Text: true, Vectors: true}
	}, 7)
	flat := strings.Join(strings.Fields(text), " ")
	late := strings.Index(flat, "B-13.")
	const q = "packing leak at the valve stem"
	for _, c := range []struct {
		name string
		e    *search.Engine
		libs []libraries.Library
	}{{"here", here, []libraries.Library{probed(t, reg, "logs", tree)}}, {"ssh", remote, libs}} {
		t.Run(c.name, func(t *testing.T) {
			run := func(passages int) []search.ScopedHit {
				return c.e.SearchScope(context.Background(), c.libs, q, 10, search.ScopeOpts{Semantic: true, Passages: passages, DeadlineMs: -1})
			}
			run(0)
			if one := run(1); len(one) != 1 || one[0].Passages != nil {
				t.Fatalf("one passage: %+v", one)
			}
			for _, n := range []int{2, 3, 5} {
				hits := run(n)
				if len(hits) != 1 || len(hits[0].Passages) != n {
					t.Errorf("%d passages: %+v", n, hits)
					continue
				}
				got := hits[0].Passages
				if n == 5 {
					if !strings.HasPrefix(got[4], "# Belt and valve log") {
						t.Errorf("5 passages: the fifth is not the header: %q", got[4])
					}
					got = got[:4]
				}
				for _, p := range got {
					at := strings.Index(flat, p)
					if at < late || !strings.Contains(p, "stem") || !strings.ContainsAny(strings.TrimRight(flat[:at], " ")[at-2:], ".:") {
						t.Errorf("%d passages: not a late place begun at its sentence: %q", n, p)
					}
				}
				if hits[0].PassagesAll {
					t.Errorf("%d passages: said to have no more", n)
				}
			}
		})
	}
}
