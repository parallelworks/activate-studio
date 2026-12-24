//go:build !linux && !darwin

package pwcode

import (
	"errors"
	"net"
)

var errNoPeer = errors.New("not known on this system")

// socketPeer, processStart, startClock and bootID are not known here: no endpoint
// daemon whose environment cannot be read is used.
func socketPeer(net.Conn) (int, int, error) { return 0, 0, errNoPeer }
func processStart(int) (int64, error)       { return 0, errNoPeer }
func startClock() (int64, error)            { return 0, errNoPeer }
func bootID() (string, error)               { return "", errNoPeer }
