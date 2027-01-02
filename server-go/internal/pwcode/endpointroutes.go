package pwcode

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// What the Studio sends the endpoint daemon is what is listed here; the
// rest is refused, so that what a later piko adds is not open by default.
// Nothing that signs a session in (reauthenticate, the coding-agent
// accounts, a command such as /auth) is listed, nor anything that reaches
// another service for the daemon (pull requests, GitHub's pictures).

// endpointRoutes is the session routes, as ProxyRoute names them.
var endpointRoutes = map[string]bool{
	"GET ":                            true,
	"GET /transcript":                 true,
	"GET /history":                    true,
	"GET /search":                     true,
	"GET /palette":                    true,
	"GET /subagents":                  true,
	"GET /models":                     true,
	"GET /worktree":                   true,
	"GET /images/{ref}":               true,
	"POST /messages":                  true,
	"POST /direction":                 true,
	"POST /direction/withdraw":        true,
	"POST /direction/now":             true,
	"POST /interrupt":                 true,
	"POST /stop":                      true,
	"POST /texts":                     true,
	"POST /images":                    true,
	"POST /approvals/{approval}":      true,
	"POST /goal":                      true,
	"POST /clear":                     true,
	"POST /compact":                   true,
	"POST /plan":                      true,
	"POST /shell":                     true,
	"POST /commands":                  true,
	"POST /rename":                    true,
	"POST /archive":                   true,
	"DELETE ":                         true,
	"DELETE /queued/{turn}":           true,
	"PATCH /settings":                 true,
	"GET /subagents/{sub}":            true,
	"POST /subagents/{sub}/messages":  true,
	"POST /subagents/{sub}/direction": true,
	"POST /subagents/{sub}/direction/withdraw": true,
	"POST /subagents/{sub}/direction/now":      true,
	"POST /subagents/{sub}/stop":               true,
	"POST /subagents/{sub}/dismiss":            true,
	"POST /subagents/stop-all":                 true,
	// What the Studio itself asks: the session's state, taking it up, and
	// its MCP servers (its own tools; the person's, by name).
	"GET /state":                 true,
	"POST /attach":               true,
	"GET /mcp":                   true,
	"POST /mcp/{name}/reconnect": true,
	"POST /mcp/{name}/enabled":   true,
}

// endpointCommands is the palette's commands that pass, by name.
var endpointCommands = map[string]bool{
	"goal": true, "compact": true, "clear": true, "plan": true, "effort": true,
	"permissions": true, "recap": true, "rename": true, "help": true,
}

// endpointCreate is the fields a new session's request may have.
var endpointCreate = map[string]bool{
	"workspace": true, "remoteControl": true, "agent": true, "agentsJson": true, "allowedTools": true,
	"permissionMode": true, "effort": true, "model": true, "prompt": true, "name": true,
}

// endpointSettings is the fields a settings change may have; a model only
// on an endpoint.
var endpointSettings = map[string]bool{"permissionMode": true, "effort": true, "model": true}

// endpointPolicy is the fields of piko's limit the Studio changes.
var endpointPolicy = map[string]bool{"maxPermissionMode": true, "start": true}

// sends is the routes that act in a session: before each, its model is
// read, and one that is not on an endpoint is sent nothing.
var sends = map[string]bool{
	"POST /messages": true, "POST /direction": true, "POST /direction/now": true, "POST /texts": true, "POST /images": true,
	"POST /approvals/{approval}": true, "POST /goal": true, "POST /plan": true, "POST /shell": true, "POST /commands": true,
	"POST /subagents/{sub}/messages": true, "POST /subagents/{sub}/direction": true, "POST /subagents/{sub}/direction/now": true,
}

// ErrNotEndpoint is a request for the endpoint daemon that is not on an
// endpoint.
const notEndpoint = "piko for your endpoint is sent only what a chat on an endpoint needs"

