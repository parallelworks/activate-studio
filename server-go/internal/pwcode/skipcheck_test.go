package pwcode

// The tests' stand-in daemons have no process to read; those of the check
// itself turn it on (Service.checkPlatform).
func init() { TestPlatformCheck(false) }
