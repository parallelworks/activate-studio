// Package fsctime reads a file's ctime, when its inode last changed. Any
// write moves it, also one that sets the mtime back after (cp -p, scp -p,
// touch -r), and so does a change to the file's metadata alone (chmod, an
// extended attribute, a rename).
package fsctime

import "os"

// Nanos is fi's ctime in nanoseconds since 1970, or 0 where it is not read.
func Nanos(fi os.FileInfo) int64 {
	if c := Of(fi); !c.IsZero() {
		return c.UnixNano()
	}
	return 0
}
