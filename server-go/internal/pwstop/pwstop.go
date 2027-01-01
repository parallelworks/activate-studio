// Package pwstop reads Stop using the pw CLI (Settings, Accounts) for the
// parts of the Studio that read the computer's ACTIVATE credentials
// without the platform package: the stand-in library keys and image
// descriptions. The platform package keeps the same flag in access.json.
package pwstop

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// In says the Studio whose index base is indexBase was told to stop using
// the pw CLI, so it reads no ACTIVATE credential of the computer's. Only
// an access.json that is not there means not stopped. An empty indexBase
// is INDEX_BASE's.
func In(indexBase string) bool {
	if indexBase == "" {
		indexBase = os.Getenv("INDEX_BASE")
	}
	if indexBase == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(indexBase, "access.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	// One that cannot be read, or is not JSON, may say stop: it counts as
	// stopped, as the platform package counts it (internal/unread).
	if err != nil {
		return true
	}
	var v struct {
		Stopped bool `json:"stopped"`
	}
	if json.Unmarshal(b, &v) != nil {
		return true
	}
	return v.Stopped
}
