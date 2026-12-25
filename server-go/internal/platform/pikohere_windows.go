package platform

// homeOwner is not asked on Windows, where PikoOff reads no account.
func homeOwner(string) (int, bool) { return 0, false }
