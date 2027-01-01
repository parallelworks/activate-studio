package pwcode

import "strings"

// EndpointModel is the inference server a model of piko's own list names
// (`inference-server/<name>/<model>`), and whether it is one: piko sends
// such a chat to that endpoint, and to no ACTIVATE platform.
func EndpointModel(model string) (server string, ok bool) {
	rest, ok := strings.CutPrefix(model, "inference-server/")
	if !ok {
		return "", false
	}
	server, m, ok := strings.Cut(rest, "/")
	if !ok || server == "" || m == "" {
		return "", false
	}
	return server, true
}

// NoWebFetch is the tools a chat on an endpoint starts without, its
// subagents too: piko fetches a page without asking, in every mode, and the
// Studio says such a chat reaches the endpoint alone but for the commands
// piko asks before.
var NoWebFetch = []any{"WebFetch"}
