package embed

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// gchunksTable and gvecmodelTable are the tables a pass writes beside gvec,
// as SQLite keeps their definitions.
const (
	gchunksTable   = "CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT)"
	gvecmodelTable = "CREATE TABLE gvecmodel (model TEXT)"
)

// gvecUsing is gvec's module and arguments for n vectors.
func gvecUsing(n int) string {
	return fmt.Sprintf("vec0(cid INTEGER PRIMARY KEY, fp384 float[384], chunk_size=%d)", vec0ChunkSize(n))
}

// DropVectors removes a folder's vector tables: gvec, gvecmodel and the
// endpoint models' studio_vectors. gvec leaves by its schema row, as its
// module, vec0, is gufi_sqlite3's alone; its shadow tables are plain
// tables after.
func DropVectors(ctx context.Context, c *sql.Conn) error {
	exec := func(q string) error {
		_, err := c.ExecContext(ctx, q)
		return err
	}
	if err := exec("PRAGMA writable_schema=ON"); err != nil {
		return err
	}
	if err := exec("DELETE FROM main.sqlite_master WHERE type = 'table' AND name = 'gvec'"); err != nil {
		exec("PRAGMA writable_schema=RESET")
		return err
	}
	if err := exec("PRAGMA writable_schema=RESET"); err != nil {
		return err
	}
	rs, err := c.QueryContext(ctx, `SELECT name FROM main.sqlite_master WHERE type = 'table' AND name LIKE 'gvec\_%' ESCAPE '\'`)
	if err != nil {
		return err
	}
	names := []string{"gvecmodel", "studio_vectors"}
	for rs.Next() {
		var n string
		if err := rs.Scan(&n); err != nil {
			rs.Close()
			return err
		}
		names = append(names, n)
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		return err
	}
	for _, n := range names {
		if err := exec(`DROP TABLE IF EXISTS main."` + strings.ReplaceAll(n, `"`, `""`) + `"`); err != nil {
			return err
		}
	}
	return nil
}

// dropAll removes a folder's passages and vectors, as a folder with no
// passages has none.
func dropAll(db *sql.DB) error {
	ctx := context.Background()
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	var n int
	if err := c.QueryRowContext(ctx, `SELECT count(*) FROM main.sqlite_master WHERE type = 'table' AND (name IN ('gvec', 'gchunks', 'gvecmodel', 'studio_vectors') OR name LIKE 'gvec\_%' ESCAPE '\')`).Scan(&n); err != nil || n == 0 {
		return err
	}
	if err := DropVectors(ctx, c); err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, "DROP TABLE IF EXISTS main.gchunks")
	return err
}

// ForgetPassages clears the hash of tx's gchunks rows of the files names:
// the words they were cut from are gone, so a sync's pass cuts those files
// again rather than keep their passages (PassOptions.PreviousVectors).
func ForgetPassages(tx *sql.Tx, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if ok, err := hasPassages(tx); !ok || err != nil {
		return err
	}
	for len(names) > 0 {
		batch := names[:min(len(names), 500)]
		names = names[len(batch):]
		args := make([]any, len(batch))
		for i, n := range batch {
			args[i] = n
		}
		if _, err := tx.Exec("UPDATE main.gchunks SET h = NULL WHERE h IS NOT NULL AND fname IN (?"+strings.Repeat(", ?", len(batch)-1)+")", args...); err != nil {
			return err
		}
	}
	return nil
}

// ForgetAllPassages is ForgetPassages for every file, where all of the
// folder's words are written anew.
func ForgetAllPassages(tx *sql.Tx) error {
	if ok, err := hasPassages(tx); !ok || err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE main.gchunks SET h = NULL WHERE h IS NOT NULL")
	return err
}

func hasPassages(tx *sql.Tx) (bool, error) {
	var n int
	err := tx.QueryRow("SELECT count(*) FROM main.sqlite_master WHERE type = 'table' AND name = 'gchunks'").Scan(&n)
	return n > 0, err
}

