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
