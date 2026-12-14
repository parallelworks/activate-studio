package libapi

import (
	"database/sql"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// textNotInIndex are the documents an index tree lists whose text the
// extract cache holds (the documents pass read them) but the tree does
// not: no row in its folder's words table and no record in its folder's
// shards in GUFI's format. It looks at the index as it is, after every
// pass and write, where the text pass's own count (WordsResult.Missing)
// looks only at the rows that pass wrote. A file the tree does not list
// is not counted: the text pass says why of those. The first
// extract.UnreadMax come with why.
func textNotInIndex(tree, cache string) (int, []extract.Unread) {
	if tree == "" || cache == "" {
		return 0, nil
	}
	folders := map[string]*folderHas{}
	n := 0
	var out []extract.Unread
	filepath.WalkDir(cache, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name, ok := strings.CutSuffix(d.Name(), ".txt")
		if !ok {
			return nil
		}
		suffix := docSuffix(name)
		if suffix == "" || extract.TextSuffixes[suffix] || extract.ImageSuffixes[suffix] {
			return nil
		}
		r, err := filepath.Rel(cache, p)
		if err != nil {
			return nil
		}
		rel := strings.TrimSuffix(filepath.ToSlash(r), ".txt")
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		f, seen := folders[dir]
		if !seen {
			f = readFolderHas(filepath.Join(tree, filepath.FromSlash(dir), "db.db"))
			folders[dir] = f
		}
		if f == nil {
			return nil
		}
		ino, listed := f.entries[name]
		if !listed || f.words[name] {
			return nil
		}
		if n, ok := extdb.ParseInode(ino); ok && !extdb.Unkeyed(n) && f.shards[int64(n)] {
			return nil
		}
		text, err := extract.ReadEntry(p)
		if err != nil || pytext.Strip(extract.IndexText(text)) == "" {
			return nil
		}
		why := "its folder's words table has no row for it"
		switch n, ok := extdb.ParseInode(ino); {
		case ok && extdb.Unkeyed(n) && !f.hasWords:
			why = "its folder in the index has no words table, and its inode number is too large for GUFI's external databases"
		case ok && extdb.Unkeyed(n):
			why += ", and its inode number is too large for GUFI's external databases"
		case !f.hasWords:
			why = "its folder in the index has no words table, and its shards have no record of it"
		}
		n++
		if len(out) < extract.UnreadMax {
			out = append(out, extract.Unread{Path: rel, Reason: why})
		}
		return nil
	})
	return n, out
}

// docSuffix is a name's suffix, lower case, as the text pass takes it:
// leading dots belong to the name.
func docSuffix(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || strings.TrimLeft(name[:i], ".") == "" {
		return ""
	}
	return strings.ToLower(name[i:])
}

// folderHas is what a folder of an index holds: its files' inodes by
// name, the names its words table has text for, and the inodes its
// shards in GUFI's format have records of.
type folderHas struct {
	entries  map[string]string
	hasWords bool
	words    map[string]bool
	shards   map[int64]bool
}

// readFolderHas reads a folder's db.db and shards; nil where it has no
// db.db or it cannot be read.
func readFolderHas(dbFile string) *folderHas {
	if _, err := os.Stat(dbFile); err != nil {
		return nil
	}
	db, err := sql.Open("sqlite", sqliteuri.File(dbFile, "mode=ro&_pragma=busy_timeout(30000)"))
	if err != nil {
		return nil
	}
	defer db.Close()
	f := &folderHas{entries: map[string]string{}, words: map[string]bool{}, shards: map[int64]bool{}}
	rows, err := db.Query("SELECT name, inode FROM entries WHERE type = 'f'")
	if err != nil {
		return nil
	}
	for rows.Next() {
		var name, ino sql.NullString
		if rows.Scan(&name, &ino) == nil {
			f.entries[name.String] = ino.String
		}
	}
	rows.Close()
	var t int
	if db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'words'").Scan(&t) == nil && t > 0 {
		f.hasWords = true
		if rows, err := db.Query("SELECT fname, wordf FROM words"); err == nil {
			for rows.Next() {
				var name, text sql.NullString
				if rows.Scan(&name, &text) == nil && strings.TrimSpace(text.String) != "" {
					f.words[name.String] = true
				}
			}
			rows.Close()
		}
	}
	for _, ino := range extdb.ShardInodes(filepath.Dir(dbFile)) {
		f.shards[ino] = true
	}
	return f
}