// endpointRefused is why method and route, with body, are not sent to the
// endpoint daemon; nil where they may be.
func (s *Service) endpointRefused(ctx context.Context, method, route string, body any) error {
	path, _, _ := strings.Cut(route, "?")
	switch {
	case path == "/v1/status" || path == "/v1/shutdown":
		return nil
	case path == "/v1/sessions" && method == http.MethodGet:
		return nil
	case path == "/v1/remote-policy" && method == http.MethodGet:
		return nil
	case path == "/v1/remote-policy" && method == http.MethodPatch:
		// This computer's limit, from Settings, piko: the person's own
		// settings file, which the account's daemon reads too.
		o := jsonv.Obj(body)
		if o == nil {
			return apierr.New(http.StatusForbidden, "%s.", notEndpoint)
		}
		for _, k := range o.Keys() {
			if !endpointPolicy[k] {
				return apierr.New(http.StatusForbidden, "%s: not %s.", notEndpoint, k)
			}
		}
		return nil
	case path == "/v1/sessions" && method == http.MethodPost:
		o := jsonv.Obj(body)
		if o == nil {
			return apierr.New(http.StatusForbidden, "%s.", notEndpoint)
		}
		for _, k := range o.Keys() {
			if !endpointCreate[k] {
				return apierr.New(http.StatusForbidden, "%s: not %s.", notEndpoint, k)
			}
		}
		// Remote control opens piko's tunnel to ACTIVATE once a sign-in
		// resolves: never for a session on an endpoint.
		if v, _ := o.Get("remoteControl"); jsonv.Truthy(v) {
			return apierr.New(http.StatusForbidden, "%s: not remote control.", notEndpoint)
		}
		if _, ok := EndpointModel(jsonv.String(jsonv.Path(o, "model"))); !ok {
			return apierr.New(http.StatusForbidden, "%s: a session on %q is not on an endpoint.", notEndpoint, jsonv.String(jsonv.Path(o, "model")))
		}
		return nil
	}
	rest, ok := strings.CutPrefix(path, "/v1/sessions/")
	if !ok {
		return apierr.New(http.StatusForbidden, "%s: not %s.", notEndpoint, path)
	}
	rawID, suffix, _ := strings.Cut(rest, "/")
	if suffix != "" {
		suffix = "/" + suffix
	}
	key := endpointKey(method, suffix)
	if !endpointRoutes[key] {
		return apierr.New(http.StatusForbidden, "%s: not %s %s.", notEndpoint, method, suffix)
	}
	o := jsonv.Obj(body)
	switch key {
	case "POST /commands":
		if name := strings.TrimPrefix(jsonv.String(jsonv.Path(o, "name")), "/"); !endpointCommands[name] {
			return apierr.New(http.StatusForbidden, "%s: not /%s.", notEndpoint, name)
		}
	case "PATCH /settings":
		if o == nil {
			return apierr.New(http.StatusForbidden, "%s.", notEndpoint)
		}
		for _, k := range o.Keys() {
			if !endpointSettings[k] {
				return apierr.New(http.StatusForbidden, "%s: not %s.", notEndpoint, k)
			}
		}
		if o.Has("model") {
			want := jsonv.String(jsonv.Path(o, "model"))
			to, ok := EndpointModel(want)
			if !ok {
				return apierr.New(http.StatusForbidden, "%s: %q is not on an endpoint.", notEndpoint, want)
			}
			// Another endpoint is another owner's: the chat so far goes
			// there only by a move in the chat, which says so first.
			from, err := s.endpointOf(ctx, rawID)
			if err != nil {
				return err
			}
			if to != from {
				return apierr.New(http.StatusConflict, "This chat is on your endpoint %s, and %s is on %s: only moving the chat takes it there, after the Studio says what that sends.", from, want, to)
			}
		}
	}
	if sends[key] {
		// A model changed in a terminal since, or none known: nothing more
		// is sent; nor at another address than the chat was sent to.
		server, err := s.endpointOf(ctx, rawID)
		if err != nil {
			return err
		}
		id, _ := url.PathUnescape(rawID)
		if err := s.checkURL(id, server); err != nil {
			return err
		}
	}
	return nil
}

// endpointOf is the endpoint session rawID is on: from its state, else its
// own record. A session whose model piko does not name, or that is on no
// endpoint now, is an error.
func (s *Service) endpointOf(ctx context.Context, rawID string) (string, error) {
	id, err := url.PathUnescape(rawID)
	if err != nil {
		return "", apierr.New(http.StatusForbidden, "%s.", notEndpoint)
	}
	d, err := obj(s.endpoint.call(ctx, http.MethodGet, sid(id)+"/state", nil, 0))
	if err != nil {
		return "", err
	}
	m := jsonv.String(jsonv.Path(d, "model"))
	if m == "" {
		if d, err = obj(s.endpoint.call(ctx, http.MethodGet, sid(id), nil, 0)); err != nil {
			return "", err
		}
		m = jsonv.String(jsonv.Path(d, "model"))
	}
	if m == "" {
		return "", apierr.New(http.StatusConflict, "piko did not say which model this chat's session is on, so the Studio sends it nothing.")
	}
	server, ok := EndpointModel(m)
	if !ok {
		return "", apierr.New(http.StatusConflict, "This chat's session is on %s now, which is not your endpoint, so the Studio sends it nothing more.", m)
	}
	return server, nil
}

// endpointKey is the endpointRoutes key for method and suffix, "" for none.
func endpointKey(method, suffix string) string {
	if key := ProxyRoute(method, suffix); key != "" {
		return key
	}
	if name, tail, ok := strings.Cut(strings.TrimPrefix(suffix, "/mcp/"), "/"); strings.HasPrefix(suffix, "/mcp/") && ok && routeID.MatchString(name) {
		return method + " /mcp/{name}/" + tail
	}
	if !strings.Contains(suffix, "{") && endpointRoutes[method+" "+suffix] {
		return method + " " + suffix
	}
	return ""
}

// endpointElsewhere refuses a session on an entry the Studio made for the
// account's daemon or the Studio's own: such a session is the endpoint
// daemon's (EndpointOurs). One on an entry the person made goes there as
// before the endpoint daemon.
func (s *Service) endpointElsewhere(method, route string, body any) error {
	if !s.EndpointsOn() {
		return nil
	}
	path, _, _ := strings.Cut(route, "?")
	model := ""
	switch {
	case method == http.MethodPost && path == "/v1/sessions":
		model = jsonv.String(jsonv.Path(body, "model"))
	case method == http.MethodPatch && strings.HasPrefix(path, "/v1/sessions/") && strings.HasSuffix(path, "/settings"):
		model = jsonv.String(jsonv.Path(body, "model"))
	}
	if name, ok := EndpointModel(model); ok && s.EndpointOurs(name) {
		return apierr.New(http.StatusConflict, "A chat on %s goes to the Studio's piko for endpoints, never to one signed in to ACTIVATE.", model)
	}
	return nil
}
