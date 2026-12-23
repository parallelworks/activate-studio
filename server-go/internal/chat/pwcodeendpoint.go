package chat

import (
	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A chat on an endpoint of piko's list is the Studio's endpoint daemon's
// (pwcode/endpointdaemon.go): it starts there where its first message's
// model is an endpoint, and stays there, on its model, whatever the
// Studio's ACTIVATE sign-in becomes. Nothing moves it but the person's own
// pick of another model in it.

// endpointTarget is the target of a chat on model, an endpoint's: the
// endpoint daemon, in the chat's folder.
func (m *Module) endpointTarget(link *conversations.PWCodeLink, folder, model string) (*pwTarget, error) {
	s := pwSites()
	if s == nil {
		return nil, pwErr(409, "piko is not set up on this Studio.")
	}
	server, ok := pwcode.EndpointModel(model)
	if !ok {
		return nil, pwErr(409, "This chat's model, "+model+", is not one of your endpoints'.")
	}
	if !s.Daemon.EndpointsOn() {
		return nil, pwErr(409, "This chat is on your endpoint "+server+", and this Studio does not run piko for endpoints now, so it is sent nothing.")
	}
	t := &pwTarget{client: s.Daemon.Endpoint(), site: agentsites.Local, workspace: m.A.Cfg.KBRoot, endpoint: server, endpointModel: model}
	switch {
	case link != nil && link.Workspace != "":
		t.workspace, t.folderPicked = link.Workspace, link.Picked
	case folder != "":
		t.workspace, t.folderPicked = folder, true
	}
	return t, nil
}

// newEndpointModel is the endpoint model a first message's session starts
// on, "" where it starts as before: a chat with a session keeps its daemon,
// one on another machine is that machine's, and only with the endpoint
// daemon on.
func (m *Module) newEndpointModel(prior *conversations.PWCodeLink, machine, picked string) string {
	if prior != nil && prior.Session != "" || machine != "" && machine != directMachine {
		return ""
	}
	s := pwSites()
	if s == nil || !s.Daemon.EndpointsOn() {
		return ""
	}
	model := picked
	if model == "" {
		model = m.eff().PWCodeModel
	}
	if _, ok := pwcode.EndpointModel(model); !ok {
		return ""
	}
	return model
}

// endpointWhy is why a chat on an endpoint is not answered now, "" where
// it is.
func endpointWhy(l *conversations.PWCodeLink) string {
	if s := pwSites(); s == nil || !s.Daemon.EndpointsOn() {
		return "This chat is on your endpoint " + l.Endpoint + ", and this Studio does not run piko for endpoints now, so it is sent nothing."
	}
	return ""
}
