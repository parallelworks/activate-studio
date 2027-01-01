package sessions

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ownFor(t *testing.T, self string, workflow bool, dirs ...string) *Own {
	t.Helper()
	endpoint := ""
	o := OwnOptions{Port: 4180, Hostname: "workstation", SelfURL: &self, Endpoint: &endpoint, Workflow: &workflow}
	if len(dirs) > 0 {
		o.IndexBase = dirs[0]
	}
	if len(dirs) > 1 {
		o.RunFolder = dirs[1]
	}
	return NewOwn(nil, o)
}

type req struct {
	method, host, origin, xfh, fetchSite string
	upgrade                              bool
}

func (q req) build() *http.Request {
	m := q.method
	if m == "" {
		m = http.MethodGet
	}
	r := httptest.NewRequest(m, "/api/x", nil)
	r.Host = q.host
	for k, v := range map[string]string{"Origin": q.origin, "X-Forwarded-Host": q.xfh, "Sec-Fetch-Site": q.fetchSite} {
		if v != "" {
			r.Header.Set(k, v)
		}
	}
	if q.upgrade {
		r.Header.Set("Upgrade", "websocket")
	}
	return r
}

// The header sets Chromium, Chrome and WebKit send, page by page.
func TestTheStudioAnswersOnlyAtItsOwnAddresses(t *testing.T) {
	w := ownFor(t, "", false)
	for name, c := range map[string]struct {
		q  req
		ok bool
	}{
		"its page at 127.0.0.1, a read":         {req{host: "127.0.0.1:4180"}, true},
		"its page at 127.0.0.1, a change":       {req{method: "POST", host: "127.0.0.1:4180", origin: "http://127.0.0.1:4180", fetchSite: "same-origin"}, true},
		"its page at localhost, a socket":       {req{host: "localhost:4180", origin: "http://localhost:4180", upgrade: true}, true},
		"its page at a .localhost name":         {req{method: "POST", host: "studio.localhost:4180", origin: "http://studio.localhost:4180"}, true},
		"its page at [::1]":                     {req{method: "PUT", host: "[::1]:4180", origin: "http://[::1]:4180"}, true},
		"its page at a LAN address":             {req{method: "POST", host: "10.9.0.5:4180", origin: "http://10.9.0.5:4180"}, true},
		"its page at this computer's name":      {req{method: "POST", host: "workstation:4180", origin: "http://workstation:4180"}, true},
		"the name in any case, with a dot":      {req{method: "POST", host: "WorkStation.:4180", origin: "http://workstation:4180"}, true},
		"its page through a tunnel":             {req{method: "POST", host: "localhost:9100", origin: "http://localhost:9100"}, true},
		"the app window":                        {req{method: "POST", host: "127.0.0.1:4180", xfh: "127.0.0.1:52100", origin: "http://127.0.0.1:52100"}, true},
		"the app window's socket":               {req{host: "127.0.0.1:4180", xfh: "127.0.0.1:52100", origin: "http://127.0.0.1:52100", upgrade: true}, true},
		"a caller with no browser":              {req{method: "POST", host: "127.0.0.1:4180"}, true},
		"a caller with no browser, by name":     {req{method: "POST", host: "workstation:4180"}, true},
		"an image from another site":            {req{host: "127.0.0.1:4180", fetchSite: "cross-site"}, true},
		"a name not its own, a read":            {req{host: "studio.example.org:4180"}, false},
		"a name not its own, a change":          {req{method: "POST", host: "studio.example.org:4180", origin: "http://studio.example.org:4180"}, false},
		"a name not its own, a socket":          {req{host: "studio.example.org:4180", origin: "http://studio.example.org:4180", upgrade: true}, false},
		"a name not its own, with a header":     {req{host: "studio.example.org:4180", xfh: "127.0.0.1:4180"}, false},
		"a .local name":                         {req{host: "workstation.local:4180"}, false},
		"a proxy's name, forwarded":             {req{method: "POST", host: "127.0.0.1:4180", xfh: "studio.example.org", origin: "https://studio.example.org"}, false},
		"a proxy's name, kept":                  {req{method: "POST", host: "studio.example.org", origin: "https://studio.example.org"}, false},
		"another site's change":                 {req{method: "POST", host: "127.0.0.1:4180", origin: "http://other.example"}, false},
		"another site's socket":                 {req{host: "127.0.0.1:4180", origin: "http://other.example", upgrade: true}, false},
		"a page at another IP address":          {req{method: "POST", host: "127.0.0.1:4180", origin: "http://203.0.113.7:8001"}, false},
		"a page at another LAN address":         {req{method: "POST", host: "127.0.0.1:4180", origin: "http://10.9.0.9:8001"}, false},
		"another page of this computer":         {req{method: "POST", host: "127.0.0.1:4180", origin: "http://127.0.0.1:8000"}, false},
		"another site's change to its name":     {req{method: "POST", host: "workstation:4180", origin: "http://other.example:8001"}, false},
		"a change from Origin null":             {req{method: "POST", host: "127.0.0.1:4180", origin: "null"}, false},
		"a read from Origin null":               {req{host: "127.0.0.1:4180", origin: "null"}, true},
		"a change marked cross-site, no Origin": {req{method: "POST", host: "127.0.0.1:4180", fetchSite: "cross-site"}, false},
		"a change marked same-site, no Origin":  {req{method: "POST", host: "127.0.0.1:4180", fetchSite: "same-site"}, false},
		"an Origin that is not a web address":   {req{method: "POST", host: "127.0.0.1:4180", origin: "file://"}, false},
		"no Host":                               {req{host: ""}, false},
	} {
		if v := w.Check(c.q.build()); v.OK != c.ok || v.Warned {
			t.Errorf("%s: %+v", name, v)
		}
	}
}

