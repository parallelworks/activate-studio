//go:build linux

package pikoinstall

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/tryagain"
)

// TestAnEndpointsChatsGoNowhereElse holds the dialog's sentence ("With this
// endpoint and no sign-in, piko sends your chats to <host> and nowhere
// else") to what piko does. PIKO_TRACE names the programs to trace,
// comma-separated: a pw (pw piko …, pw code daemon), or a standalone piko
// (piko …, piko daemon). Each runs in a network of its own, loopback only,
// with every DNS question logged and refused and every connect() of it and
// its children traced (strace -f): the endpoint is handed over, its models
// listed, a turn run through the daemon the way the Studio's endpoint
// daemon starts it (no sign-in, a folder of its own), then the daemon left
// idle for PIKO_TRACE_IDLE (30s by default). Every connection must go to
// the stand-in endpoint, and no name may be asked for.
func TestAnEndpointsChatsGoNowhereElse(t *testing.T) {
	progs := os.Getenv("PIKO_TRACE")
	if progs == "" {
		t.Skip("PIKO_TRACE names no program to trace")
	}
	if os.Getenv("PIKO_TRACE_INSIDE") == "" {
		if _, err := exec.LookPath("strace"); err != nil {
			t.Fatal("strace is not here, and the trace needs it")
		}
		if progs == "fetch" {
			// CI: pw as the Studio installs it from PIKO_REAL_PLATFORM, and
			// piko 0.14.0 from its release, checked against its SHA-256.
			progs = fetchPW(t) + "," + fetchPiko014(t)
		}
		// Into a network of its own: loopback only, and a mount namespace
		// for resolv.conf.
		cmd := exec.Command("unshare", "-rmn", "--", os.Args[0], "-test.run=^TestAnEndpointsChatsGoNowhereElse$", "-test.v", "-test.count=1")
		cmd.Env = append(os.Environ(), "PIKO_TRACE_INSIDE=1", "PIKO_TRACE="+progs)
		out, err := cmd.CombinedOutput()
		for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			t.Log(line)
		}
		if err != nil {
			t.Fatalf("in its own network: %v", err)
		}
		return
	}
	if out, err := exec.Command("ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		t.Fatalf("loopback: %v %s", err, out)
	}
	dns := askedNames(t)
	idle := 30 * time.Second
	if d, err := time.ParseDuration(os.Getenv("PIKO_TRACE_IDLE")); err == nil {
		idle = d
	}
	for _, prog := range strings.Split(progs, ",") {
		t.Run(filepath.Base(prog), func(t *testing.T) { traceEndpoint(t, prog, dns, idle) })
	}
}

// fetchPW installs pw as a person's click would, from the platform that
// PIKO_REAL_PLATFORM names, checked with the release key, and gives its
// path.
func fetchPW(t *testing.T) string {
	t.Helper()
	host := os.Getenv("PIKO_REAL_PLATFORM")
	if host == "" {
		t.Fatal("PIKO_TRACE=fetch needs PIKO_REAL_PLATFORM")
	}
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on", "STUDIO_PIKO_PLATFORM_URL": "https://" + host})
	mux := http.NewServeMux()
	m.Routes(mux)
	src, err := m.source()
	if err != nil {
		t.Fatal(err)
	}
	untilRead(t, src, "pw", func() error {
		if w := call(mux, "POST", "/api/piko/install", `{"install":true}`); w.Code != http.StatusAccepted {
			return dialogError{w.Code, w.Body.String(), w.Code == http.StatusUnprocessableEntity}
		}
		return nil
	})
	deadline := time.Now().Add(10 * time.Minute)
	for p := m.Progress(); p.Phase != PhaseDone; p = m.Progress() {
		if p.Phase == PhaseFailed || time.Now().After(deadline) {
			t.Fatalf("pw: %+v", p)
		}
		time.Sleep(200 * time.Millisecond)
	}
	pw := filepath.Join(m.Dir(), "pw")
	out, err := exec.Command(pw, "--version").CombinedOutput()
	t.Logf("pw from %s, by its manifest's SHA-256 and signature: %s %v", host, strings.TrimSpace(string(out)), err)
	return pw
}

// piko014 is piko 0.14.0's Linux release, by its published SHA-256.
var piko014 = map[string]string{
	"amd64": "67abcc6691e375faf3e0bd8470b3d390f1e7964ace7f702c850944787bbbf794",
	"arm64": "97542eff27afa50c409891e39319d051a90f646db4d13d42a7a60cd54447b332",
}

