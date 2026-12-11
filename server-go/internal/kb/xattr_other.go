//go:build !linux

package kb

// Off Linux labels go to the overlay, where the Node server, with no
// getfattr or setfattr there, put them, so the labels it left are read.
// Labels on files there are an open question (docs/GO-PORT.md).
const xattrsSupported = false

func getXattr(abs, name string) (string, bool) { return "", false }
func setXattr(abs, name, value string) bool    { return false }
func removeXattr(abs, name string)             {}