func TestSTUDIO_SELF_URLIsTheStudiosAddress(t *testing.T) {
	w := ownFor(t, "https://studio.example.org/", false)
	for name, c := range map[string]struct {
		q  req
		ok bool
	}{
		"a proxy that forwards its name":   {req{method: "POST", host: "127.0.0.1:4180", xfh: "studio.example.org", origin: "https://studio.example.org"}, true},
		"a proxy that keeps Host":          {req{method: "POST", host: "studio.example.org", origin: "https://studio.example.org"}, true},
		"a proxy's socket":                 {req{host: "studio.example.org", origin: "https://studio.example.org", upgrade: true}, true},
		"its name on another port":         {req{host: "studio.example.org:8443"}, false},
		"another name":                     {req{host: "other.example.org"}, false},
		"another site's change through it": {req{method: "POST", host: "studio.example.org", origin: "https://other.example"}, false},
	} {
		if v := w.Check(c.q.build()); v.OK != c.ok {
			t.Errorf("%s: %+v", name, v)
		}
	}
	for _, bad := range []string{"https://user@studio.example.org", "ftp://studio.example.org", "studio.example.org", "https://"} {
		if a := ownFor(t, bad, false).Address(); a != nil {
			t.Errorf("%q gave %v", bad, a)
		}
	}
}

func write(t *testing.T, p, s string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, at, at)
}

