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

// DropVectors removes a folder's vector tables, gvec and gvecmodel. gvec
// leaves by its schema row, as its module, vec0, is gufi_sqlite3's alone;
// its shadow tables are plain tables after.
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
	names := []string{"gvecmodel"}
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
	if err := c.QueryRowContext(ctx, `SELECT count(*) FROM main.sqlite_master WHERE type = 'table' AND (name IN ('gvec', 'gchunks', 'gvecmodel') OR name LIKE 'gvec\_%' ESCAPE '\')`).Scan(&n); err != nil || n == 0 {
		return err
	}
	if err := DropVectors(ctx, c); err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, "DROP TABLE IF EXISTS main.gchunks")
	return err
}

// update brings a folder's kept tables to its passages in place, when they
// are what a pass wrote for as many passages with model: gvec as a pass
// makes it for that many, one vector for each cid, gchunks numbered 1 to
// n, and gvecmodel model alone. The gchunks rows that differ are updated;
// redo is the cids whose hash changed, whose vectors the pass rewrites.
// ok false: nothing was changed.
func (p passages) update(model string) (hs []string, redo []int64, ok bool, err error) {
	db := p.db
	n := len(p.rows)
	defs := map[string]string{}
	rs, err := db.Query("SELECT name, sql FROM sqlite_master WHERE type = 'table' AND name IN ('gvec', 'gchunks', 'gvecmodel')")
	if err != nil {
		return nil, nil, false, nil
	}
	for rs.Next() {
		var name, def string
		if rs.Scan(&name, &def) == nil {
			defs[name] = def
		}
	}
	rs.Close()
	if defs["gvec"] != "CREATE VIRTUAL TABLE gvec USING "+gvecUsing(n) || defs["gchunks"] != gchunksTable || defs["gvecmodel"] != gvecmodelTable {
		return nil, nil, false, nil
	}
	var models int
	var m sql.NullString
	if db.QueryRow("SELECT count(*), max(model) FROM gvecmodel").Scan(&models, &m) != nil || models != 1 || m.String != model {
		return nil, nil, false, nil
	}
	var count, lo, hi int64
	if db.QueryRow("SELECT count(*), min(rowid), max(rowid) FROM gvec_rowids").Scan(&count, &lo, &hi) != nil || count != int64(n) || lo != 1 || hi != int64(n) {
		return nil, nil, false, nil
	}
	type old struct {
		tinode, fname string
		seq           int
		ctext, h      string
	}
	prev := make([]old, 0, n)
	q, err := db.Query("SELECT cid, tinode, fname, seq, ctext, h FROM gchunks ORDER BY cid")
	if err != nil {
		return nil, nil, false, nil
	}
	for q.Next() {
		var cid int64
		var r old
		var tinode, fname, ctext, h sql.NullString
		var seq sql.NullInt64
		if err := q.Scan(&cid, &tinode, &fname, &seq, &ctext, &h); err != nil || cid != int64(len(prev)+1) || !tinode.Valid || !fname.Valid || !seq.Valid || !ctext.Valid || !h.Valid {
			q.Close()
			return nil, nil, false, nil
		}
		r.tinode, r.fname, r.seq, r.ctext, r.h = tinode.String, fname.String, int(seq.Int64), ctext.String, h.String
		prev = append(prev, r)
	}
	q.Close()
	if q.Err() != nil || len(prev) != n {
		return nil, nil, false, nil
	}
	var changed []int
	hs = make([]string, n)
	for j, c := range p.rows {
		hs[j] = ChunkHash(model, c.text)
		if o := prev[j]; o.tinode != c.tinode || o.fname != c.fname || o.seq != c.seq || o.ctext != c.text || o.h != hs[j] {
			changed = append(changed, j)
			if o.h != hs[j] {
				redo = append(redo, int64(j+1))
			}
		}
	}
	if len(changed) > 0 {
		tx, err := db.Begin()
		if err != nil {
			return nil, nil, false, err
		}
		st, err := tx.Prepare("UPDATE gchunks SET tinode = ?, fname = ?, seq = ?, ctext = ?, h = ? WHERE cid = ?")
		if err != nil {
			tx.Rollback()
			return nil, nil, false, err
		}
		for _, j := range changed {
			c := p.rows[j]
			if _, err := st.Exec(c.tinode, c.fname, c.seq, c.text, hs[j], j+1); err != nil {
				st.Close()
				tx.Rollback()
				return nil, nil, false, err
			}
		}
		st.Close()
		if err := tx.Commit(); err != nil {
			return nil, nil, false, err
		}
	}
	return hs, redo, true, nil
}

// vectorUpdates is the gufi_sqlite3 lines that set the vectors of a folder
// updated in place (attached as d, the cache as c) from the cache. A hash
// the cache lacks fails the folder's transaction, as vec0 takes a NULL
// vector for no change.
func vectorUpdates(redo []int64, hs []string) []string {
	lines := make([]string, 0, len(redo))
	for _, cid := range redo {
		lines = append(lines, fmt.Sprintf("UPDATE d.gvec SET fp384 = coalesce((SELECT v FROM c.emb WHERE h = %s), x'') WHERE cid = %d;", sqlStr(hs[cid-1]), cid))
	}
	return lines
}
