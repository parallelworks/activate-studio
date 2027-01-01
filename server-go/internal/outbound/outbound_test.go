package outbound

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

func TestServes(t *testing.T) {
	own := &sessions.SessionRow{URL: "https://speakrail.sessions.example/", OwnHost: true}
	path := &sessions.SessionRow{URL: "https://platform.example/me/session/alex/voice/"}
	for _, c := range []struct {
		s      *sessions.SessionRow
		target string
		want   bool
	}{
		{own, "https://speakrail.sessions.example", true},
		{own, "https://SPEAKRAIL.sessions.example/live", true},
		{own, "https://sessions.example", false},
		{own, "https://speakrail.sessions.example.other.example", false},
		{own, "https://speakrail.sessions.example:8443", false},
		{own, "https://speakrail.sessions.example@other.example", false},
		{path, "https://platform.example/me/session/alex/voice", true},
		{path, "https://platform.example/me/session/alex/voice2", false},
		{path, "https://platform.example", false},
		// Not the platform's, whatever the list says of a path.
		{&sessions.SessionRow{URL: "https://elsewhere.example/app"}, "https://elsewhere.example/app", false},
		{&sessions.SessionRow{URL: "http://speakrail.sessions.example/", OwnHost: true}, "http://speakrail.sessions.example", false},
		{&sessions.SessionRow{}, "https://speakrail.sessions.example", false},
	} {
		u, err := url.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := serves(c.s, u, "platform.example"); got != c.want {
			t.Errorf("%s at %s: %v", c.s.URL, c.target, got)
		}
	}
}

func TestParseHeader(t *testing.T) {
	for typed, want := range map[string]string{
		"abc":                       "Authorization|Bearer abc",
		" Bearer abc ":              "Authorization|Bearer abc",
		"x-api-key: abc def":        "X-Api-Key|abc def",
		"Authorization: Basic eA==": "Authorization|Basic eA==",
		"a:b":                       "Authorization|Bearer a:b",
		"two words":                 "",
		"Host: evil":                "",
		"Cookie: a=b":               "",
		"X-PW-User-Token: x":        "",
		"Sec-WebSocket-Key: x":      "",
		"abc\r\nX-Other: y":         "",
		"caf\u00e9":                 "",
	} {
		h, v, err := ParseHeader(typed)
		got := h + "|" + v
		if err != nil {
			got = ""
		}
		if got != want {
			t.Errorf("%q: %q, want %q", typed, got, want)
		}
	}
}

// What is stored is for one origin, sealed on disk, and never sent back.
func TestStore(t *testing.T) {
	dir := t.TempDir()
	mux := http.NewServeMux()
	admin := true
	routes(mux, &app.App{}, NewStore(dir), func(*http.Request) (bool, string) { return admin, "Only administrators." })
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	const read = "/api/service-credential?url=https://voice.example/live"
	if code, body := call("GET", read, ""); code != 200 || !strings.Contains(body, `"stored":false`) {
		t.Fatalf("nothing stored: %d %s", code, body)
	}
	if code, body := call("PUT", "/api/service-credential", `{"url":"https://Voice.example:443","value":"x-key: s3cret"}`); code != 200 || strings.Contains(body, "s3cret") {
		t.Fatalf("storing: %d %s", code, body)
	}
	if code, body := call("GET", read, ""); code != 200 || !strings.Contains(body, `"header":"X-Key"`) || strings.Contains(body, "s3cret") {
		t.Fatalf("stored: %d %s", code, body)
	}
	b, err := os.ReadFile(filepath.Join(dir, StoreName))
	if err != nil || strings.Contains(string(b), "s3cret") {
		t.Fatalf("on disk: %s %v", b, err)
	}
	if st, _ := os.Stat(filepath.Join(dir, StoreName)); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	for at, want := range map[string]string{"https://voice.example/x": "s3cret", "http://voice.example": "", "https://voice.example:8443": "", "https://other.example": ""} {
		u, _ := url.Parse(at)
		if _, v, _ := NewStore(dir).Get(u); v != want {
			t.Errorf("%s: %q", at, v)
		}
	}
	for _, bad := range []string{`{"url":"http://voice.example","value":"x"}`, `{"url":"https://127.0.0.1:8770","value":"x"}`, `{"url":"https://voice.example","value":"Host: x"}`, `nope`} {
		if code, _ := call("PUT", "/api/service-credential", bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, body := call("PUT", "/api/service-credential", `{"url":"https://voice.example","value":""}`); code != 200 || !strings.Contains(body, `"stored":false`) {
		t.Errorf("forgetting: %d %s", code, body)
	}
	admin = false
	if code, _ := call("GET", read, ""); code != 403 {
		t.Errorf("not an administrator reading: %d", code)
	}
	if code, _ := call("PUT", "/api/service-credential", `{"url":"https://voice.example","value":"x"}`); code != 403 {
		t.Errorf("not an administrator storing: %d", code)
	}
}
