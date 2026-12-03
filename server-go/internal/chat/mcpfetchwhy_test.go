//go:build !windows

package chat

import (
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// clientCertServer is an HTTPS server that asks every client for a
// certificate, as a machine's curl cannot give: the TLS failure a machine
// meets when it cannot negotiate with the Studio's host. maxVersion picks
// how it fails: TLS 1.2 in the handshake (curl exit 35), TLS 1.3 after it
// (curl exit 56). ca is its certificate, for curl to trust it.
func clientCertServer(t *testing.T, maxVersion uint16) (url, ca string) {
	t.Helper()
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("echo reached")) }))
	s.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MaxVersion: maxVersion}
	s.Config.ErrorLog = nil
	s.StartTLS()
	t.Cleanup(s.Close)
	ca = filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0o644)
	return s.URL, ca
}

// pasteRuns runs the paste command for the Studio at studio (its MCP
// address), on a machine whose pw prints token (none: not signed in), with
// path's tools, and answers what it printed and whether it worked.
func pasteRuns(t *testing.T, studio, token, path string, env ...string) (string, bool) {
	t.Helper()
	dir := t.TempDir()
	pw := "#!/bin/sh\n[ \"$1 $2 $3\" = 'auth token --print' ] || exit 2\n"
	if token != "" {
		pw += "echo " + token + "\n"
	} else {
		pw += "echo \"[ERROR] no context configured; use 'pw auth' to authenticate\" >&2; exit 1\n"
	}
	os.WriteFile(filepath.Join(dir, "pw"), []byte(pw), 0o755)
	cmd := exec.Command("/bin/sh", "-c", bridgeFetch(studio, "m-laptop", "platform.example"))
	cmd.Env = append([]string{"PATH=" + dir + ":" + path, "HOME=" + dir}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// curlOnly is a PATH holder with sh's tools and curl, and no pw.
func curlOnly(t *testing.T) string {
	t.Helper()
	c, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl is not installed")
	}
	return filepath.Dir(c) + ":/usr/bin:/bin"
}

// The paste command says in plain words why it could not fetch the setup:
// pw not signed in (with the platform host to sign in to), no curl, a
// machine that cannot open a secure connection to the Studio's host (with
// the curl used and its TLS library), and what the Studio and ACTIVATE
// answered.
func TestThePasteCommandSaysWhyItFailed(t *testing.T) {
	path := curlOnly(t)
	// The curl on the PATH (no system curl), so "no curl" can be.
	noSystemCurl(t)
	pathCurl, _ := exec.LookPath("curl")
	status := func(code int, body string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			w.Write([]byte(body))
		}))
		t.Cleanup(s.Close)
		return s.URL + "/me/session/ada/studio/api/mcp"
	}
	tls12, ca12 := clientCertServer(t, tls.VersionTLS12)
	tls13, ca13 := clientCertServer(t, tls.VersionTLS13)
	host12 := strings.TrimPrefix(tls12, "https://")
	for _, c := range []struct {
		name, url, token, path string
		env                    []string
		want                   []string
	}{
		{"not signed in", status(200, "echo ran"), "", path, nil, []string{"studio: pw here is missing or not signed in to ACTIVATE. Run pw auth platform.example, then this again."}},
		{"no curl", status(200, "echo ran"), "tok", t.TempDir() + ":/bin-none", nil, []string{"studio: curl is not installed here."}},
		{"client certificate (TLS 1.2)", tls12 + "/api/mcp", "tok", path, []string{"CURL_CA_BUNDLE=" + ca12}, []string{"studio: this machine cannot open a secure connection to " + host12 + " (TLS, curl exit 35). Used " + pathCurl + ", ", "SSL/", ", no /nonexistent/usr/bin/curl."}}, // (the test's stand-in for /usr/bin/curl)
		{"client certificate (TLS 1.3)", tls13 + "/api/mcp", "tok", path, []string{"CURL_CA_BUNDLE=" + ca13}, []string{"cannot open a secure connection", "(TLS, curl exit 56)"}},
		{"untrusted certificate", tls12 + "/api/mcp", "tok", path, nil, []string{"cannot open a secure connection", "(TLS, curl exit ", "Used " + pathCurl + ", "}},
		// (curl says 60 or 35 by its version and TLS library; both are TLS.)
		{"401", status(401, "{}"), "tok", path, nil, []string{"studio: ACTIVATE refused the pw sign-in here (HTTP 401). Run pw auth platform.example, then this again."}},
		{"403", status(403, "{}"), "tok", path, nil, []string{"(HTTP 403)"}},
		{"409", status(409, "MCP access is off for this Studio."), "tok", path, nil, []string{"studio: MCP access is off for this Studio."}},
	} {
		if c.name == "no curl" {
			// sh's own tools, without curl.
			bin := t.TempDir()
			for _, tool := range []string{"sh", "cat", "rm", "mktemp", "tail"} {
				if p, err := exec.LookPath(tool); err == nil {
					os.Symlink(p, filepath.Join(bin, tool))
				}
			}
			c.path = bin
		}
		out, ok := pasteRuns(t, c.url, c.token, c.path, c.env...)
		if ok {
			t.Errorf("%s: worked: %s", c.name, out)
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: %q does not say %q", c.name, out, w)
			}
		}
		if strings.Contains(out, "curl: (") {
			t.Errorf("%s: curl's own error: %q", c.name, out)
		}
	}
	// And the setup runs when it comes.
	if out, ok := pasteRuns(t, status(200, "echo ran"), "tok", path); !ok || strings.TrimSpace(out) != "ran" {
		t.Errorf("setup: %v %q", ok, out)
	}
}

