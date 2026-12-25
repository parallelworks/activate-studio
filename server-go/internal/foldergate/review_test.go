package foldergate

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRequestsThatNameTheSharedLibraryInAnotherWay are the review's probe
// (briefs/b2-gate-probe_test.go.txt) and their counterparts about another
// library: with the setting on, someone who does not administer the Studio
// is refused each request a handler would read as about the shared
// library, however the request puts it.
func TestRequestsThatNameTheSharedLibraryInAnotherWay(t *testing.T) {
	defer SetLookup(Location, func(_ *http.Request, id string) (string, bool) {
		lib := strings.TrimPrefix(id, "library:")
		lib, _, _ = strings.Cut(lib, "/")
		return lib, lib == "kb" || lib == "mine"
	})()
	att := func(rel string) string { return base64.RawURLEncoding.EncodeToString([]byte(rel)) }
	for _, c := range []struct {
		n, p, m, u, b string
		refused       bool
	}{
		{"control body kb", "POST /api/kb/delete", "POST", "/api/kb/delete", `{"library":"kb"}`, true},
		{"query own, body kb", "POST /api/kb/delete", "POST", "/api/kb/delete?library=mine", `{"library":"kb"}`, true},
		{"query kb, body own", "POST /api/kb/delete", "POST", "/api/kb/delete?library=kb", `{"library":"mine"}`, true},
		{"body key in capitals", "POST /api/chat/stream", "POST", "/api/chat/stream", `{"library":"mine","LIBRARY":"kb"}`, true},
		{"body key in capitals alone", "POST /api/chat/stream", "POST", "/api/chat/stream", `{"Library":"kb"}`, true},
		{"chat query own, body kb", "POST /api/chat/stream", "POST", "/api/chat/stream?library=mine", `{"library":"kb"}`, true},
		{"transfer library:main", "POST /api/transfers", "POST", "/api/transfers", `{"from":"library:main","to":"computer:x"}`, true},
		{"transfer nested", "POST /api/transfers", "POST", "/api/transfers", `{"action":"copy","source":{"location":"library:kb","paths":["many"]},"destination":{"location":"computer:x"}}`, true},
		{"transfer nested, deeper", "POST /api/transfers/plan", "POST", "/api/transfers/plan", `{"items":[{"source":{"location":"library:kb/a"}}]}`, true},
		{"attachment download", "GET /api/chat/attachments/{id}/download", "GET", "/api/chat/attachments/" + att("uploads/chat/a.txt") + "/download", "", true},
		{"attachment delete", "DELETE /api/chat/attachments/{id}", "DELETE", "/api/chat/attachments/" + att("uploads/chat/a.txt"), "", true},
		// The same about another library go on.
		{"own, query and body", "POST /api/kb/delete", "POST", "/api/kb/delete?library=mine", `{"library":"mine"}`, false},
		{"own chat", "POST /api/chat/stream", "POST", "/api/chat/stream", `{"library":["mine"]}`, false},
		{"own transfer", "POST /api/transfers", "POST", "/api/transfers", `{"action":"copy","source":{"location":"library:mine","paths":["a"]},"destination":{"location":"computer:x"}}`, false},
		{"own attachment", "GET /api/chat/attachments/{id}/download", "GET", "/api/chat/attachments/" + att("@mine/uploads/chat/a.txt") + "/download", "", false},
	} {
		r := httptest.NewRequest(c.m, c.u, strings.NewReader(c.b))
		r.Header.Set("Content-Type", "application/json")
		e, ok := Routes[c.p]
		if !ok {
			t.Errorf("%s: %s is not in the table", c.n, c.p)
			continue
		}
		if f := Decide(true, e, c.p, r, false); (f != nil) != c.refused {
			t.Errorf("%s: refused %v, want %v", c.n, f != nil, c.refused)
		}
	}
}
