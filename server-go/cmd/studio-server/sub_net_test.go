package main

import (
	"bytes"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// The test binary as the server's own: with STUDIO_TEST_DISPATCH set it is
// the helper process its arguments name.
func TestMain(m *testing.M) {
	if os.Getenv("STUDIO_TEST_DISPATCH") == "1" {
		code, ok := dispatchSubcommand()
		if !ok {
			code = 99
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// Pictures are described over the certificates the server trusts, not the
// system's alone: with STUDIO_SYSTEM_CA=0 the one installed on the system
// (SSL_CERT_FILE here) is refused in the extraction pass as it is in chat,
// which shows the pass reads the same list.
func TestPicturesAreDescribedOverTheServersCertificates(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("SSL_CERT_FILE names the system's certificates on Linux only")
	}
	var asked atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"a red dot\"}\n\n")
	}))
	defer srv.Close()
	dir := t.TempDir()
	pemFile := filepath.Join(dir, "system.pem")
	os.WriteFile(pemFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644)
	kb := filepath.Join(dir, "kb")
	os.Mkdir(kb, 0o755)
	os.WriteFile(filepath.Join(kb, "dot.png"), append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, extract.MinImageBytes+1)...), 0o644)
	for _, c := range []struct {
		systemCA string
		asked    int32
	}{{"", 1}, {"0", 0}} {
		asked.Store(0)
		cmd := exec.Command(os.Args[0], "extract", "--kb-root", kb, "--extract-cache", t.TempDir(), "--no-ocr", "--jobs", "1")
		cmd.Env = append(os.Environ(), "STUDIO_TEST_DISPATCH=1", "INDEX_BASE="+t.TempDir(), "STUDIO_EXTRACTORS=",
			"ADE_VISION_MODEL=m", "STUDIO_VISION_KEY=k", "PW_GATEWAY_URL="+srv.URL,
			"SSL_CERT_FILE="+pemFile, "SSL_CERT_DIR="+t.TempDir(), "STUDIO_SYSTEM_CA="+c.systemCA,
			"HTTPS_PROXY=", "https_proxy=", "HTTP_PROXY=", "http_proxy=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("STUDIO_SYSTEM_CA=%q: %v\n%s", c.systemCA, err, out)
		}
		if n := asked.Load(); n != c.asked {
			t.Errorf("STUDIO_SYSTEM_CA=%q: the gateway was asked %d times, want %d\n%s", c.systemCA, n, c.asked, out)
		}
	}
}

// Every helper that calls a model endpoint sets the certificates up before
// it runs. With a proxy set, netx.Setup also names this host in NO_PROXY,
// which is what shows here that it ran.
func TestHelpersThatReachOutSetTheirCertificatesUp(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	for name, want := range map[string]bool{"extract": true, "embed": true, "text": false} {
		t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
		t.Setenv("NO_PROXY", "")
		t.Setenv("no_proxy", "")
		c := subcommands[name]
		run := c
		run.Run = func([]string, io.Reader, io.Writer, io.Writer) int { return 0 }
		subcommands[name] = run
		os.Args = []string{"studio-server", name}
		_, ok := dispatchSubcommand()
		subcommands[name] = c
		if !ok {
			t.Fatalf("%s is not a subcommand", name)
		}
		if got := strings.Contains(os.Getenv("NO_PROXY"), "127.0.0.1"); got != want {
			t.Errorf("%s: certificates set up %v, want %v", name, got, want)
		}
	}
}
