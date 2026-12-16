// Package sqliteuri builds the file: URIs the SQLite driver opens.
package sqliteuri

import "strings"

var escaper = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

// File is path as a file: URI with query (without its "?"), the characters a
// URI path gives a meaning (% ? #) escaped: a folder named "C#" otherwise
// cuts the path short.
func File(path, query string) string {
	u := "file:" + escaper.Replace(path)
	if query != "" {
		u += "?" + query
	}
	return u
}

// Reader is path as a URI for a program that only reads a database and
// takes no locks, as GUFI's do: they open with SQLite's unix-none VFS, which
// neither takes nor sees a lock. Opened for writing, such a reader takes the
// journal of a write in progress for one a crash left, rolls the write back
// and deletes the journal. Read-only and immutable, it leaves the journal
// alone and reads what was last committed.
func Reader(path string) string { return File(path, "mode=ro&immutable=1") }
