//go:build !linux

package extdb

import "errors"

// exchangeDirs swaps the names of two folders in one step, which only
// Linux offers here: elsewhere the caller renames them one after another.
func exchangeDirs(a, b string) error {
	return errors.ErrUnsupported
}
