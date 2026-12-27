//go:build !windows

package chat

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// policyDaemon is a piko daemon's /v1/remote-policy, as pw v8.6.0 answers
// it: the policy it reads from the settings file, and each PATCH body.
type policyDaemon struct {
	mu      sync.Mutex
	policy  map[string]any
	patches []map[string]any
	// missing answers 404, as a pw older than the route.
	missing bool
}

func (d *policyDaemon) routes() map[string]http.HandlerFunc {
	answer := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(d.policy)
	}
	return map[string]http.HandlerFunc{
		"GET /v1/remote-policy": func(w http.ResponseWriter, r *http.Request) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.missing {
				w.WriteHeader(404)
				return
			}
			answer(w)
		},
		"PATCH /v1/remote-policy": func(w http.ResponseWriter, r *http.Request) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.missing {
				w.WriteHeader(404)
				return
			}
			var p map[string]any
			json.NewDecoder(r.Body).Decode(&p)
			d.patches = append(d.patches, p)
			for k, v := range p {
				d.policy[k] = v
			}
			answer(w)
		},
	}
}

func (d *policyDaemon) sent() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]map[string]any(nil), d.patches...)
}

func newPolicyDaemon() *policyDaemon {
	return &policyDaemon{policy: map[string]any{"newSessions": false, "start": false, "shell": false, "maxPermissionMode": "accept-edits"}}
}

// fromPage is a change sent as the Studio's own page sends it.
func fromPage(t *testing.T, base, body string, set func(*http.Request)) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPatch, base+"/api/chat/pwcode/policy", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if set != nil {
		set(req)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	b, _ := io.ReadAll(res.Body)
	json.Unmarshal(b, &out)
	return res.StatusCode, out
}

// Signed in on a Studio of one: Settings, piko reads this computer's limit
// from the account's daemon, and a change made on the page is sent to it,
// after which the machine record asks piko again.
func TestThisComputersLimitIsReadAndChangedInTheAccountsDaemon(t *testing.T) {
	d := newPolicyDaemon()
	f := &fakePW{script: helloTurn, routes: d.routes()}
	m, base := pwModule(t, f, nil)
	got := get(t, base+"/api/chat/pwcode/policy")
	if got["daemon"] != "account" || got["policy"].(map[string]any)["maxPermissionMode"] != "accept-edits" {
		t.Fatalf("read: %v", got)
	}
	m.pw.here = map[string]pwHereAt{"x": {}}
	code, out := fromPage(t, base, `{"maxPermissionMode":"auto"}`, nil)
	if code != 200 || out["policy"].(map[string]any)["maxPermissionMode"] != "auto" {
		t.Fatalf("change: %d %v", code, out)
	}
	if s := d.sent(); len(s) != 1 || s[0]["maxPermissionMode"] != "auto" || len(s[0]) != 1 {
		t.Fatalf("sent %v", s)
	}
	if m.pw.here != nil {
		t.Fatal("what piko said of itself is kept after the change, so the mode list keeps the old limit")
	}
	// Remote start, from the Code page's button.
	if code, out := fromPage(t, base, `{"start":true}`, nil); code != 200 || out["policy"].(map[string]any)["start"] != true {
		t.Fatalf("start: %d %v", code, out)
	}
}

// Bypass permissions is set only with the page's confirm; a limit piko
// does not take from the Studio (plan, a word of its own) is refused.
func TestBypassIsAllowedOnlyAfterTheConfirm(t *testing.T) {
	d := newPolicyDaemon()
	_, base := pwModule(t, &fakePW{script: helloTurn, routes: d.routes()}, nil)
	if code, out := fromPage(t, base, `{"maxPermissionMode":"bypass-permissions"}`, nil); code != 409 || !strings.Contains(out["error"].(string), "without asking") {
		t.Fatalf("without confirm: %d %v", code, out)
	}
	for _, bad := range []string{`{"maxPermissionMode":"plan"}`, `{"maxPermissionMode":"full"}`, `{"shell":true}`, `{"start":"yes"}`, `{}`} {
		if code, out := fromPage(t, base, bad, nil); code != 400 {
			t.Fatalf("%s: %d %v", bad, code, out)
		}
	}
	if s := d.sent(); len(s) != 0 {
		t.Fatalf("sent before the confirm: %v", s)
	}
	if code, out := fromPage(t, base, `{"maxPermissionMode":"bypass-permissions","confirm":true}`, nil); code != 200 {
		t.Fatalf("with confirm: %d %v", code, out)
	}
	if s := d.sent(); len(s) != 1 || s[0]["maxPermissionMode"] != "bypass-permissions" || s[0]["confirm"] != nil {
		t.Fatalf("sent %v", s)
	}
}

