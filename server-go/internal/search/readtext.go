package search

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/ownfile"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// IndexTextCap is INDEX_TEXT_CAP: the most characters of a file the
// index keeps.
const IndexTextCap = 500_000

// IndexedText is what a library's index holds for one file (gufi.ts
// IndexedText): State "text" with Text, "none", or "unreadable" with Error.
type IndexedText struct {
	State string
	Text  string
	Error string
}

// IndexedTextState is indexedTextState: the text a library's index holds
// for one file, from the words table in its folder, without the
// converter's provenance line; an index on another system is read there.
// A folder without that text is read for the file's chunks in an external
// database in GUFI's common schema (ext_bm25), joined in order.
func (e *Engine) IndexedTextState(ctx context.Context, indexRoot, dir, name string) IndexedText {
	remote := strings.HasPrefix(indexRoot, libraries.RemotePrefix)
	got := IndexedText{State: "none"}
	if !e.showsText()(indexRoot, path.Join(dir, name)) {
		return got
	}
	if !e.textOnlyExternal(indexRoot) {
		got = textOf(e.textQuery(ctx, indexRoot, dir, wordsArgs(name)))
		if got.State == "text" {
			return got
		}
	}
	if ext := externalTextArgs(name); ext != nil && (remote || hasExternal(filepath.Join(indexRoot, dir))) {
		if alt := textOf(e.textQuery(ctx, indexRoot, dir, ext)); alt.State == "text" {
			return alt
		}
	}
	return got
}

// textOnlyExternal says whether an index keeps its text in GUFI's
// external databases alone, with no words table in any folder
// (Library.ExtText), so its words table is not asked for.
func (e *Engine) textOnlyExternal(indexRoot string) bool {
	if e.Reg == nil {
		return false
	}
	if strings.HasPrefix(indexRoot, libraries.RemotePrefix) {
		t, err := e.Target(indexRoot)
		return err == nil && t != nil && (t.Def.Ext.ExtText() || t.Def.ExtFound.TextOnly())
	}
	k := e.Reg.Known(indexRoot)
	return k != nil && !k.Stale && k.Caps.ExtTextOnly
}

// hasExternal says whether a folder of an index here holds a file other
// than db.db that a walk attaches as an external database.
func hasExternal(dir string) bool {
	p := gufi.ExternalPattern()
	if p == nil {
		return false
	}
	re, err := regexp.Compile(*p)
	if err != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() != "db.db" && e.Type().IsRegular() && re.MatchString(e.Name()) {
			return true
		}
	}
	return false
}

// wordsArgs is a query of one folder's words table for the text of a file,
// or of several (textRow). A name with two rows has the first's.
func wordsArgs(names ...string) []string {
	sql := "SELECT wordf FROM words WHERE " + namesIn("fname", names) + " LIMIT 1;"
	if len(names) > 1 {
		sql = "SELECT " + textRow("fname", "wordf") + " FROM words WHERE " + namesIn("fname", names) + " UNION ALL SELECT '" + textRowsEnd + "';"
	}
	return []string{"-n", "1", "--min-level", "0", "--max-level", "0", "-E", sql}
}

// externalTextArgs is a walk of one folder that joins a file's chunks in
// the folder's external databases (ext_bm25, matched to the entry by inode
// and mtime) in the order of their asset and sequence, kept to
// IndexTextCap characters; nil when external databases are off. GUFI
// attaches a folder's external databases only in a folder above
// --max-level, so the walk goes to level 1 and every statement keeps to
// level 0 (the table lasts from one folder to the next in a thread). Of
// several files, each has a row (textRow).
func externalTextArgs(names ...string) []string {
	p := gufi.ExternalPattern()
	if p == nil {
		return nil
	}
	text := fmt.Sprintf("substr(group_concat(x, char(10) || char(10)), 1, %d)", IndexTextCap)
	n, nCol, get := "", "", "SELECT "+text+" FROM (SELECT x FROM c WHERE level() = 0 ORDER BY a, s) HAVING count(*) > 0;"
	if len(names) > 1 {
		n, nCol = "e.name, ", "n TEXT, "
		get = "SELECT " + textRow("n", "t") + " FROM (SELECT n, " + text + " AS t FROM (SELECT n, x FROM c WHERE level() = 0 ORDER BY n, a, s) GROUP BY n) UNION ALL SELECT '" + textRowsEnd + "' WHERE level() = 0;"
	}
	return []string{"-n", "1", "--min-level", "0", "--max-level", "1",
		"-I", "CREATE TABLE c (" + nCol + "a TEXT, s INT64, x TEXT);",
		"--external-copy", *p, "INSERT INTO c SELECT " + n + "b.asset_id, CAST(b.chunk_sequence AS INT64), b.content FROM extdb.ext_bm25 b " +
			"JOIN vrpentries e ON " + gufi.InodeJoin("b.inode", "b.mtime", "e.inode", "e.mtime") + " WHERE level() = 0 AND " + namesIn("e.name", names) + ";",
		"-E", get}
}

// textQuery runs args, a query for text, in one folder of an index, here
// or where it is.
func (e *Engine) textQuery(ctx context.Context, indexRoot, dir string, args []string) (string, error) {
	if strings.HasPrefix(indexRoot, libraries.RemotePrefix) {
		return e.RemoteQuery(ctx, indexRoot, args, dir)
	}
	target := indexRoot
	if dir != "" {
		target = filepath.Join(indexRoot, dir)
	}
	return e.runLocal(ctx, append(args, target), 60*time.Second)
}

// textOf is the text a query for one file answered, or why it did not.
func textOf(out string, err error) IndexedText {
	if err != nil {
		why, _, _ := strings.Cut(err.Error(), "\n")
		return IndexedText{State: "unreadable", Error: jsSlice(why, 200)}
	}
	text := gufi.WithoutProvenance(strings.TrimSuffix(out, "\n"))
	if strings.TrimSpace(text) == "" {
		return IndexedText{State: "none"}
	}
	return IndexedText{State: "text", Text: text}
}

// GrepFallback is the chat tools' grepFallback: files under kbRoot whose
// text holds query, case-insensitively, for a search with no GUFI here.
// Paths relative to kbRoot, at most limit, of those keep takes (nil: all).
func GrepFallback(ctx context.Context, query, kbRoot string, limit int, keep func(rel string) bool) []string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "grep", "-ril", "--include=*.md", "--include=*.txt", "--include=*.py", "--include=*.yaml",
		"--exclude-dir=.git", "--exclude-dir=node_modules", "--exclude-dir=.venv", "--exclude-dir=__pycache__", "-e", query, "--", kbRoot)
	var out capBuf
	cmd.Stdout = &out
	_ = cmd.Run()
	rels := []string{}
	for _, p := range strings.Split(out.String(), "\n") {
		if p == "" || ownfile.At(p) || reach.Check(kbRoot, p) != nil {
			continue
		}
		if len(rels) >= limit {
			break
		}
		rel := strings.TrimPrefix(p, kbRoot+"/")
		if keep != nil && !keep(rel) {
			continue
		}
		rels = append(rels, rel)
	}
	return rels
}

// capBuf keeps at most 8 MiB, as execFile's maxBuffer.
type capBuf struct{ strings.Builder }

func (b *capBuf) Write(p []byte) (int, error) {
	if room := 8<<20 - b.Len(); room < len(p) {
		if room > 0 {
			b.Builder.Write(p[:room])
		}
		return len(p), nil
	}
	return b.Builder.Write(p)
}
