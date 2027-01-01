package chat

import (
	"context"
	"errors"
	"net"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
)

// refusedBy is what refused a Stop, for after stopFailed: who said what,
// or, for one not reached or not answering in time, that in plain words
// in place of the connection's own.
func refusedBy(who string, err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		return who + " did not answer in time."
	case errors.As(err, new(*net.OpError)) || errors.As(err, new(*net.DNSError)):
		return who + " could not be reached."
	}
	said := strings.TrimSpace(pwssh.Plain(err.Error()))
	if said == "" {
		return who + " gave no reason."
	}
	if !strings.HasSuffix(said, ".") {
		said += "."
	}
	return who + " said: " + said
}