// fetchPiko014 downloads piko 0.14.0 from its release over https, following
// GitHub's redirect to its own downloads and no other, keeps it only if
// its SHA-256 is the one above, and gives the path of its piko.
func fetchPiko014(t *testing.T) string {
	t.Helper()
	sum, ok := piko014[runtime.GOARCH]
	if !ok {
		t.Fatalf("no piko 0.14.0 for %s", runtime.GOARCH)
	}
	c := &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(r *http.Request, _ []*http.Request) error {
		if r.URL.Scheme != "https" || !strings.HasSuffix(r.URL.Hostname(), ".githubusercontent.com") {
			return fmt.Errorf("a redirect to %s", r.URL.Host)
		}
		return nil
	}}
	// Tried again where GitHub fails for a moment (internal/tryagain).
	b := tryagain.Read(t, "piko 0.14.0", func() ([]byte, error) {
		r, err := c.Get("https://github.com/parallelworks/piko/releases/download/v0.14.0/piko_0.14.0_linux_" + runtime.GOARCH + ".tar.gz")
		if err != nil {
			return nil, err
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GitHub answered %s", r.Status)
		}
		return io.ReadAll(io.LimitReader(r.Body, 200<<20))
	})
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != sum {
		t.Fatalf("piko 0.14.0's SHA-256 is %s, not %s", got, sum)
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			t.Fatalf("no piko in the release: %v", err)
		}
		if filepath.Base(h.Name) == "piko" && h.Typeflag == tar.TypeReg {
			p := filepath.Join(t.TempDir(), "piko")
			f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(f, io.LimitReader(tr, 200<<20))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
}

// askedNames points this namespace's resolv.conf at a resolver on loopback
// that refuses every question and keeps the names asked for.
func askedNames(t *testing.T) *dnsLog {
	t.Helper()
	conf := filepath.Join(t.TempDir(), "resolv.conf")
	os.WriteFile(conf, []byte("nameserver 127.0.0.1\n"), 0o644)
	if err := syscall.Mount(conf, "/etc/resolv.conf", "", syscall.MS_BIND, ""); err != nil {
		t.Fatalf("resolv.conf: %v", err)
	}
	l := &dnsLog{}
	pc, err := net.ListenPacket("udp", "127.0.0.1:53")
	if err != nil {
		t.Fatalf("dns: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:53")
	if err != nil {
		t.Fatalf("dns over tcp: %v", err)
	}
	t.Cleanup(func() { pc.Close(); ln.Close() })
	go func() {
		b := make([]byte, 4096)
		for {
			n, a, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			l.add(dnsName(b[:n]))
			if n > 3 {
				r := append([]byte{}, b[:n]...)
				r[2], r[3] = 0x81, 0x85 // a response, REFUSED
				pc.WriteTo(r, a)
			}
		}
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			b := make([]byte, 4096)
			n, _ := c.Read(b)
			if n > 2 {
				l.add(dnsName(b[2:n]))
			}
			c.Close()
		}
	}()
	return l
}

type dnsLog struct {
	mu    sync.Mutex
	names []string
}

func (l *dnsLog) add(name string) {
	l.mu.Lock()
	l.names = append(l.names, name)
	l.mu.Unlock()
}

func (l *dnsLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.names
	l.names = nil
	return n
}

// dnsName is the name a DNS question asks for.
func dnsName(q []byte) string {
	var parts []string
	for i := 12; i < len(q) && q[i] != 0; {
		n := int(q[i])
		if i+1+n > len(q) {
			break
		}
		parts = append(parts, string(q[i+1:i+1+n]))
		i += 1 + n
	}
	if len(parts) == 0 {
		return "?"
	}
	return strings.Join(parts, ".")
}

