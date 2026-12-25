package pwcode

import "io/fs"

// fileOwner is not read on Windows, where there is no endpoint daemon.
func fileOwner(fs.FileInfo) (int, bool) { return 0, false }