// The setup script the Studio serves says the same when pw or curl is
// missing.
func TestTheSetupScriptSaysWhatIsMissing(t *testing.T) {
	m, _, _ := setupStudio(t)
	r := httptest.NewRequest(http.MethodGet, bridgeScriptPath, nil)
	r.Header.Set("X-Forwarded-Host", "platform.example")
	w := httptest.NewRecorder()
	if err := m.bridgeScript(w, asViewer(r, bobProxy)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", w.Body.String())
	cmd.Env = []string{"PATH=" + t.TempDir(), "HOME=" + t.TempDir()}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "studio: "+whyNoPW) {
		t.Errorf("%v %q", err, out)
	}
}

// The entry's shim says the same of a host that asks for a client
// certificate, however curl reports it.
func TestTheEntrySaysWhenTLSFails(t *testing.T) {
	curlOnly(t)
	for _, v := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		url, ca := clientCertServer(t, v)
		host := strings.TrimPrefix(url, "https://")
		msg, _ := shimSays(t, url+"/api/mcp", "CURL_CA_BUNDLE="+ca)
		for _, w := range []string{"This machine cannot open a secure connection to " + host + " (TLS failed)", "asks for a client certificate", "openssl s_client -connect " + host} {
			if !strings.Contains(msg, w) {
				t.Errorf("TLS %x: %q does not say %q", v, msg, w)
			}
		}
	}
}

// The probe, run on the machine, tells a Studio it reaches (any HTTP
// answer, the session proxy's 401 among them) from one it cannot, and why.
func TestTheReachProbeSaysWhetherTheMachineReachesTheStudio(t *testing.T) {
	path := curlOnly(t)
	probe := func(url string, env ...string) bridgeReachT {
		cmd := exec.Command("/bin/sh", "-c", bridgeReachProbe, "studio-reach", url)
		cmd.Env = append([]string{"PATH=" + path}, env...)
		out, _ := cmd.Output()
		return readReach(string(out), url)
	}
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer ok.Close()
	if a := probe(ok.URL + "/api/mcp"); !a.OK || a.Status != 401 || a.Why != "" {
		t.Errorf("reached: %+v", a)
	}
	url, ca := clientCertServer(t, tls.VersionTLS13)
	host := strings.TrimPrefix(url, "https://")
	a := probe(url+"/api/mcp", "CURL_CA_BUNDLE="+ca)
	if a.OK || a.Exit != 56 || !strings.Contains(a.Why, "cannot open a secure connection to "+host) || !strings.Contains(a.Why, "openssl s_client -connect "+host) {
		t.Errorf("client certificate: %+v", a)
	}
	if a := readReach("@@reach 127 000\n", url); a.OK || a.Why != whyNoCurl {
		t.Errorf("no curl: %+v", a)
	}
	if a := readReach("Connection closed\n", url); a.OK || a.Why == "" {
		t.Errorf("no answer: %+v", a)
	}
}

// Set up for me says the same: pw there not signed in gets the chat's
// message and steps, a sign-in that expired says so, and a machine that
// cannot reach the Studio over HTTPS says why before anything is written
// there. What it found is kept for the offer.
func TestSetUpForMeSaysWhyItCouldNot(t *testing.T) {
	m, f, _ := setupStudio(t)
	f.who = ""
	f.whoErr = "[ERROR] no context configured; use 'pw auth' to authenticate"
	code, out := setupAs(t, m, bobProxy, `{"machineId":"m-bob"}`)
	msg, _ := out["error"].(string)
	if code != 409 || msg != pwcode.SignInMessageThen("bobs-cluster", m.authHost(), false, "Press Set up for me again.") || !strings.Contains(msg, "pw auth --with-api-key") {
		t.Errorf("not signed in: %d %q", code, msg)
	}
	f.whoErr = "[ERROR] Authentication has expired. Please authenticate again using 'pw auth'."
	if _, out := setupAs(t, m, bobProxy, `{"machineId":"m-bob"}`); !strings.Contains(out["error"].(string), "expired") {
		t.Errorf("expired: %q", out["error"])
	}
	f.who = "bob"
	f.reach = "@@reach 60 000 curl: (60) SSL certificate problem: unable to get local issuer certificate"
	code, out = setupAs(t, m, bobProxy, `{"machineId":"m-bob"}`)
	msg, _ = out["error"].(string)
	if code != 409 || !strings.HasPrefix(msg, "bobs-cluster cannot reach this Studio: This machine cannot open a secure connection to ") || !strings.Contains(msg, "curl exit 60: curl: (60) SSL") {
		t.Errorf("TLS: %d %q", code, msg)
	}
	if f.adds != 0 {
		t.Errorf("the entry was written: %d", f.adds)
	}
	if o := offersOf(t, m, bobProxy)["m-bob"]; o.Reach == nil || o.Reach.OK || o.Reach.Exit != 60 {
		t.Errorf("offer: %+v", o.Reach)
	}
	f.reach = ""
	if code, out := setupAs(t, m, bobProxy, `{"machineId":"m-bob","check":true}`); code != 200 || out["worked"] != true {
		t.Errorf("reached: %d %v", code, out)
	}
}