// A change comes only from this Studio's own page: not from another site,
// a request with no page behind it (a tool, a script), or one with a token.
func TestTheLimitIsChangedOnlyFromTheStudiosOwnPage(t *testing.T) {
	d := newPolicyDaemon()
	_, base := pwModule(t, &fakePW{script: helloTurn, routes: d.routes()}, nil)
	for name, set := range map[string]func(*http.Request){
		"no page":      func(r *http.Request) { r.Header.Del("Origin"); r.Header.Del("Sec-Fetch-Site") },
		"another site": func(r *http.Request) { r.Header.Set("Origin", "https://elsewhere.example.org") },
		"cross-site":   func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"same-site":    func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
		"a token":      func(r *http.Request) { r.Header.Set("Authorization", "Bearer t") },
		"null origin":  func(r *http.Request) { r.Header.Set("Origin", "null") },
	} {
		if code, out := fromPage(t, base, `{"maxPermissionMode":"auto"}`, set); code != 403 {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if s := d.sent(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}
}

// Where the computer's administrator sets the limit, the page says so and
// nothing is sent; a pw without the route is told what to do.
func TestAManagedLimitAndAnOlderPwAreSaidAndNotChanged(t *testing.T) {
	d := newPolicyDaemon()
	d.policy["managed"] = true
	_, base := pwModule(t, &fakePW{script: helloTurn, routes: d.routes()}, nil)
	if got := get(t, base+"/api/chat/pwcode/policy"); got["managed"] != true {
		t.Fatalf("read: %v", got)
	}
	if code, out := fromPage(t, base, `{"maxPermissionMode":"auto"}`, nil); code != 403 || !strings.Contains(out["error"].(string), "administrator") {
		t.Fatalf("change: %d %v", code, out)
	}
	if s := d.sent(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}

	old := newPolicyDaemon()
	old.missing = true
	_, base = pwModule(t, &fakePW{script: helloTurn, routes: old.routes()}, nil)
	if got := get(t, base+"/api/chat/pwcode/policy"); !strings.Contains(got["missing"].(string), "/settings") || got["policy"] != nil {
		t.Fatalf("read: %v", got)
	}
	if code, out := fromPage(t, base, `{"maxPermissionMode":"auto"}`, nil); code != 409 || !strings.Contains(out["error"].(string), "older") {
		t.Fatalf("change: %d %v", code, out)
	}
}

// With an endpoint and no sign-in, the limit is the endpoint daemon's, read
// and changed there (the same settings file); the endpoint daemon is sent
// no other field of piko's policy.
func TestWithNoSignInTheLimitIsChangedInTheEndpointDaemon(t *testing.T) {
	d := newPolicyDaemon()
	f := &fakePW{script: helloTurn}
	e := &fakePW{script: helloTurn, model: "inference-server/lab/coder", status: v860Limits, routes: d.routes()}
	_, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	if got := get(t, base+"/api/chat/pwcode/policy"); got["daemon"] != "endpoint" || got["policy"] == nil {
		t.Fatalf("read: %v", got)
	}
	if code, out := fromPage(t, base, `{"maxPermissionMode":"auto"}`, nil); code != 200 {
		t.Fatalf("change: %d %v", code, out)
	}
	if s := d.sent(); len(s) != 1 || s[0]["maxPermissionMode"] != "auto" {
		t.Fatalf("sent %v", s)
	}
	if n, paths := f.took(); n != 0 {
		t.Fatalf("the account's daemon was asked: %v", paths)
	}
	for _, body := range []*jsonv.Object{jsonv.NewObject("shell", true), jsonv.NewObject("newSessions", true), jsonv.NewObject("maxPermissionMode", "auto", "shell", true)} {
		if _, err := pwSites().Daemon.Endpoint().Call(t.Context(), http.MethodPatch, "/v1/remote-policy", body, 0); err == nil {
			t.Errorf("the endpoint daemon took %v", body)
		}
	}
	if s := d.sent(); len(s) != 1 {
		t.Fatalf("sent %v", s)
	}
}

// On a Studio several people use, no one changes a limit from the Studio:
// each person's piko runs on their own machine and is set there.
func TestAStudioSeveralPeopleUseChangesNoLimit(t *testing.T) {
	m, _, _, _ := newTestModule(t, map[string]string{"AUTH_REQUIRED": "1", "PW_PLATFORM_HOST": "platform.example.com", "AUTH_JWKS_URL": "http://127.0.0.1:9/jwks"})
	w := httptest.NewRecorder()
	if err := m.policyGet(w, httptest.NewRequest(http.MethodGet, "/api/chat/pwcode/policy", nil)); err != nil || !strings.Contains(w.Body.String(), "/settings") {
		t.Fatalf("read: %v %s", err, w.Body.String())
	}
	r := httptest.NewRequest(http.MethodPatch, "/api/chat/pwcode/policy", strings.NewReader(`{"maxPermissionMode":"auto"}`))
	err := m.policyPatch(httptest.NewRecorder(), r)
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 403 {
		t.Fatalf("change: %v", err)
	}
}

// No daemon running (piko just installed, no chat yet) is said as such, so
// the page offers Start piko; one that runs and does not answer in time is
// "not answering", with Try again.
func TestNoDaemonYetIsNotRunningAndASilentOneIsNotAnswering(t *testing.T) {
	if got := policyAnswer(nil, &pwcode.DaemonError{Message: "dial: no such file", Unreached: true}, "account"); got["stopped"] == nil || got["unread"] != nil {
		t.Fatalf("not running: %v", got)
	}
	if got := policyAnswer(nil, &pwcode.DaemonError{Message: "timed out", Unreached: true, Late: true}, "account"); got["unread"] == nil || got["stopped"] != nil {
		t.Fatalf("silent: %v", got)
	}
}

// Start piko comes only from the Studio's own page, as a change does.
func TestStartPikoIsOnlyFromTheStudiosOwnPage(t *testing.T) {
	d := newPolicyDaemon()
	f := &fakePW{script: helloTurn, routes: d.routes()}
	_, base := pwModule(t, f, nil)
	req, _ := http.NewRequest(http.MethodPost, base+"/api/chat/pwcode/policy/start", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("no page: %d", res.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodPost, base+"/api/chat/pwcode/policy/start", nil)
	req.Header.Set("Origin", base)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	if res.StatusCode != 200 || out["policy"] == nil {
		t.Fatalf("from the page: %d %v", res.StatusCode, out)
	}
}

// A page at a name of its own, even one pointed at this computer so that
// Host and Origin agree, changes no limit and starts nothing; an address,
// localhost, or STUDIO_SELF_URL's host does.
func TestTheLimitIsChangedOnlyFromTheStudiosOwnAddress(t *testing.T) {
	d := newPolicyDaemon()
	_, base := pwModule(t, &fakePW{script: helloTurn, routes: d.routes()}, nil)
	named := func(r *http.Request) {
		r.Host = "studio.example.org:5981"
		r.Header.Set("Origin", "http://studio.example.org:5981")
	}
	for name, set := range map[string]func(*http.Request){
		"a name":                       named,
		"a name, forwarded as itself":  func(r *http.Request) { named(r); r.Header.Set("X-Forwarded-Host", "studio.example.org:5981") },
		"a name, forwarded localhost":  func(r *http.Request) { named(r); r.Header.Set("X-Forwarded-Host", "localhost:5981") },
		"a name, forwarded an address": func(r *http.Request) { named(r); r.Header.Set("X-Forwarded-Host", "127.0.0.1:5981") },
	} {
		code, out := fromPage(t, base, `{"maxPermissionMode":"bypass-permissions","confirm":true}`, set)
		if code != 403 || out["error"] != policyOwnAddress {
			t.Errorf("%s: %d %v", name, code, out)
		}
		req, _ := http.NewRequest(http.MethodPost, base+"/api/chat/pwcode/policy/start", nil)
		set(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("%s: Start piko %d", name, res.StatusCode)
		}
	}
	if s := d.sent(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}
	t.Setenv("STUDIO_SELF_URL", "http://studio.example.org:5981/")
	if code, out := fromPage(t, base, `{"maxPermissionMode":"auto"}`, named); code != 200 {
		t.Fatalf("STUDIO_SELF_URL's host: %d %v", code, out)
	}
	t.Setenv("STUDIO_SELF_URL", "")
	if code, out := fromPage(t, base, `{"maxPermissionMode":"auto"}`, func(r *http.Request) { r.Host = "localhost"; r.Header.Set("Origin", "http://localhost") }); code != 200 {
		t.Fatalf("localhost: %d %v", code, out)
	}
}
