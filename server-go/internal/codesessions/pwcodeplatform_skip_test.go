package codesessions

import "github.com/parallelworks/activate-studio/server-go/internal/pwcode"

// The tests' stand-in daemons have no process to read the platform of.
func init() { pwcode.TestPlatformCheck(false) }