// traceEndpoint runs one program through the endpoint's steps under strace,
// and checks where it connected.
func traceEndpoint(t *testing.T, prog string, dns *dnsLog, idle time.Duration) {
	standalone := filepath.Base(prog) == "piko"
	cli := func(args ...string) []string {
		if standalone {
			return args
		}
		return append([]string{"piko"}, args...)
	}
	daemon := func(verb string) []string {
		if standalone {
			return []string{"daemon", verb}
		}
		return []string{"code", "daemon", verb}
	}
	stand := &endpointStand{token: "tok-trace"}
	srv := httptest.NewServer(stand)
	defer srv.Close()
	dir := t.TempDir()
	home, state := filepath.Join(dir, "home"), filepath.Join(dir, "state")
	signIn := filepath.Join(state, "no-sign-in")
	os.MkdirAll(home, 0o700)
	os.MkdirAll(signIn, 0o700)
	os.Chmod(signIn, 0o500)
	tok := filepath.Join(dir, "token")
	os.WriteFile(tok, []byte("tok-trace\n"), 0o600)
	env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_STATE_HOME=" + state, "PW_CREDENTIALS_DIR=" + signIn, "PATH=" + filepath.Dir(prog) + ":/usr/bin:/bin", "TERM=dumb"}
	var traces []string
	traced := func(step string, limit time.Duration, args ...string) string {
		out := filepath.Join(dir, "strace."+step)
		traces = append(traces, out)
		s, err := run(env, limit, "strace", append([]string{"-f", "-qq", "-e", "trace=connect", "-e", "signal=none", "-o", out, prog}, args...)...)
		if err != nil {
			t.Fatalf("%s: %v %s", step, err, s)
		}
		return s
	}
	traced("add", 60*time.Second, cli("inference-servers", "add", "--url", srv.URL+"/v1", "--api-key-file", tok, "trace")...)
	if out := traced("list", 60*time.Second, cli("inference-servers", "list", "--refresh")...); !strings.Contains(out, "inference-server/trace/coder") {
		t.Errorf("list: %s", out)
	}
	// The daemon, traced from its start to its stop: strace follows it into
	// the background.
	start := exec.Command("strace", append([]string{"-f", "-qq", "-e", "trace=connect", "-e", "signal=none", "-o", filepath.Join(dir, "strace.daemon"), prog}, daemon("start")...)...)
	start.Env = env
	traces = append(traces, filepath.Join(dir, "strace.daemon"))
	if err := start.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		run(env, 30*time.Second, prog, daemon("stop")...)
		done := make(chan struct{})
		go func() { start.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			start.Process.Kill()
		}
		checkTraced(t, traces, srv.Listener.Addr().String(), dns)
	}()
	c := socketClient(t, state)
	work := t.TempDir()
	body, _ := json.Marshal(map[string]any{"workspace": work, "model": "inference-server/trace/coder", "prompt": "Say read.", "remoteControl": false})
	r, err := c.Post("http://d/v1/sessions", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	for i := 0; i < 300 && !stand.saw("/v1/chat/completions", "tok-trace"); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	if !stand.saw("/v1/chat/completions", "tok-trace") {
		t.Errorf("the endpoint saw no turn: %q", stand.seen)
	}
	t.Logf("idle for %s", idle)
	time.Sleep(idle)
}

// socketClient is a client of the daemon's socket under state, once there.
func socketClient(t *testing.T, state string) *http.Client {
	t.Helper()
	var sock string
	for i := 0; i < 200 && sock == ""; i++ {
		for _, g := range []string{"*.sock", "*/*.sock"} {
			if s, _ := filepath.Glob(filepath.Join(state, g)); len(s) > 0 {
				sock = s[0]
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if sock == "" {
		t.Fatalf("no daemon socket in %s", state)
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
}

var straceInet = regexp.MustCompile(`connect\(\d+, \{sa_family=AF_INET6?, sin6?_port=htons\((\d+)\), (?:sin_addr=inet_addr\("([^"]+)"\)|sin6_flowinfo=[^,]*, inet_pton\(AF_INET6, "([^"]+)")`)

// checkTraced fails on any inet connection that is not to the endpoint at
// want, and on any name asked of DNS.
func checkTraced(t *testing.T, files []string, want string, dns *dnsLog) {
	t.Helper()
	to, steps := map[string]int{}, map[string]int{}
	for _, f := range files {
		h, err := os.Open(f)
		if err != nil {
			t.Errorf("trace %s: %v", f, err)
			continue
		}
		s := bufio.NewScanner(h)
		s.Buffer(make([]byte, 1<<16), 1<<20)
		for s.Scan() {
			m := straceInet.FindStringSubmatch(s.Text())
			if m == nil {
				continue
			}
			host := m[2] + m[3]
			to[net.JoinHostPort(host, m[1])]++
			steps[strings.TrimPrefix(filepath.Ext(f), ".")]++
		}
		h.Close()
	}
	t.Logf("connections by step: %v", steps)
	for addr, n := range to {
		if addr != want && addr != "127.0.0.1:53" {
			t.Errorf("connected to %s (%d times): only the endpoint %s may be", addr, n, want)
		}
	}
	if to[want] == 0 {
		t.Errorf("no connection to the endpoint %s was traced: %v", want, to)
	}
	if names := dns.take(); len(names) > 0 {
		t.Errorf("asked DNS for %q", names)
	}
	t.Logf("connections: %v", to)
}
