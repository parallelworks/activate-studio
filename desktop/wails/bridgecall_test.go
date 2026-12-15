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

func TestIsStudioURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"": true, "about:blank": true, "blob:http://127.0.0.1:4180/x": true,
		"http://127.0.0.1:4180/?embed=run": true, "https://127.0.0.1:9/": true,
		"https://example.com/": false, "http://localhost:4180/": false, "mailto:a@b.c": false, "file:///c:/x": false,
	} {
		if got := isStudioURL(raw); got != want {
			t.Errorf("isStudioURL(%q) = %v", raw, got)
		}
	}
}
