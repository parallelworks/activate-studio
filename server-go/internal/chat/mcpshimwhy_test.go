//go:build !windows

package chat

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// shimSays runs the entry's shim with one tools/list to url, with env added
// to its environment, and answers the error message pw code is given and
// what the shim wrote to stderr.
func shimSays(t *testing.T, url string, env ...string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	pw := filepath.Join(dir, "pw")
	os.WriteFile(pw, []byte("#!/bin/sh\n[ \"$1 $2 $3\" = 'auth token --print' ] && echo tok-1\n"), 0o755)
	cmd := exec.Command("sh", "-c", bridgeShim, bridgeShimName, url, pw)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + dir}, env...)
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s %s", err, out, stderr.String())
	}
	var answer struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out, &answer); err != nil || answer.Error.Message == "" {
		t.Fatalf("not a JSON-RPC error: %q", out)
	}
	return answer.Error.Message, stderr.String()
}

// When no HTTP answer comes (curl's HTTP 000), pw code is told why, from
// curl's own exit code and message: a name that does not resolve, a refused
// connection, a certificate curl does not trust, a proxy it cannot find.
// The same line goes to stderr, which pw code logs. An answer that came is
// told by its status.
func TestTheEntrySaysWhyTheStudioDidNotAnswer(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	// A port nothing listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	tlsSrv := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsSrv.Close()
	status := func(code int) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		t.Cleanup(s.Close)
		return s.URL + "/me/session/ada/studio/api/mcp"
	}
	tlsHost := strings.TrimPrefix(tlsSrv.URL, "https://")
	for _, c := range []struct {
		name, url string
		env       []string
		want      []string
	}{
		{"dns", "https://studio.invalid/me/session/ada/studio/api/mcp", nil, []string{"cannot resolve studio.invalid (DNS)", "curl exit 6:", "resolve host"}},
		{"refused", "http://" + closed + "/api/mcp", nil, []string{"cannot connect to " + closed, "refused", "curl exit 7:"}},
		{"tls", tlsSrv.URL + "/api/mcp", nil, []string{"cannot open a secure connection to " + tlsHost + " (TLS failed)", "does not trust " + tlsHost + "'s certificate", "openssl s_client -connect " + tlsHost, "curl exit 60:"}},
		{"proxy", "https://studio.invalid/api/mcp", []string{"https_proxy=http://proxy.invalid:3128"}, []string{"could not resolve the proxy", "curl exit 5:"}},
		{"not found", status(404), nil, []string{"Nothing answers at http://", "(HTTP 404)"}},
		{"stopped", status(502), nil, []string{"ACTIVATE reached no Studio at http://", "(HTTP 502)"}},
	} {
		msg, logged := shimSays(t, c.url, c.env...)
		for _, w := range c.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: %q does not say %q", c.name, msg, w)
			}
		}
		if strings.Contains(msg, "HTTP 000") {
			t.Errorf("%s: %q", c.name, msg)
		}
		if strings.TrimSpace(logged) != "studio-mcp: "+msg {
			t.Errorf("%s: logged %q", c.name, logged)
		}
	}
}

// A message curl wrote with quotes, backslashes or control characters
// still makes one line of JSON.
func TestTheEntrysErrorIsAlwaysJSON(t *testing.T) {
	noSystemCurl(t)
	dir := t.TempDir()
	curl := filepath.Join(dir, "curl")
	os.WriteFile(curl, []byte("#!/bin/sh\nprintf 'curl: (28) \"odd\" \\\\ \\033[1mtext\\n\\tmore\\n' >&2\nprintf 000\nexit 28\n"), 0o755)
	msg, _ := shimSays(t, "https://studio.example/api/mcp", "PATH="+dir+":/usr/bin:/bin")
	if !strings.Contains(msg, "The connection to studio.example timed out") || !strings.Contains(msg, "curl exit "+strconv.Itoa(28)+": curl: (28) odd") {
		t.Errorf("%q", msg)
	}
}

// An entry "Set up for me" made, read back from pw code, is this Studio's
// current one: the session loop it went through drops the shim's final
// newline, which must not make it look out of date and be written again.
func TestAnEntryWithoutTheFinalNewlineIsCurrent(t *testing.T) {
	e := &bridgeEntry{}
	e.Config.Command = "sh"
	e.Config.Args = []string{"-c", strings.TrimRight(bridgeShim, "\n"), bridgeShimName, "https://platform.example/me/session/ada/studio/api/mcp", "/home/x/pw"}
	if _, ours, current := e.target(); !ours || !current {
		t.Errorf("ours %v current %v", ours, current)
	}
	e.Config.Args[1] = "echo old"
	if _, _, current := e.target(); current {
		t.Error("another shim counts as current")
	}
}