// The workflow's container writes INDEX_BASE/self-url; on a computer of its
// own, its endpoint writes endpoint.log beside the payload. The first of
// STUDIO_SELF_URL, self-url and endpoint.log that gives an https address is
// the Studio's, read again when the file changes, and nothing once it gives
// none.
func TestTheStudiosAddressFromItsFiles(t *testing.T) {
	ix, run := t.TempDir(), t.TempDir()
	now := time.Now()
	clock := now
	self := ""
	wf := true
	w := NewOwn(nil, OwnOptions{Port: 4180, Hostname: "workstation", IndexBase: ix, RunFolder: run, SelfURL: &self, Workflow: &wf, Now: func() time.Time { return clock }})
	tick := func() { clock = clock.Add(2 * recheck) }
	at := func() string { tick(); return w.Address().String() }

	if a := at(); a != "" {
		t.Fatalf("nothing written: %q", a)
	}
	log := filepath.Join(run, "endpoint.log")
	write(t, log, "Starting endpoint studio\nhttp://ignored.example\n  Studio session: https://studio-1.sessions.example.net/ ready\nhttps://second.example\n", now)
	if a := at(); a != "https://studio-1.sessions.example.net" {
		t.Fatalf("endpoint.log: %q", a)
	}
	// A watchdog's restart writes the log again under a new name: the old
	// one is not the Studio's from then on.
	write(t, log, "https://studio-2.sessions.example.net\n", now.Add(time.Minute))
	if a := at(); a != "https://studio-2.sessions.example.net" {
		t.Fatalf("restarted: %q", a)
	}
	if v := w.Check(req{method: "POST", host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://studio-1.sessions.example.net"}.build()); !v.Warned {
		t.Fatalf("the old name: %+v", v)
	}
	write(t, log, "", now.Add(2*time.Minute))
	if a := at(); a != "" {
		t.Fatalf("emptied: %q", a)
	}
	write(t, log, "https://user@studio.example.net\nhttp://plain.example.net\n", now.Add(3*time.Minute))
	if a := at(); a != "" {
		t.Fatalf("a user part, or http: %q", a)
	}
	write(t, log, "https://studio-3.sessions.example.net:8443/some/path?x=1\n", now.Add(4*time.Minute))
	if a := at(); a != "https://studio-3.sessions.example.net:8443" {
		t.Fatalf("only the scheme, host and port: %q", a)
	}
	write(t, log, "Endpoint ready at https://studio-4.sessions.example.net.\n", now.Add(5*time.Minute))
	if a := at(); a != "https://studio-4.sessions.example.net" {
		t.Fatalf("a sentence's end: %q", a)
	}
	// endpoint.log comes before self-url: a file a container left in the
	// index folder does not hide a later launch's address.
	write(t, filepath.Join(ix, "self-url"), "https://container.sessions.example.net\n", now)
	if a := at(); a != "https://studio-4.sessions.example.net" {
		t.Fatalf("endpoint.log before self-url: %q", a)
	}
	write(t, log, "", now.Add(6*time.Minute))
	if a := at(); a != "https://container.sessions.example.net" {
		t.Fatalf("self-url, where endpoint.log gives none: %q", a)
	}
	// PW_ENDPOINT_URL comes before both files, STUDIO_SELF_URL before it.
	endpoint := "https://studio-5.sessions.example.net/"
	w2 := NewOwn(nil, OwnOptions{Port: 4180, Hostname: "workstation", IndexBase: ix, RunFolder: run, SelfURL: &self, Endpoint: &endpoint, Workflow: &wf})
	if a := w2.Address().String(); a != "https://studio-5.sessions.example.net" {
		t.Fatalf("PW_ENDPOINT_URL: %q", a)
	}
	self = "https://studio.example.org"
	w2 = NewOwn(nil, OwnOptions{Port: 4180, Hostname: "workstation", IndexBase: ix, RunFolder: run, SelfURL: &self, Endpoint: &endpoint, Workflow: &wf})
	if a := w2.Address().String(); a != "https://studio.example.org" {
		t.Fatalf("STUDIO_SELF_URL: %q", a)
	}
	os.Remove(filepath.Join(ix, "self-url"))
	os.Remove(log)
	if a := at(); a != "" {
		t.Fatalf("removed: %q", a)
	}
}

// A Studio the workflow started answers what it would refuse, whether it
// knows its address or not: a deployment only logs for now.
func TestAWorkflowStudioAnswersWhatItWouldRefuse(t *testing.T) {
	ix, run := t.TempDir(), t.TempDir()
	w := ownFor(t, "", true, ix, run)
	q := req{method: "POST", host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://studio-1.sessions.example.net"}
	v := w.Check(q.build())
	if !v.OK || !v.Warned {
		t.Fatalf("%+v", v)
	}
	if v := w.Check(req{host: "127.0.0.1:4180"}.build()); !v.OK || v.Warned {
		t.Fatalf("at localhost, knowing no address: %+v", v)
	}
	write(t, filepath.Join(run, "endpoint.log"), "https://studio-1.sessions.example.net\n", time.Now())
	w = ownFor(t, "", true, ix, run)
	if v := w.Check(q.build()); !v.OK || v.Warned {
		t.Fatalf("its address: %+v", v)
	}
	for _, at := range []req{{host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net"}, {host: "studio-1.sessions.example.net"}, {host: "127.0.0.1:4180"}} {
		if v := w.Check(at.build()); !v.OK || v.Warned {
			t.Fatalf("at its address, or its own computer's: %+v", v)
		}
	}
	// Knowing its address, it still answers elsewhere: a deployment only
	// logs for now.
	if v := w.Check(req{method: "POST", host: "127.0.0.1:4180", origin: "http://other.example"}.build()); !v.OK || !v.Warned {
		t.Fatalf("another page, knowing its address: %+v", v)
	}
	// Host is checked before X-Forwarded-Host: a proxy that sends its own
	// name in Host is what warn mode logs, to be seen before it refuses.
	if v := w.Check(req{host: "tide-4.internal:8080", xfh: "studio-1.sessions.example.net"}.build()); !v.OK || !v.Warned {
		t.Fatalf("Host another name, X-Forwarded-Host its address: %+v", v)
	}
	if v := w.Check(req{host: "tide-4.internal:8080"}.build()); !v.OK || !v.Warned {
		t.Fatalf("at another address, knowing its own: %+v", v)
	}
	// Even so, a change or a socket the browser marks as another site's is
	// refused; a page load from another site's link is answered.
	w = ownFor(t, "", true, t.TempDir(), t.TempDir())
	for name, c := range map[string]struct {
		q  req
		ok bool
	}{
		"its own page's change":      {req{method: "POST", host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://studio-1.sessions.example.net", fetchSite: "same-origin"}, true},
		"its own page's socket":      {req{host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://studio-1.sessions.example.net", fetchSite: "same-origin", upgrade: true}, true},
		"a change from another site": {req{method: "POST", host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://other.example", fetchSite: "cross-site"}, false},
		"a change from a sibling":    {req{method: "POST", host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://studio-2.sessions.example.net", fetchSite: "same-site"}, false},
		"a socket from another site": {req{host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://other.example", fetchSite: "cross-site", upgrade: true}, false},
		"a link from another site":   {req{host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", fetchSite: "cross-site"}, true},
		"a change marked by no one":  {req{method: "POST", host: "studio-1.sessions.example.net", origin: "http://studio-1.sessions.example.net"}, true},
	} {
		if v := w.Check(c.q.build()); v.OK != c.ok || (v.OK && !v.Warned) {
			t.Errorf("warn mode, %s: %+v", name, v)
		}
	}
	// Not the workflow's: refused.
	w = ownFor(t, "", false, t.TempDir(), t.TempDir())
	if v := w.Check(q.build()); v.OK || v.Warned {
		t.Fatalf("not the workflow's: %+v", v)
	}
}

// In warn mode, each way the Studio is reached is logged once, names only,
// and at most seenMax of them.
func TestWarnModeLogsEachWayItIsReached(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	self, endpoint, wf := "", "https://studio-1.sessions.example.net/", true
	w := NewOwn(log, OwnOptions{Port: 4180, Hostname: "workstation", SelfURL: &self, Endpoint: &endpoint, Workflow: &wf})
	see := func(q req, path string) {
		r := q.build()
		r.URL.Path, r.URL.RawQuery = path, "key=sk-123"
		r.Header.Set("Cookie", "studio=secret-cookie")
		r.Header.Set("Referer", "https://referrer.example/page")
		w.Observe(r, w.Check(r))
	}
	lines := func() []string { return strings.Split(strings.TrimSpace(buf.String()), "\n") }

	see(req{host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net"}, "/")
	see(req{host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net"}, "/api/files")
	if l := lines(); len(l) != 1 || !strings.Contains(l[0], `host="an IP address" forwarded_host="the Studio's address" origin=none address_from=PW_ENDPOINT_URL outcome=passes`) {
		t.Fatalf("a request that passes, once: %q", l)
	}
	buf.Reset()
	see(req{method: "POST", host: "tide-4.internal:8080", xfh: "studio-1.sessions.example.net", origin: "https://studio-1.sessions.example.net"}, "/api/x")
	if l := lines(); len(l) != 1 || !strings.Contains(l[0], `host="not its own" host_name=tide-4.internal:8080 forwarded_host="the Studio's address" origin="the address it was sent to"`) ||
		!strings.Contains(l[0], `outcome="would be refused; answered, since a deployment only logs for now"`) {
		t.Fatalf("a request that would be refused: %q", l)
	}
	buf.Reset()
	see(req{method: "POST", host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://other.example", fetchSite: "cross-site"}, "/api/secret-path")
	if l := lines(); len(l) != 1 || !strings.Contains(l[0], `origin="another page's"`) || !strings.Contains(l[0], `outcome="refused: a change or a socket the browser marks as another site's"`) {
		t.Fatalf("a refused change: %q", l)
	}
	for _, not := range []string{"secret-path", "sk-123", "secret-cookie", "referrer", "other.example", "/api"} {
		if strings.Contains(buf.String(), not) {
			t.Fatalf("logged %q: %s", not, buf.String())
		}
	}
	buf.Reset()
	for i := 0; i < 3*seenMax; i++ {
		see(req{host: fmt.Sprintf("name-%d.example.net", i)}, "/")
	}
	if n := len(lines()); n != seenMax-3 {
		t.Fatalf("%d more lines, %d in all; at most %d", n, n+3, seenMax)
	}
	// On a computer of its own, nothing of this.
	buf.Reset()
	wf = false
	w = NewOwn(log, OwnOptions{Port: 4180, Hostname: "workstation", SelfURL: &self, Endpoint: &endpoint, Workflow: &wf})
	see(req{host: "127.0.0.1:4180"}, "/")
	if buf.Len() != 0 {
		t.Fatalf("not in warn mode: %s", buf.String())
	}
}

func TestThisComputersNames(t *testing.T) {
	for h, want := range map[string]string{
		"workstation":                "workstation",
		"node12.cluster.example.org": "node12 node12.cluster.example.org",
		"Grace-MacBook-Pro.local":    "grace-macbook-pro",
		"DESKTOP-4F2K9QZ":            "desktop-4f2k9qz",
		"10.0.0.4":                   "",
		"":                           "",
	} {
		var got []string
		for n := range hostNames(h) {
			got = append(got, n)
		}
		if strings.Join(sorted(got), " ") != want {
			t.Errorf("%q: %v", h, got)
		}
	}
}

func sorted(s []string) []string {
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
	return s
}

func TestTheRefusalSaysWhatToDo(t *testing.T) {
	w := ownFor(t, "", false)
	page := httptest.NewRequest(http.MethodGet, "/", nil)
	page.Host = "studio.example.org<b>"
	rec := httptest.NewRecorder()
	w.Refuse(rec, page, w.Check(page))
	body := rec.Body.String()
	if rec.Code != 403 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") ||
		rec.Header().Get("Content-Security-Policy") != "default-src 'none'" ||
		!strings.Contains(body, "<h1>This Studio answers only at its own addresses</h1>") ||
		!strings.Contains(body, "It was opened at studio.example.org&lt;b&gt;, which is not one of them.") ||
		!strings.Contains(body, "set STUDIO_SELF_URL=http://studio.example.org&lt;b&gt; where the Studio is started, and start it again. On the computer it runs on, it opens at http://localhost:4180.") ||
		strings.Contains(body, "<script") || strings.Contains(body, "<link") || strings.Contains(body, "style") || strings.Contains(body, "src=") {
		t.Fatalf("%d %s", rec.Code, body)
	}
	api := req{method: "POST", host: "127.0.0.1:4180", origin: "http://other.example"}.build()
	rec = httptest.NewRecorder()
	w.Refuse(rec, api, w.Check(api))
	if rec.Code != 403 || rec.Header().Get("Content-Type") != "application/json" ||
		strings.TrimSpace(rec.Body.String()) != `{"error":"The Studio answers only at its own addresses. This request came from http://other.example, which is not one of them. If it is the Studio's address, set STUDIO_SELF_URL to it."}` {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestRunFolder(t *testing.T) {
	run := t.TempDir()
	app := filepath.Join(run, "payload", "app")
	os.MkdirAll(app, 0o755)
	t.Setenv("STUDIO_PAYLOAD_ROOT", "")
	real, _ := filepath.EvalSymlinks(run)
	if got := RunFolder(app); got != real {
		t.Fatalf("%q", got)
	}
	if got := RunFolder(filepath.Join(run, "src")); got != "" {
		t.Fatalf("a source folder: %q", got)
	}
}

// A Studio in a container (Apptainer sets APPTAINER_CONTAINER in every one)
// that knows no address of its own answers and says so, whichever workflow
// started it; an empty self-url is only "not known".
func TestAStudioInAContainerNeverLocksItsPeopleOut(t *testing.T) {
	if InContainer() && os.Getenv("APPTAINER_CONTAINER") == "" && os.Getenv("SINGULARITY_CONTAINER") == "" {
		t.Skip("this test runs in a container")
	}
	ix := t.TempDir()
	t.Setenv("STUDIO_CLUSTER_PROVIDER", "")
	t.Setenv("APPTAINER_CONTAINER", "")
	t.Setenv("SINGULARITY_CONTAINER", "")
	self, endpoint := "", ""
	opts := OwnOptions{Port: 4180, Hostname: "workstation", IndexBase: ix, SelfURL: &self, Endpoint: &endpoint}
	r := req{method: "POST", host: "127.0.0.1:4180", xfh: "studio-1.sessions.example.net", origin: "https://studio-1.sessions.example.net"}
	write(t, filepath.Join(ix, "self-url"), "\n", time.Now())
	if v := NewOwn(nil, opts).Check(r.build()); v.OK || v.Warned {
		t.Fatalf("on a computer of its own, with an empty self-url: %+v", v)
	}
	for _, k := range []string{"APPTAINER_CONTAINER", "SINGULARITY_CONTAINER"} {
		t.Setenv(k, "/images/studio.sif")
		if v := NewOwn(nil, opts).Check(r.build()); !v.OK || !v.Warned {
			t.Fatalf("in a container (%s): %+v", k, v)
		}
		// Knowing its address, still: a deployment only logs for now.
		known := "https://studio-2.sessions.example.net"
		withSelf := opts
		withSelf.SelfURL = &known
		if v := NewOwn(nil, withSelf).Check(r.build()); !v.OK || !v.Warned {
			t.Fatalf("in a container (%s), knowing its address: %+v", k, v)
		}
		t.Setenv(k, "")
	}
}