// prevRow is a gchunks row a sync's folder kept.
type prevRow struct {
	cid                     int64
	tinode, fname, ctext, h sql.NullString
	seq                     sql.NullInt64
}

// readPrevious is db's gchunks rows in cid order, where its gchunks is a
// pass's; nil where not.
func readPrevious(db *sql.DB) []prevRow {
	var def string
	if db.QueryRow("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'gchunks'").Scan(&def) != nil || def != gchunksTable {
		return nil
	}
	q, err := db.Query("SELECT cid, tinode, fname, seq, ctext, h FROM gchunks ORDER BY cid")
	if err != nil {
		return nil
	}
	defer q.Close()
	var out []prevRow
	for q.Next() {
		var r prevRow
		if q.Scan(&r.cid, &r.tinode, &r.fname, &r.seq, &r.ctext, &r.h) != nil {
			return nil
		}
		out = append(out, r)
	}
	if q.Err() != nil {
		return nil
	}
	return out
}

// update brings a folder's kept tables to its passages in place, when they
// are what a pass wrote for the m passages it had with model (gchunks,
// p.prev, numbered 1 to m, one vector for each, gvecmodel model alone) and
// a pass for the n it has now would define gvec alike and fill as many
// vec0 chunks, and at most a third of the cids need a vector set. The
// gchunks rows that differ are updated, those past m added and those past
// n removed; redo is the cids whose vectors the pass writes (a hash
// changed, or the cid is new) and old is m. ok false: nothing was changed.
func (p passages) update(model string) (hs []string, redo []int64, old int, ok bool, err error) {
	db := p.db
	n := len(p.rows)
	defs := map[string]string{}
	rs, err := db.Query("SELECT name, sql FROM sqlite_master WHERE type = 'table' AND name IN ('gvec', 'gchunks', 'gvecmodel')")
	if err != nil {
		return nil, nil, 0, false, nil
	}
	for rs.Next() {
		var name, def string
		if rs.Scan(&name, &def) == nil {
			defs[name] = def
		}
	}
	rs.Close()
	if defs["gvec"] != "CREATE VIRTUAL TABLE gvec USING "+gvecUsing(n) || defs["gchunks"] != gchunksTable || defs["gvecmodel"] != gvecmodelTable {
		return nil, nil, 0, false, nil
	}
	var models int
	var m sql.NullString
	if db.QueryRow("SELECT count(*), max(model) FROM gvecmodel").Scan(&models, &m) != nil || models != 1 || m.String != model {
		return nil, nil, 0, false, nil
	}
	var count, lo, hi int64
	if db.QueryRow("SELECT count(*), min(rowid), max(rowid) FROM gvec_rowids").Scan(&count, &lo, &hi) != nil || count < 1 || lo != 1 || hi != count {
		return nil, nil, 0, false, nil
	}
	old = int(count)
	// vec0 puts a new vector in the latest chunk's first free slot, and
	// drops a chunk it empties: in as many chunks, with the last cid in the
	// last chunk's slot a pass gives it, the cids past m take the slots a
	// pass gives them, and removing those past n empties no chunk.
	cs := vec0ChunkSize(n)
	var chunks, lastChunk, slotChunk, slot int64
	if (old+cs-1)/cs != (n+cs-1)/cs ||
		db.QueryRow("SELECT count(*), max(chunk_id) FROM gvec_chunks").Scan(&chunks, &lastChunk) != nil || chunks != int64((old+cs-1)/cs) ||
		db.QueryRow("SELECT chunk_id, chunk_offset FROM gvec_rowids WHERE rowid = ?", old).Scan(&slotChunk, &slot) != nil || slotChunk != lastChunk || slot != int64((old-1)%cs) {
		return nil, nil, 0, false, nil
	}
	prev := p.prev
	if len(prev) != old {
		return nil, nil, 0, false, nil
	}
	for j, o := range prev {
		if o.cid != int64(j+1) || !o.tinode.Valid || !o.fname.Valid || !o.seq.Valid || !o.ctext.Valid {
			return nil, nil, 0, false, nil
		}
	}
	var changed []int
	hs = make([]string, n)
	for j, c := range p.rows {
		hs[j] = ChunkHash(model, p.win, c.text)
		if j >= old {
			redo = append(redo, int64(j+1))
			continue
		}
		o := prev[j]
		// A passage whose words were replaced has no hash; its vector is
		// still that of its text.
		was := o.h.String
		if !o.h.Valid {
			was = ChunkHash(model, p.win, o.ctext.String)
		}
		if !o.h.Valid || o.tinode.String != c.tinode || o.fname.String != c.fname || int(o.seq.Int64) != c.seq || o.ctext.String != c.text || was != hs[j] {
			changed = append(changed, j)
			if was != hs[j] {
				redo = append(redo, int64(j+1))
			}
		}
	}
	// Setting vectors one by one costs more than writing them whole well
	// before all are set, as when a file added or removed near the front
	// moves every passage after it to another cid (kb-flat's 1,800: all in
	// place 177 ms, whole 110, a few in place 60).
	if 3*len(redo) > n {
		return nil, nil, 0, false, nil
	}
	if len(changed) > 0 || n != old {
		tx, err := db.Begin()
		if err != nil {
			return nil, nil, 0, false, err
		}
		fail := func(err error) ([]string, []int64, int, bool, error) {
			tx.Rollback()
			return nil, nil, 0, false, err
		}
		st, err := tx.Prepare("UPDATE gchunks SET tinode = ?, fname = ?, seq = ?, ctext = ?, h = ? WHERE cid = ?")
		if err != nil {
			return fail(err)
		}
		for _, j := range changed {
			c := p.rows[j]
			if _, err := st.Exec(c.tinode, c.fname, c.seq, c.text, hs[j], j+1); err != nil {
				st.Close()
				return fail(err)
			}
		}
		st.Close()
		if n > old {
			st, err := tx.Prepare("INSERT INTO gchunks (cid, tinode, fname, seq, ctext, h) VALUES (?, ?, ?, ?, ?, ?)")
			if err != nil {
				return fail(err)
			}
			for j := old; j < n; j++ {
				c := p.rows[j]
				if _, err := st.Exec(j+1, c.tinode, c.fname, c.seq, c.text, hs[j]); err != nil {
					st.Close()
					return fail(err)
				}
			}
			st.Close()
		}
		if _, err := tx.Exec("DELETE FROM gchunks WHERE cid > ?", n); err != nil {
			return fail(err)
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, 0, false, err
		}
	}
	return hs, redo, old, true, nil
}

