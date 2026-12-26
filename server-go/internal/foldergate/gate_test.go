package foldergate

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBodyIsKeptWhole: the gate reads a JSON body to find its library and
// puts it back, so the route reads it whole, a large one included.
func TestBodyIsKeptWhole(t *testing.T) {
	e := Entry{Reach: Reads, Target: LibParam, Piece: 99}
	for _, body := range []string{
		`{"library":"desktop","path":"a"}`,
		`{"library":"desktop","pad":"` + strings.Repeat("x", bodyLimit+10) + `"}`,
	} {
		r := httptest.NewRequest("POST", "/api/kb/download-items", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		f := Decide(true, e, "POST /api/kb/download-items", r, false)
		got, _ := io.ReadAll(r.Body)
		if string(got) != body {
			t.Fatalf("body of %d bytes came back as %d", len(body), len(got))
		}
		// The small one names another library; the large one is not read
		// and counts as the shared library.
		if (f == nil) != (len(body) < bodyLimit) {
			t.Errorf("body of %d bytes: refused %v", len(body), f != nil)
		}
	}
}

// TestHowRequestsNameTheirLibrary covers each Target.
func TestHowRequestsNameTheirLibrary(t *testing.T) {
	// The person's own libraries' locations, as transfers knows them.
	t.Cleanup(SetLookup(Location, func(_ *http.Request, loc string) (string, bool) {
		if strings.HasPrefix(loc, "library:desktop") {
			return "desktop", true
		}
		return "", false
	}))
	for _, c := range []struct {
		target  Target
		pattern string
		url     string
		body    string
		shared  bool
	}{
		{LibParam, "GET /api/kb/tree", "/api/kb/tree", "", true},
		{LibParam, "GET /api/kb/tree", "/api/kb/tree?library=kb", "", true},
		{LibParam, "GET /api/kb/tree", "/api/kb/tree?library=all&path=kb/a", "", true},
		{LibParam, "GET /api/kb/tree", "/api/kb/tree?library=desktop", "", false},
		{LibParam, "POST /api/kb/move", "/api/kb/move", `{"library":"desktop"}`, false},
		{LibParam, "POST /api/kb/move", "/api/kb/move", `{"library":""}`, true},
		{Scope, "GET /api/search", "/api/search?library=desktop,projects", "", false},
		{Scope, "GET /api/search", "/api/search?library=desktop&library=kb", "", true},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":["desktop","ALL"]}`, true},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":["desktop"]}`, false},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":[]}`, true},   // no scope: every library
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":null}`, true}, // no scope, as without the key
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":null,"pwcodeLibrary":"kb"}`, true},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":["desktop",7]}`, true},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":["desktop"],"pwcodeLibrary":"kb"}`, true},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":["desktop"],"pwcodeLibrary":" KB "}`, true},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":["desktop"],"pwcodeLibrary":""}`, false},
		{Scope, "POST /api/chat/stream", "/api/chat/stream", `{"library":["desktop"],"pwcodeLibrary":"desktop"}`, false},
		{Scope, "POST /api/libraries/cited", "/api/libraries/cited", `{"libraries":["desktop"]}`, false},
		{Scope, "POST /api/libraries/cited", "/api/libraries/cited", `{"libraries":[]}`, true},
		{Scope, "POST /api/libraries/cited", "/api/libraries/cited", `{"libraries":"docs"}`, true}, // not a list: every library to the handler
		{Scope, "POST /api/libraries/cited", "/api/libraries/cited", `{"library":"desktop","libraries":["kb"]}`, true},
		{LibParam, "GET /api/kb/tree", "/api/kb/tree?library=%20kb", "", true},
		{LibParam, "GET /api/kb/tree", "/api/kb/tree?library=%C2%A0KB", "", true},
		{IDPath, "GET /api/libraries/{id}/topology", "/api/libraries/%20kb/topology", "", true},
		{IDPath, "GET /api/libraries/{id}/topology", "/api/libraries/Kb%09/topology", "", true},
		{IDPath, "GET /api/libraries/{id}/topology", "/api/libraries/kb%2Fx/topology", "", false}, // one part, "kb/x": no library
		{Location, "GET /api/transfers/browse", "/api/transfers/browse?location=library:%20KB/a", "", true},
		{IDPath, "GET /api/libraries/{id}/topology", "/api/libraries/kb/topology", "", true},
		{IDPath, "GET /api/libraries/{id}/topology", "/api/libraries/desktop/topology", "", false},
		{Location, "GET /api/transfers/browse", "/api/transfers/browse?location=library:kb", "", true},
		{Location, "POST /api/transfers", "/api/transfers", `{"source":"library:kb/Projects","destination":"bucket:x"}`, true},
		{Location, "POST /api/transfers", "/api/transfers", `{"source":"library:desktop","destination":"bucket:x"}`, false},
		{Link, "GET /api/links/{id}", "/api/links/abc", "", true}, // no Lookup: counted in
		{Shared, "GET /api/kb/topology", "/api/kb/topology?library=desktop", "", true},
		{Unknown, "POST /v1/chat/completions", "/v1/chat/completions", "", true},
	} {
		var r = httptest.NewRequest(strings.Fields(c.pattern)[0], c.url, nil)
		if c.body != "" {
			r = httptest.NewRequest("POST", c.url, strings.NewReader(c.body))
			r.Header.Set("Content-Type", "application/json")
		}
		if got := touches(Entry{Reach: Reads, Target: c.target}, c.pattern, r); got != c.shared {
			t.Errorf("%s %s %s: about the shared library %v, want %v", c.pattern, c.url, c.body, got, c.shared)
		}
	}
	// A route that reads its libraries from one key only is judged by it:
	// another key names nothing there, so the request is every library.
	cited := Entry{Reach: Reads, Target: Scope, Keys: []string{"libraries"}}
	for body, want := range map[string]bool{
		`{"library":"desktop"}`:                          true,
		`{"library":["desktop"]}`:                        true,
		`{"libraries":["desktop"]}`:                      false,
		`{"library":"kb","libraries":["desktop"]}`:       false,
		`{"libraries":["desktop"],"pwcodeLibrary":"kb"}`: false,
		`{"libraries":["desktop","kb"]}`:                 true,
	} {
		r := httptest.NewRequest("POST", "/api/libraries/cited", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if got := touches(cited, "POST /api/libraries/cited", r); got != want {
			t.Errorf("cited %s: about the shared library %v, want %v", body, got, want)
		}
	}
	// null names no library, as Go's decoding reads it: the request is as
	// one without the key, which keeps the others only where a route then
	// reads every library (Entry.Every).
	chat := Entry{Reach: Reads, Target: Scope, Others: true, Every: true}
	search := Entry{Reach: Reads, Target: Scope, Others: true}
	for _, c := range []struct {
		e    Entry
		body string
		want bool
	}{
		{chat, `{"library":null}`, true},
		{chat, `{}`, true},
		{chat, `{"library":null,"pwcodeLibrary":"kb"}`, false},
		{chat, `{"library":"kb"}`, false},
		{search, `{"library":null}`, false},
		{search, `{}`, false},
	} {
		r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		if got := KeepsOthers(c.e, r); got != c.want {
			t.Errorf("every %v %s: keeps the others %v, want %v", c.e.Every, c.body, got, c.want)
		}
	}
	// A Lookup decides for the ids it knows.
	defer SetLookup(Upload, func(_ *http.Request, id string) (string, bool) {
		return map[string]string{"u1": "desktop", "u2": "kb"}[id], id == "u1" || id == "u2"
	})()
	for id, want := range map[string]bool{"u1": false, "u2": true, "u3": true} {
		r := httptest.NewRequest("PUT", "/api/kb/upload-parts/"+id+"/1", nil)
		if got := touches(Entry{Reach: Changes, Target: Upload}, "PUT /api/kb/upload-parts/{id}/{n}", r); got != want {
			t.Errorf("upload %s: about the shared library %v, want %v", id, got, want)
		}
	}
}
