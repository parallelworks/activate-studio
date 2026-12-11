//go:build !windows

package updates

import "errors"

// swapWindows: a Windows tree is not updated by a server built for another
// system, which cannot start the window it would replace.
func (u *Updater) swapWindows(*prepared) error {
	return errors.New("a Windows app updates itself with the Windows server")
}