// vectorUpdates is the gufi_sqlite3 lines that bring the vectors of a
// folder updated in place (attached as d, the cache as c) from the old
// passages it had to its len(hs): the cids past len(hs) removed, those of
// redo (ascending) set or, past old, added from the cache. A hash the cache
// lacks fails the folder's transaction, as vec0 takes a NULL vector for no
// change. vec0's rowids table counts its rowids up as a pass's would end.
func vectorUpdates(redo []int64, hs []string, old int) []string {
	n := len(hs)
	lines := make([]string, 0, len(redo)+max(0, old-n)+1)
	for cid := old; cid > n; cid-- {
		lines = append(lines, fmt.Sprintf("DELETE FROM d.gvec WHERE cid = %d;", cid))
	}
	for _, cid := range redo {
		v := fmt.Sprintf("coalesce((SELECT v FROM c.emb WHERE h = %s), x'')", sqlStr(hs[cid-1]))
		if cid > int64(old) {
			lines = append(lines, fmt.Sprintf("INSERT INTO d.gvec(cid, fp384) VALUES (%d, %s);", cid, v))
		} else {
			lines = append(lines, fmt.Sprintf("UPDATE d.gvec SET fp384 = %s WHERE cid = %d;", v, cid))
		}
	}
	if old > n {
		lines = append(lines, fmt.Sprintf("UPDATE d.sqlite_sequence SET seq = %d WHERE name = 'gvec_rowids';", n))
	}
	return lines
}
