package extdb

import "os"

// ownerOf is a file's owner and group, which Windows does not give.
func ownerOf(os.FileInfo) (uid, gid int64, ok bool) { return 0, 0, false }
