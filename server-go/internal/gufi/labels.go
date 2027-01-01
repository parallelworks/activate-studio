package gufi

import (
	"encoding/json"
	"path"
	"strings"
	"unicode/utf8"
)

// A search limited to labels finds the files that carry one, however low
// they rank among the others: the walk is given the labeled folders and
// files, and its statements read each folder's files through a view that
// holds those alone (labelFiles), so they take every place of a folder's
// nearest, its best by words and its names. A folder with none of them
// skips -E (filesGate). The labels themselves are not in the walk: main's
// are on its files, the others' in the Studio, and which paths carry one
// is worked out before (kb's labellimit.go).
//
// The paths are data: JSON in a literal, or a SQLite file made for the
// walk (LabelSet.File), never text put together into a condition.

// LabelSet is the folders and files of the trees walked that carry one of
// the labels a search is limited to.
type LabelSet struct {
	Roots []LabeledRoot
	// File is a SQLite file holding LabelKeys as table lb (k), by its path
	// as SQL quotes it: for a list too long for an argument. "" writes
	// the list in -I.
	File string
}

// LabeledRoot is the labeled paths of one tree, by its root as the walk
// prints it: each a folder, with all it holds, or a file, "" for the
// whole tree, none inside another.
type LabeledRoot struct {
	Root  string
	Paths []string
}

// labelTable is the walk's table of labeled paths, each ending in "/", so
// a folder's is the start of each of its files' paths (ending in "/" too)
// and a file's is its own.
const labelTable = "lb"

// labelKey is a path of root as labelTable holds it.
func labelKey(root, rel string) string {
	if rel == "" {
		return strings.TrimSuffix(root, "/") + "/"
	}
	return strings.TrimSuffix(root, "/") + "/" + rel + "/"
}

// LabelKeys are the rows of labelTable.
func (l *LabelSet) LabelKeys() []string {
	var out []string
	for _, r := range l.Roots {
		for _, p := range r.Paths {
			out = append(out, labelKey(r.Root, p))
		}
	}
	return out
}

// Init is -I's statements for the set: its table, filled from literals, or
// the attached file that holds it, which stays attached for the walk.
func (l *LabelSet) Init() string {
	if l.File != "" {
		return "ATTACH '" + l.File + "' AS studio_l;"
	}
	s := "CREATE TEMP TABLE " + labelTable + " (k TEXT PRIMARY KEY) WITHOUT ROWID;"
	for _, r := range l.Roots {
		// By folder, each once. JSON takes UTF-8 alone: a path that is not
		// is a literal of its own.
		byDir := map[string][]string{}
		var raw []string
		for _, p := range r.Paths {
			if !utf8.ValidString(p) || !utf8.ValidString(r.Root) {
				raw = append(raw, "("+q(labelKey(r.Root, p))+")")
				continue
			}
			dir, name := path.Split(p)
			if p != "" {
				name += "/"
			}
			byDir[dir] = append(byDir[dir], name)
		}
		if len(byDir) > 0 {
			var b strings.Builder
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			enc.Encode(byDir)
			s += " INSERT OR IGNORE INTO " + labelTable + " SELECT " + q(labelKey(r.Root, "")) + "||j.key||v.value FROM json_each(" + q(strings.TrimSpace(b.String())) + ") j, json_each(j.value) v;"
		}
		if len(raw) > 0 {
			s += " INSERT OR IGNORE INTO " + labelTable + " VALUES " + strings.Join(raw, ", ") + ";"
		}
	}
	return s
}

// labelFiles is the view a limited walk's statements read a folder's files
// from, in place of walkFiles. Its name is short, as each of them has it
// and Windows takes a line of so many characters.
const labelFiles = "lf"

// labelView makes labelFiles of entries, a folder's files. The labeled
// paths are none inside another, so of those not after a file's path the
// last is the one that is its start, where one is: a seek for each file,
// however many there are.
func labelView(entries string) string {
	return "CREATE TEMP VIEW " + labelFiles + " AS SELECT * FROM (SELECT sname, sroll, name, inode, size, mtime, rpath(sname, sroll)||'/'||name||'/' AS f FROM " + entries + ") " +
		"WHERE (SELECT substr(f, 1, length(k)) = k FROM " + labelTable + " WHERE k <= f ORDER BY k DESC LIMIT 1) LIMIT -1;"
}
