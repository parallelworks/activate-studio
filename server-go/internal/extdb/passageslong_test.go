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
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// In GUFI's tables too, over ssh, a long text's places cost about its
// length. Twenty-four files of about 500,000 characters, the words
// searched every few paragraphs and all of them only in each file's last
// two. Each asset's text is made again from its chunks with the words
// marked: a join of its chunks to the marked ones read every marked chunk
// for each chunk, the square of the chunks of the files found, and the
// parts were cut and ranked as in a Studio index. Five passages took over
// a hundred times as long as one, which reads no text; now about five
// times. Both are timed in the same test, so a loaded machine slows both.
func TestExtIndexLongTextsPlacesCostAboutTheirLength(t *testing.T) {
	bin := convertBin(t)
	t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
	const files, paras = 24, 1600
	top := t.TempDir()
	src := filepath.Join(top, "manuals")
	os.MkdirAll(filepath.Join(src, "physics"), 0o755)
	for i := 0; i < files; i++ {
		os.WriteFile(filepath.Join(src, "physics", fmt.Sprintf("t%02d.md", i)), []byte("x"), 0o644)
	}
	idx := filepath.Join(top, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree := filepath.Join(idx, "manuals")
	db := filepath.Join(tree, "physics", "db.db")
	run := func(stmts []string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db)
		cmd.Stdin = strings.NewReader(strings.Join(stmts, "\n") + "\n")
		if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%v %.400s", err, out)
		}
	}
	run([]string{
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES (" + quote(search.ONNXModelID) + ");",
		fmt.Sprintf(`INSERT INTO words SELECT inode, name, (WITH RECURSIVE g(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM g WHERE n < %[1]d) SELECT group_concat('Section ' || n || ' of ' || name || '. ' || CASE WHEN n > %[1]d - 2 THEN 'The valve pressure balance with drift was solved again at the end, step ' || n || '. ' WHEN (n + inode) %% 9 = 0 THEN 'The valve pressure balance is solved for the relief line at step ' || n || '. ' WHEN n %% 5 = 0 THEN 'The balance of the tank gives the value ' || n || ' here. ' ELSE 'The sample was held at ' || n || ' degrees for an hour. ' END || 'The measured rates follow the model within a few percent, and the fitted curve is close to the data of the earlier run; the remaining difference grows with the temperature and is discussed at the end of this section.', char(10) || char(10)) FROM g) FROM entries WHERE type = 'f';`, paras),
	})
	for i := 0; i < files; i++ {
		var st []string
		for s := 0; s < 4; s++ {
			st = append(st, fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT tinode, fname, %d, substr(wordf, %d, 900), '' FROM words WHERE fname = 't%02d.md';", s, s*880+1, i),
				fmt.Sprintf("INSERT INTO gvec (cid, fp384) VALUES ((SELECT max(cid) FROM gchunks), X'%s');", hex.EncodeToString(planeVec(float64((i*7+s*13)%80+5)))))
		}
		run(st)
	}
	if _, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: filepath.Join(top, ".extdb"), Source: src, GufiBin: bin, Vectors: true}); err != nil {
		t.Fatal(err)
	}
	no := false
	e, libs := remoteEngineFor(t, bin, tree, func(d *libraries.UserDef) {
		d.FullText, d.Vectors, d.Ext = &no, &no, nil
		d.ExtFound = &libraries.ExtFound{Text: true, Vectors: true}
	}, 7)
	const q = "valve pressure balance drift"
	timed := func(n int) (time.Duration, []search.ScopedHit) {
		var best time.Duration
		var hits []search.ScopedHit
		for i := 0; i < 3; i++ {
			at := time.Now()
			hits = e.SearchScope(context.Background(), libs, q, 10, search.ScopeOpts{Semantic: true, Passages: n, DeadlineMs: -1})
			if d := time.Since(at); i == 0 || d < best {
				best = d
			}
		}
		return best, hits
	}
	one, _ := timed(1)
	five, hits := timed(5)
	if len(hits) != 10 {
		t.Fatalf("%d hits", len(hits))
	}
	for _, h := range hits {
		if len(h.Passages) != 5 || !strings.Contains(h.Passages[1], "with drift was solved again at the end") {
			t.Errorf("%s: its last places are not its first: %q", h.Path, h.Passages)
		}
	}
	t.Logf("one passage %v, five %v: %.1f times", one, five, float64(five)/float64(one))
	if five > 20*one {
		t.Errorf("five passages took %v, %.0f times one (%v)", five, float64(five)/float64(one), one)
	}
}
