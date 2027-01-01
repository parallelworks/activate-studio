package pwcode

import (
	"errors"
	"syscall"
)

// wsaECONNREFUSED is the error Windows gives for a Unix-domain socket with
// nothing behind it (WSAECONNREFUSED). Go's syscall.ECONNREFUSED is a value
// of its own on Windows that no connection returns, so a socket a killed
// daemon left behind would otherwise read as a failure of the daemon's
// rather than as no daemon.
const wsaECONNREFUSED = syscall.Errno(10061)

func init() { errnoNames[wsaECONNREFUSED] = "ECONNREFUSED" }

func isRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, wsaECONNREFUSED)
}
