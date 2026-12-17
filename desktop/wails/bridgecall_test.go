package main

import (
	"encoding/json"
	"testing"
)

// A pop-up page's call is answered as Wails answers the main window's: the
// method's result, or its error, under the call's id; the self test's
// methods are refused there.
func TestBridgeCall(t *testing.T) {
	a := &App{zoom: 1}
	b := &Bridge{app: a}
	notTest := func(m string) bool { return len(m) < 4 || m[:4] != "Test" }
	answer := func(msg string) map[string]any {
		t.Helper()
		s, ok := bridgeCall(b, msg, notTest)
		if !ok {
			t.Fatalf("no answer to %s", msg)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := answer(`C{"name":"main.Bridge.OpenExternal","args":["file:///etc/passwd"],"callbackID":"c1"}`); m["callbackid"] != "c1" || m["error"] != "not a web address" {
		t.Fatalf("OpenExternal: %v", m)
	}
	if m := answer(`C{"name":"main.Bridge.TestLog","args":["x"],"callbackID":"c2"}`); m["error"] == nil {
		t.Fatalf("TestLog from a pop-up: %v", m)
	}
	if m := answer(`C{"name":"main.Bridge.Nope","args":[],"callbackID":"c3"}`); m["error"] == nil {
		t.Fatalf("an unknown method: %v", m)
	}
	if m := answer(`C{"name":"main.Bridge.OpenExternal","args":[],"callbackID":"c4"}`); m["error"] == nil {
		t.Fatalf("too few arguments: %v", m)
	}
	if _, ok := bridgeCall(b, `{"not":"a call"}`, notTest); ok {
		t.Fatal("answered a message that is not a call")
	}
}

func TestStudioPage(t *testing.T) {
	const origin = "http://127.0.0.1:4180"
	for raw, want := range map[string]bool{
		"": true, "about:blank": true, "blob:http://127.0.0.1:4180/x": true,
		"http://127.0.0.1:4180/?embed=run": true,
		"blob:https://example.com/x":       false,
		"blob:":                            false,
		"http://127.0.0.1:9/":              false, "https://127.0.0.1:4180/": false, "https://example.com/": false,
		"http://localhost:4180/": false, "mailto:a@b.c": false, "file:///c:/x": false,
	} {
		if got := studioPage(raw, origin); got != want {
			t.Errorf("studioPage(%q) = %v", raw, got)
		}
	}
	// Only the Studio's own pages call the shell: not a session's page, and
	// not about:blank, which a session's page can open and write into.
	for raw, want := range map[string]bool{
		"http://127.0.0.1:4180/": true, "http://127.0.0.1:4180/?embed=run": true,
		"about:blank": false, "": false, "blob:http://127.0.0.1:4180/x": false,
		"http://127.0.0.1:4181/": false, "https://example.com/": false,
	} {
		if got := onStudioOrigin(raw, origin); got != want {
			t.Errorf("onStudioOrigin(%q) = %v", raw, got)
		}
	}
	if onStudioOrigin("http://127.0.0.1:4180/", "") {
		t.Error("no listener yet, but a page counted as the Studio's")
	}
}
