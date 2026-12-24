package chat

import (
	"context"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// A chat on an endpoint runs in the endpoint daemon (pwcodeTargetIn), so
// its session is listed from there, not from the account's daemon or the
// Studio's own: the Code page's list, the chat's name read again, and the
// notices. The list never starts the endpoint daemon, and one that is off,
// slow or refuses gives no rows of its own and holds up the rest no more
// than pwcode's endpointListWait.

// onEndpoint is whether c's session is the endpoint daemon's.
func onEndpoint(c *conversations.Conversation) bool {
	return c != nil && c.PWCode != nil && !c.PWCode.Relay && c.PWCode.Endpoint != ""
}

// endpointRows is the endpoint daemon's rows of the sessions in ids, by
// id, each with the machine id it is shown under; none where the daemon
// does not run now or does not answer in time.
func endpointRows(ctx context.Context, ids map[string]bool) map[string]*jsonv.Object {
	out := map[string]*jsonv.Object{}
	s := pwSites()
	if len(ids) == 0 || s == nil {
		return out
	}
	rows, err := s.Daemon.EndpointSessions(ctx)
	if err != nil {
		return out
	}
	for _, x := range rows {
		if o := jsonv.Obj(x); o != nil && ids[jsonv.String(jsonv.Path(o, "id"))] {
			o.Set("machineId", directMachine)
			out[jsonv.String(jsonv.Path(o, "id"))] = o
		}
	}
	return out
}
