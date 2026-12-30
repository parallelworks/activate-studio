package search

import (
	"encoding/hex"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A long text's places cost about its length. Twelve files of about
// 500,000 characters (the Studio keeps 500,000 of a file), the words
// searched every few paragraphs, and all of them only in each file's last
// two: those are its first places, after its nearest chunk. Cutting each
// part from the whole text and ranking every part with its text made the
// walk with five passages take over a hundred times as long as with one,
// which reads no places; cut in blocks, with only the parts' numbers
// ranked, it takes about five times as long. Both are timed in the same
// test, so a loaded machine slows both.
func TestALongTextsPlacesCostAboutItsLength(t *testing.T) {
	const files, paras = 12, 1600
	fs := map[string]passageFile{}
	for i := 0; i < files; i++ {
		fs[fmt.Sprintf("manuals/t%02d.md", i)] = passageFile{fmt.Sprintf("start %d", i), nil}
	}
	e, idx := passagesEngineOf(t, fs)
	db := filepath.Join(idx, "manuals", "db.db")
	run := func(s string) {
		t.Helper()
		if b, err := exec.Command(filepath.Join(realGufi, "gufi_sqlite3"), db, s).CombinedOutput(); err != nil || strings.Contains(string(b), "Error") {
			t.Fatalf("%v %.400s", err, b)
		}
	}
	run("DELETE FROM words;")
	run(fmt.Sprintf(`INSERT INTO words SELECT inode, name, (WITH RECURSIVE g(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM g WHERE n < %[1]d) SELECT group_concat('Section ' || n || ' of ' || name || '. ' || CASE WHEN n > %[1]d - 2 THEN 'The valve pressure balance with drift was solved again at the end, step ' || n || '. ' WHEN (n + inode) %% 9 = 0 THEN 'The valve pressure balance is solved for the relief line at step ' || n || '. ' WHEN n %% 5 = 0 THEN 'The balance of the tank gives the value ' || n || ' here. ' ELSE 'The sample was held at ' || n || ' degrees for an hour. ' END || 'The measured rates follow the model within a few percent, and the fitted curve is close to the data of the earlier run; the remaining difference grows with the temperature and is discussed at the end of this section.', char(10) || char(10)) FROM g) FROM entries WHERE type = 'f';`, paras))
	var st []string
	for i := 0; i < files; i++ {
		for s := 0; s < 4; s++ {
			st = append(st, fmt.Sprintf("INSERT INTO gchunks (tinode, fname, seq, ctext, h) SELECT tinode, fname, %d, substr(wordf, %d, 900), '' FROM words WHERE fname = 't%02d.md'; INSERT INTO gvec (cid, fp384) VALUES ((SELECT max(cid) FROM gchunks), X'%s');", s, s*880+1, i, hex.EncodeToString(angled(float64((i*7+s*13)%80+5)))))
		}
		run(strings.Join(st, "\n"))
		st = nil
	}
	e.Reg.Probe(t.Context(), idx)
	e.Reg.CountedForTests()
	const q = "valve pressure balance drift"
	timed := func(n int) (time.Duration, passageRun) {
		var best time.Duration
		var r passageRun
		for i := 0; i < 3; i++ {
			at := time.Now()
			r = passageSearch(t, e, "here", q, n)
			if d := time.Since(at); i == 0 || d < best {
				best = d
			}
		}
		return best, r
	}
	one, _ := timed(1)
	five, r := timed(5)
	if len(r.hits) != 10 {
		t.Fatalf("%d hits", len(r.hits))
	}
	for _, h := range r.hits {
		if len(h.Passages) != 5 || !strings.Contains(h.Passages[1], "with drift was solved again at the end") {
			t.Errorf("%s: its last places are not its first: %q", h.Path, h.Passages)
		}
	}
	t.Logf("one passage %v, five %v: %.1f times", one, five, float64(five)/float64(one))
	if five > 20*one {
		t.Errorf("five passages took %v, %.0f times one (%v)", five, float64(five)/float64(one), one)
	}
}
