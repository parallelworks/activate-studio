package main

// bridgeCall answers a call a page makes to the shell the way Wails answers
// the main window's (shell/shim.js speaks Wails' protocol directly): msg is
// 'C' followed by {"name": "main.Bridge.<Method>", "args": [...],
// "callbackID": "..."}, and the answer is the JSON that window.wails.Callback
// takes, {"callbackid", "result", "error"}. The Windows pop-up windows use it
// (popup_windows.go): their web views are not Wails', so Wails never sees
// their messages. allowed says which methods such a page may call; ok is
// false for a message that is not a call.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
)

func bridgeCall(b *Bridge, msg string, allowed func(method string) bool) (answer string, ok bool) {
	if !strings.HasPrefix(msg, "C") {
		return "", false
	}
	var call struct {
		Name       string            `json:"name"`
		Args       []json.RawMessage `json:"args"`
		CallbackID string            `json:"callbackID"`
	}
	if err := json.Unmarshal([]byte(msg[1:]), &call); err != nil || call.CallbackID == "" {
		return "", false
	}
	result, err := callBridge(b, call.Name, call.Args, allowed)
	out := map[string]any{"callbackid": call.CallbackID, "result": result}
	if err != nil {
		out["error"] = err.Error()
	}
	j, jerr := json.Marshal(out)
	if jerr != nil {
		j, _ = json.Marshal(map[string]any{"callbackid": call.CallbackID, "error": jerr.Error()})
	}
	return string(j), true
}

var errorType = reflect.TypeOf((*error)(nil)).Elem()

func callBridge(b *Bridge, name string, args []json.RawMessage, allowed func(string) bool) (any, error) {
	method, found := strings.CutPrefix(name, "main.Bridge.")
	if !found || (allowed != nil && !allowed(method)) {
		return nil, fmt.Errorf("%s is not available here", name)
	}
	m := reflect.ValueOf(b).MethodByName(method)
	if !m.IsValid() {
		return nil, fmt.Errorf("no method %s", name)
	}
	t := m.Type()
	if len(args) != t.NumIn() {
		return nil, fmt.Errorf("%s takes %d arguments, not %d", name, t.NumIn(), len(args))
	}
	in := make([]reflect.Value, len(args))
	for i, raw := range args {
		v := reflect.New(t.In(i))
		if err := json.Unmarshal(raw, v.Interface()); err != nil {
			return nil, fmt.Errorf("%s argument %d: %w", name, i+1, err)
		}
		in[i] = v.Elem()
	}
	out := m.Call(in)
	var result any
	var err error
	for _, o := range out {
		if o.Type().Implements(errorType) && o.Type().Kind() == reflect.Interface {
			if !o.IsNil() {
				err = o.Interface().(error)
			}
			continue
		}
		result = o.Interface()
	}
	return result, err
}

// studioPage is whether raw is one of the Studio's own pages, which a pop-up
// shows in a window of the app: the shell's listener (origin, proxy.go), and
// the about:blank and blob: pages a Studio page opens, which are its own.
// window.open with no address, then setting the location, is how a session
// is popped out (web/src/sideBySide.ts), so that page may be anywhere.
func studioPage(raw, origin string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "about":
		return true
	case "blob":
		return u.Opaque != "" && onStudioOrigin(u.Opaque, origin)
	}
	return onStudioOrigin(raw, origin)
}

// onStudioOrigin is whether raw is a page on the shell's listener itself:
// only such a page may call the shell from a pop-up, as Wails lets only the
// Studio's own origin call it from the main window. A pop-up's page may be a
// session anywhere, and about:blank takes its opener's origin, so neither
// is enough.
func onStudioOrigin(raw, origin string) bool {
	u, err := url.Parse(raw)
	return err == nil && origin != "" && u.Scheme+"://"+u.Host == origin
}
