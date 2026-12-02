package chat

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// useCurl has the scripts the Studio runs on a machine take path as the
// system's curl (/usr/bin/curl) for the test: a path that is not there
// sends them to the curl on the PATH, such as a test's stand-in.
func useCurl(t *testing.T, path string) {
	t.Helper()
	vars := []*string{&bridgeShim, &bridgeFetchScript, &bridgeReachProbe, &bridgeLook, &setupCurlCheck}
	was := make([]string, len(vars))
	for i, v := range vars {
		was[i] = *v
		*v = strings.ReplaceAll(*v, "/usr/bin/curl", path)
	}
	t.Cleanup(func() {
		for i, v := range vars {
			*v = was[i]
		}
	})
}

// noSystemCurl: the machine has no /usr/bin/curl, so the curl on the PATH
// is used, as before the Studio preferred the system's.
func noSystemCurl(t *testing.T) { useCurl(t, "/nonexistent/usr/bin/curl") }

// oldCurlFirst is a PATH whose first curl fails every TLS handshake, as an
// old Anaconda curl on OpenSSL 1.0.2 does against a TLS 1.3 front door,
// ahead of /usr/bin and /bin. It returns the PATH and that curl's path.
func oldCurlFirst(t *testing.T) (string, string) {
	t.Helper()
	if fi, err := os.Stat("/usr/bin/curl"); err != nil || fi.Mode()&0o111 == 0 {
		t.Skip("no /usr/bin/curl")
	}
	dir := t.TempDir()
	old := filepath.Join(dir, "curl")
	os.WriteFile(old, []byte("#!/bin/sh\n[ \"$1\" = -V ] && { echo 'curl 7.60.0 (x86_64-conda_cos6-linux-gnu) libcurl/7.60.0 OpenSSL/1.0.2o zlib/1.2.11'; exit 0; }\n"+
		"echo 'curl: (35) error:14094410:SSL routines:ssl3_read_bytes:sslv3 alert handshake failure' >&2\nprintf 000\nexit 35\n"), 0o755)
	return dir + ":/usr/bin:/bin", old
}

// The entry, the paste command and the reach check use /usr/bin/curl when
// an older curl comes first on the PATH, and reach the Studio with it.
func TestTheSystemCurlIsUsedOverAnOldOneFirstOnThePath(t *testing.T) {
	path, _ := oldCurlFirst(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/setup.sh") {
			io.WriteString(w, "echo set up\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`+"\n")
	}))
	defer srv.Close()
	dir := t.TempDir()
	pw := filepath.Join(dir, "pw")
	os.WriteFile(pw, []byte("#!/bin/sh\necho tok-1\n"), 0o755)
	env := []string{"PATH=" + dir + ":" + path, "HOME=" + dir}

	cmd := exec.Command("sh", "-c", bridgeShim, bridgeShimName, srv.URL+"/api/mcp", pw)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n")
	if out, err := cmd.Output(); err != nil || !strings.Contains(string(out), `"result"`) {
		t.Errorf("the entry: %v %q", err, out)
	}
	cmd = exec.Command("sh", "-c", bridgeFetch(srv.URL+"/api/mcp", "m-1", "platform.example"))
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "set up" {
		t.Errorf("the paste command: %v %q", err, out)
	}
	cmd = exec.Command("sh", "-c", bridgeReachProbe, "studio-reach", srv.URL+"/api/mcp")
	cmd.Env = env
	out, _ := cmd.Output()
	if a := readReach(string(out), srv.URL+"/api/mcp"); !a.OK {
		t.Errorf("the reach check: %+v %q", a, out)
	}
}

// When the system curl fails too, each says which curl it used, with its
// TLS library, and names the one first on the PATH it passed over.
func TestACurlFailureNamesTheCurlUsed(t *testing.T) {
	path, old := oldCurlFirst(t)
	dir := t.TempDir()
	pw := filepath.Join(dir, "pw")
	os.WriteFile(pw, []byte("#!/bin/sh\necho tok-1\n"), 0o755)
	env := []string{"PATH=" + dir + ":" + path, "HOME=" + dir}
	const url = "https://studio.invalid/api/mcp"

	msg, _ := shimSays(t, url, env...)
	if want := "The curl used: /usr/bin/curl, "; !strings.Contains(msg, want) || !strings.Contains(msg, "; "+old+", first on the PATH, was passed over.") || !strings.Contains(msg, "SSL/") {
		t.Errorf("the entry: %q", msg)
	}
	cmd := exec.Command("sh", "-c", bridgeFetch(url, "m-1", "platform.example"))
	cmd.Env = env
	out, _ := cmd.CombinedOutput()
	if s := string(out); !strings.Contains(s, "Used /usr/bin/curl, ") || !strings.Contains(s, ", not "+old+" first on the PATH.") {
		t.Errorf("the paste command: %q", s)
	}
	cmd = exec.Command("sh", "-c", bridgeReachProbe, "studio-reach", url)
	cmd.Env = env
	out, _ = cmd.Output()
	if a := readReach(string(out), url); a.OK || !strings.Contains(a.Why, "The curl used: /usr/bin/curl, ") || !strings.Contains(a.Why, old+", first on the PATH, was passed over.") {
		t.Errorf("the reach check: %+v", a)
	}

	// With no /usr/bin/curl the one on the PATH is used, and said to be
	// (noSystemCurl names /nonexistent/usr/bin/curl in its place).
	noSystemCurl(t)
	msg, _ = shimSays(t, url, env...)
	if want := "The curl used: " + old + ", OpenSSL/1.0.2o, as there is no /nonexistent/usr/bin/curl."; !strings.HasSuffix(msg, want) {
		t.Errorf("the entry with no system curl: %q, want %q", msg, want)
	}
}

// curlUsed's words for each case.
func TestCurlUsed(t *testing.T) {
	for _, c := range []struct{ used, tls, onPath, want string }{
		{"/usr/bin/curl", "OpenSSL/3.5.8", "/usr/bin/curl", "The curl used: /usr/bin/curl, OpenSSL/3.5.8."},
		{"/usr/bin/curl", "OpenSSL/3.5.8", "/opt/conda/bin/curl", "The curl used: /usr/bin/curl, OpenSSL/3.5.8; /opt/conda/bin/curl, first on the PATH, was passed over."},
		{"/opt/conda/bin/curl", "OpenSSL/1.1.1k", "/opt/conda/bin/curl", "The curl used: /opt/conda/bin/curl, OpenSSL/1.1.1k, as there is no /usr/bin/curl."},
		{"/usr/bin/curl", "", "", "The curl used: /usr/bin/curl, its TLS library unknown."},
		{"", "", "", ""},
	} {
		if got := curlUsed(c.used, c.tls, c.onPath); got != c.want {
			t.Errorf("%q", got)
		}
	}
}
