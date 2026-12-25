package pwcode

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Which piko answers a chat on an endpoint of piko's list. The endpoint
// daemon answers it only where
//
//   - the entry is one the Studio made (Install and use my endpoint, or
//     Settings, piko), whatever the ACTIVATE sign-in: the person was told
//     such a chat goes to that endpoint and nowhere else; or
//   - no ACTIVATE sign-in lets the account's piko answer: before the
//     endpoint daemon, that person had no piko in the Studio.
//
// An entry the person made, with a sign-in, is the account's daemon's, as
// before the endpoint daemon: its session folder, Open in Code and web
// fetch as the person has them. A chat keeps the daemon it began on
// (chat/pwcodeendpoint.go decides a first message's).

// EndpointOurs reports whether entry name of piko's list is one the Studio
// made: its record beside the endpoint daemon (INDEX_BASE/piko/
// endpoints.json, pikoinstall's) names it with the address the list has
// now. A session on such an entry is the endpoint daemon's alone.
func (s *Service) EndpointOurs(name string) bool {
	if name == "" || s.p.IndexBase() == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.endpointBase(), "endpoints.json"))
	if err != nil {
		return false
	}
	var made map[string]struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(b, &made) != nil {
		return false
	}
	u := made[name].URL
	return u != "" && u == s.EndpointURLNow(name)
}

// EndpointKeyEnv is the variable entry name of piko's list takes its key
// from (apiKeyEnv), "" where it takes none from one. The endpoint daemon is
// not given the person's variables, so there it has no key.
func (s *Service) EndpointKeyEnv(name string) string {
	b, err := os.ReadFile(s.endpointList())
	if err != nil {
		return ""
	}
	var list map[string]struct {
		APIKeyEnv string `json:"apiKeyEnv"`
	}
	if json.Unmarshal(b, &list) != nil {
		return ""
	}
	return list[name].APIKeyEnv
}

// KeyInVariable is what a chat on endpoint name says where the endpoint
// daemon would answer it and the entry takes its key from variable env:
// said by the Studio before piko is sent anything, in place of piko's own
// error. The variable is not passed on.
func KeyInVariable(name, env string) string {
	return "Your endpoint " + name + " takes its key from the variable " + env + ", which the Studio's piko for endpoints is not given, so nothing was sent. Give the key in Settings, piko, or keep it in a file (pw piko inference-servers add with --api-key-file), and send again."
}
