package extdb

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// Inodes are kept in GUFI's common schema as GUFI keeps them in its
// index: the unsigned number as decimal text (GUFI main, December 2026).
// SQLite has no unsigned integer, and an INTEGER column turns a number
// above 2^63-1 into floating point, so neighbouring inodes collide. The
// Studio writes text in every table that holds an inode (ext_assets,
// ext_bm25, ext_vectors, studio_extract_files) and reads both: the text,
// and the integers of a db written before (by an earlier Studio, or by
// an earlier index-extract that a site's administrators ran).

// InodeArg is an inode as a statement binds it: its unsigned decimal
// text.
func InodeArg(n uint64) string { return strconv.FormatUint(n, 10) }

// InodeOf reads an inode from a column of an index or of a db in GUFI's
// common schema: text, as GUFI and the Studio write it now, or an integer,
// as an earlier GUFI's INT64 entries or an ext db written before keep it,
// which is the inode's signed 64-bit pattern.
func InodeOf(v any) (uint64, bool) {
	switch x := v.(type) {
	case int64:
		return uint64(x), true
	case string:
		return ParseInode(x)
	case []byte:
		return ParseInode(string(x))
	}
	return 0, false
}

// inodeValue is an inode read from a db (InodeOf) as it is written:
// text. A value that is no inode is left as it is.
func inodeValue(v any) any {
	if n, ok := InodeOf(v); ok {
		return InodeArg(n)
	}
	return v
}

// inodeType is the declared type of a table's inode column, upper case;
// "" where it has none or the table is missing.
func inodeType(q interface {
	QueryRow(string, ...any) *sql.Row
}, table string) string {
	var t string
	q.QueryRow("SELECT type FROM pragma_table_info('" + table + "') WHERE name = 'inode'").Scan(&t)
	return strings.ToUpper(strings.TrimSpace(t))
}

// assetsText and filesText are ext_assets and studio_extract_files with
// inode as text, under a name of their own while a db is moved to them.
const assetsText = `CREATE TABLE %s (inode TEXT NOT NULL,mtime INTEGER NOT NULL,extra_info TEXT,outer_file_uuid TEXT NOT NULL,asset_id TEXT PRIMARY KEY,component_type TEXT NOT NULL,member_path_json TEXT NOT NULL,file_metadata TEXT,indexing_provenance TEXT,mimetype TEXT,asset_route TEXT)`
const filesText = `CREATE TABLE %s (inode TEXT NOT NULL, mtime INTEGER NOT NULL, extra_info TEXT NOT NULL,
 size INTEGER, state TEXT NOT NULL, reader TEXT, chunks INTEGER NOT NULL DEFAULT 0, chars INTEGER NOT NULL DEFAULT 0, error TEXT, at INTEGER NOT NULL,
 PRIMARY KEY (inode, mtime, extra_info)) WITHOUT ROWID`

const filesCols = "inode, mtime, extra_info, size, state, reader, chunks, chars, error, at"

// textInodes moves a db the Studio writes to (an artifact or a spread
// tree db) whose ext_assets or studio_extract_files was made with an
// INTEGER inode to the text inode, in the caller's transaction, before
// anything is written to it: each table is made again with inode TEXT and
// its rows copied, every inode as unsigned text, and read back before the
// old table goes. The views over ext_assets are dropped and made again by
// schema, the prefix's .sql. ext_bm25 (fts5) has no column types, so its
// earlier rows keep their integers, which every reading of the Studio's
// and GUFI's joins matches (gufi.InodeText). A record whose inode SQLite
// made a floating-point number (an inode above 2^63-1 put in an INTEGER
// column) names no file exactly: it goes, with its chunks and vectors,
// and its file is read again. A db with neither table, or with text
// inodes already, is left as it is. It reports whether it moved anything.
func textInodes(tx *sql.Tx, schema string) (bool, error) {
	moved := false
	move := func(table, create, cols string) error {
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			return err
		}
		tmp := "studio_" + table + "_text"
		sel := strings.Replace(cols, "inode", gufi.InodeText("inode"), 1)
		if _, err := tx.Exec("DROP TABLE IF EXISTS " + tmp + "; " + fmt.Sprintf(create, tmp) + "; INSERT INTO " + tmp + " (" + cols + ") SELECT " + sel + " FROM " + table); err != nil {
			return fmt.Errorf("%s with text inodes: %w", table, err)
		}
		var got, ints int
		if err := tx.QueryRow("SELECT count(*), count(*) FILTER (WHERE typeof(inode) <> 'text') FROM "+tmp).Scan(&got, &ints); err != nil {
			return err
		}
		if got != n || ints != 0 {
			return fmt.Errorf("%s with text inodes: read back %d rows of %d, %d not text", table, got, n, ints)
		}
		_, err := tx.Exec("DROP TABLE " + table + "; ALTER TABLE " + tmp + " RENAME TO " + table)
		return err
	}
	if inodeType(tx, "ext_assets") == "INTEGER" {
		// Views name ext_assets; they go first, and schema makes them
		// again, with the joins of text inodes. A view the schema does
		// not make (a shard's ext_vectors_v) is made again as it was.
		rows, err := tx.Query("SELECT name, sql FROM sqlite_master WHERE type = 'view' AND sql LIKE '%ext_assets%'")
		if err != nil {
			return false, err
		}
		var views [][2]string
		for rows.Next() {
			var v [2]string
			rows.Scan(&v[0], &v[1])
			views = append(views, v)
		}
		rows.Close()
		for _, v := range views {
			if _, err := tx.Exec(`DROP VIEW IF EXISTS "` + strings.ReplaceAll(v[0], `"`, `""`) + `"`); err != nil {
				return false, err
			}
		}
		lost := "SELECT asset_id FROM ext_assets WHERE typeof(inode) = 'real'"
		for _, t := range []string{"ext_bm25", "studio_vectors"} {
			var has int
			tx.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", t).Scan(&has)
			if has > 0 {
				if _, err := tx.Exec("DELETE FROM " + t + " WHERE asset_id IN (" + lost + ")"); err != nil {
					return false, err
				}
			}
		}
		if _, err := tx.Exec("DELETE FROM ext_assets WHERE typeof(inode) = 'real'"); err != nil {
			return false, err
		}
		if err := move("ext_assets", assetsText, assetCols); err != nil {
			return false, err
		}
		if _, err := tx.Exec(schema); err != nil {
			return false, err
		}
		for _, v := range views {
			var n int
			tx.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'view' AND name = ?", v[0]).Scan(&n)
			if n == 0 {
				if _, err := tx.Exec(v[1]); err != nil {
					return false, err
				}
			}
		}
		moved = true
	}
	if inodeType(tx, "studio_extract_files") == "INTEGER" {
		if _, err := tx.Exec("DELETE FROM studio_extract_files WHERE typeof(inode) = 'real'"); err != nil {
			return false, err
		}
		if err := move("studio_extract_files", filesText, filesCols); err != nil {
			return false, err
		}
		moved = true
	}
	return moved, nil
}
