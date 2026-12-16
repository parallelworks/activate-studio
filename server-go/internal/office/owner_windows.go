package office

import "os"

// ours: each account has a temporary folder of its own.
func ours(os.FileInfo) bool { return true }
