package libapi

import "golang.org/x/sys/windows"

// studioRuns says whether pid runs. Its program is not told here, so a
// process that has the pid since counts as a Studio.
func studioRuns(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if windows.GetExitCodeProcess(h, &code) != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}
