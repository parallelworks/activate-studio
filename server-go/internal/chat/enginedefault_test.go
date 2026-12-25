//go:build !windows

package chat

import "testing"

// The menu marks as default what a new chat starts with: the last choice
// made here, where it may answer, else the Studio's own default. A new
// chat's first message, sent with that last choice as the page sends it,
// is answered by the engine marked, with an ACTIVATE sign-in and with an
// endpoint and no sign-in.
func TestTheDefaultMarkIsWhatANewChatStartsWith(t *testing.T) {
	beds := map[string]func(t *testing.T) (*Module, string){
		"sign-in": func(t *testing.T) (*Module, string) {
			m, base := pwModule(t, &fakePW{script: helloTurn}, nil)
			return m, base
		},
		"endpoint": func(t *testing.T) (*Module, string) {
			m, base, _, _ := endpointOnlyBed(t, &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}, "", true)
			return m, base
		},
	}
	for name, bed := range beds {
		for _, last := range []string{"", enginePWCode, engineStudio} {
			t.Run(name+"/last="+last, func(t *testing.T) {
				m, base := bed(t)
				q := ""
				if last != "" {
					q = "?last=" + last
				}
				menu := get(t, base+"/api/chat/engine"+q)
				if menu["default"] != menu["current"] {
					t.Errorf("the menu marks %v default, and a new chat starts with %v", menu["default"], menu["current"])
				}
				c := m.Conv.Create(nil, "")
				body := hello(c.ID, map[string]any{"model": "m"})
				if last != "" {
					body["newChatEngine"] = last
				}
				post(t, base, body)
				if got := conversationEngine(m.Conv.Get(c.ID)); got != menu["default"] {
					t.Errorf("a new chat was answered by %q, the menu marks %v default", got, menu["default"])
				}
			})
		}
	}
}
